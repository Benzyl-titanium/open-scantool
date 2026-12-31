package service

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Benzyl-titanium/open-scantool/internal/config"
	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/scanner"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
	"github.com/Benzyl-titanium/open-scantool/internal/upgrader"
)

// Event represents a real-time backend push notification consumed by Wails EventsEmit or Web SSE.
type Event struct {
	Type string `json:"type"` // "device", "ack", "progress", "download", "upgradeStatus", "log"
	Data any    `json:"data"`
}

// LogEntry records an operational event in the in-memory ring buffer.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// BatchModifyRequest configures one or many devices with optional sequential IP auto-increment.
type BatchModifyRequest struct {
	Devices           []DeviceRef `json:"devices"`
	AutoIP            *string     `json:"autoip,omitempty"` // "0"=static, "1"=DHCP
	StartIP           string      `json:"startIP"`          // Used when AutoIP=="0" and SequentialIP==true (or single device)
	SequentialIP      bool        `json:"sequentialIP"`     // +1 per device
	Gateway           *string     `json:"gw,omitempty"`
	NetMask           *string     `json:"netMask,omitempty"`
	NamePrefix        string      `json:"namePrefix"` // Optional prefix for batch naming (or exact name for single)
	SequentialName    bool        `json:"sequentialName"`
	UpgradeSvrPort    *string     `json:"upgradeSvrPort,omitempty"`
	MQTTServerAddress *string     `json:"mqtt_server_address,omitempty"`
	MQTTServerPort    *string     `json:"mqtt_server_port,omitempty"`
	SN                *string     `json:"sn,omitempty"`
	Vendor            *string     `json:"vendor,omitempty"`
	Secret            *string     `json:"secret,omitempty"`
	SIPAccount        *string     `json:"sip_account,omitempty"`
	SIPPassword       *string     `json:"sip_password,omitempty"`
	SIPServerAddress  *string     `json:"sip_server_address,omitempty"`
	SIPServerPort     *string     `json:"sip_server_port,omitempty"`
	SIPDomain         *string     `json:"sip_domain,omitempty"`
	CheckHost         *string     `json:"check_host,omitempty"`
	TimeoutSec        int         `json:"timeoutSec"`
}

// DeviceRef identifies a target terminal by ID and reachable IP.
type DeviceRef struct {
	ID       string `json:"id"`
	TargetIP string `json:"targetIP"`
	Name     string `json:"name,omitempty"`
}

// ModifyResult reports per-device configuration outcome.
type ModifyResult struct {
	ID         string `json:"id"`
	TargetIP   string `json:"targetIP"`
	AssignedIP string `json:"assignedIP,omitempty"`
	Success    bool   `json:"success"`
	Message    string `json:"message"`
}

// UpgradeStartRequest starts a local/cross-subnet HTTP firmware upgrade on selected devices.
type UpgradeStartRequest struct {
	Devices         []DeviceRef `json:"devices"`
	ScriptFile      string      `json:"scriptFile"` // Usually "comUpgrade"
	MasterPackage   string      `json:"masterPackage"`
	ServerIP        string      `json:"serverIP"` // Optional override; auto-detected per target if empty
	UseBroadcastAck bool        `json:"useBroadcastAck"`
}

// UpgradeTaskState tracks live upgrade status per device.
type UpgradeTaskState struct {
	DeviceID      string  `json:"deviceID"`
	DeviceIP      string  `json:"deviceIP"`
	ServerIP      string  `json:"serverIP"`
	ScriptFile    string  `json:"scriptFile"`
	MasterPackage string  `json:"masterPackage"`
	Stage         string  `json:"stage"` // "sent", "downloading_script", "script_ok", "downloading_pkg", "pkg_ok", "failed"
	Percent       float64 `json:"percent"`
	Message       string  `json:"message"`
	UpdatedAt     string  `json:"updatedAt"`
}

// ExecResult reports remote command output for a single device.
type ExecResult struct {
	ID         string `json:"id"`
	TargetIP   string `json:"targetIP"`
	Success    bool   `json:"success"`
	Result     string `json:"result"`
	Output     string `json:"output"`
	Error      string `json:"error,omitempty"`
	ReceivedAt string `json:"receivedAt"`
}

// Service is the unified application backend shared by Desktop GUI (Wails) and Web/CLI modes.
type Service struct {
	store    *config.Store
	engine   *scanner.Engine
	httpSvr  *upgrader.Server
	mu       sync.RWMutex
	logs     []LogEntry
	upgrades map[string]*UpgradeTaskState // keyed by uppercase DeviceID

	devicesPath  string
	upgradesPath string
	logsPath     string

	persistMu     sync.Mutex
	persistTimer  *time.Timer
	dirtyDevices  bool
	dirtyUpgrades bool
	dirtyLogs     bool

	subMu       sync.RWMutex
	subscribers map[int]func(Event)
	nextSubID   int
}

func New(configPath string) *Service {
	store := config.NewStore(configPath)
	cfg := store.Get()
	dataDir := store.Dir()

	svc := &Service{
		store:        store,
		logs:         make([]LogEntry, 0, 256),
		upgrades:     make(map[string]*UpgradeTaskState),
		devicesPath:  filepath.Join(dataDir, "devices.json"),
		upgradesPath: filepath.Join(dataDir, "upgrade_tasks.json"),
		logsPath:     filepath.Join(dataDir, "logs.json"),
		subscribers:  make(map[int]func(Event)),
	}

	svc.engine = scanner.NewEngine(cfg.ClientUDPPort, cfg.DeviceUDPPort, scanner.Callbacks{
		OnDevice: func(dev protocol.Device) {
			svc.schedulePersist(true, false, false)
			svc.emit(Event{Type: "device", Data: dev})
		},
		OnAck: func(ack protocol.AckMessage) {
			svc.handleAck(ack)
			svc.emit(Event{Type: "ack", Data: ack})
		},
		OnProgress: func(p scanner.ScanProgress) {
			if !p.Running && p.Phase == "done" {
				svc.persistDevicesNow()
			}
			svc.emit(Event{Type: "progress", Data: p})
		},
		OnLog: svc.appendLog,
	})

	svc.httpSvr = upgrader.NewServer(
		cfg.FirmwareDir,
		cfg.HTTPPort,
		cfg.AutoRewriteScriptPort,
		svc.handleDownloadEvent,
		svc.appendLog,
	)

	svc.engine.SetSelectedNICs(cfg.SelectedNICs)
	svc.loadPersistedState()
	return svc
}

func (s *Service) loadPersistedState() {
	var devs []protocol.Device
	if err := config.ReadJSON(s.devicesPath, &devs); err == nil && len(devs) > 0 {
		s.engine.LoadDevices(devs)
	}

	var tasks []UpgradeTaskState
	if err := config.ReadJSON(s.upgradesPath, &tasks); err == nil && len(tasks) > 0 {
		s.mu.Lock()
		for _, t := range tasks {
			key := strings.ToUpper(strings.TrimSpace(t.DeviceID))
			if key == "" {
				continue
			}
			cp := t
			s.upgrades[key] = &cp
		}
		s.mu.Unlock()
	}

	var logs []LogEntry
	if err := config.ReadJSON(s.logsPath, &logs); err == nil && len(logs) > 0 {
		if len(logs) > 500 {
			logs = logs[len(logs)-500:]
		}
		s.mu.Lock()
		s.logs = append(s.logs[:0], logs...)
		s.mu.Unlock()
	}
}

func (s *Service) schedulePersist(devices, upgrades, logs bool) {
	s.persistMu.Lock()
	if devices {
		s.dirtyDevices = true
	}
	if upgrades {
		s.dirtyUpgrades = true
	}
	if logs {
		s.dirtyLogs = true
	}
	if s.persistTimer == nil {
		s.persistTimer = time.AfterFunc(350*time.Millisecond, s.FlushPersistedState)
	}
	s.persistMu.Unlock()
}

// FlushPersistedState synchronously writes all pending dirty state files to disk.
func (s *Service) FlushPersistedState() {
	s.persistMu.Lock()
	if s.persistTimer != nil {
		s.persistTimer.Stop()
		s.persistTimer = nil
	}
	saveDevs := s.dirtyDevices
	saveUpgrades := s.dirtyUpgrades
	saveLogs := s.dirtyLogs
	s.dirtyDevices = false
	s.dirtyUpgrades = false
	s.dirtyLogs = false
	s.persistMu.Unlock()

	if saveDevs {
		_ = config.WriteJSONAtomic(s.devicesPath, s.Devices())
	}
	if saveUpgrades {
		_ = config.WriteJSONAtomic(s.upgradesPath, s.GetUpgradeTasks())
	}
	if saveLogs {
		_ = config.WriteJSONAtomic(s.logsPath, s.Logs())
	}
}

func (s *Service) persistDevicesNow() {
	s.persistMu.Lock()
	s.dirtyDevices = false
	s.persistMu.Unlock()
	_ = config.WriteJSONAtomic(s.devicesPath, s.Devices())
}

func (s *Service) persistUpgradesNow() {
	s.persistMu.Lock()
	s.dirtyUpgrades = false
	s.persistMu.Unlock()
	_ = config.WriteJSONAtomic(s.upgradesPath, s.GetUpgradeTasks())
}

func (s *Service) persistLogsNow() {
	s.persistMu.Lock()
	s.dirtyLogs = false
	s.persistMu.Unlock()
	_ = config.WriteJSONAtomic(s.logsPath, s.Logs())
}

// ConfigPath returns the path to the persisted config.json file.
func (s *Service) ConfigPath() string {
	return s.store.Path()
}

// DataDir returns the directory storing config.json, devices.json, upgrade_tasks.json, and logs.json.
func (s *Service) DataDir() string {
	return s.store.Dir()
}

// L2DiscoveryMode describes the active Layer-2 cross-subnet discovery backend.
func (s *Service) L2DiscoveryMode() string {
	if s.engine.L2RawActive() {
		return "多网卡广播 + 组播 230.1.1.x + L2 原始帧 (AF_PACKET)"
	}
	return "多网卡广播 + 组播 230.1.1.x（免 root 二层异网段发现）"
}

// Start initializes the UDP listener (HTTP server starts on demand or eagerly if possible).
func (s *Service) Start() error {
	_ = s.store.EnsureSaved()
	cfg := s.store.Get()
	if err := s.engine.Start(cfg.EnableMulticast); err != nil {
		s.appendLog("error", err.Error())
		return err
	}
	if err := s.httpSvr.Start(); err != nil {
		s.appendLogf("warn", "启动 HTTP 固件服务失败（可在设置中更改端口）: %v", err)
	}
	if cached := len(s.Devices()); cached > 0 {
		s.appendLogf("info", "已从本地缓存恢复 %d 台历史设备（目录: %s）", cached, s.DataDir())
	}
	return nil
}

// Shutdown cleanly stops UDP sockets, flushes persisted state, and stops the HTTP upgrade server.
func (s *Service) Shutdown() {
	s.engine.Stop()
	s.httpSvr.Stop()
	s.FlushPersistedState()
}

// Subscribe registers a listener for real-time events and returns an unsubscribe function.
func (s *Service) Subscribe(fn func(Event)) func() {
	s.subMu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.subscribers[id] = fn
	s.subMu.Unlock()
	return func() {
		s.subMu.Lock()
		delete(s.subscribers, id)
		s.subMu.Unlock()
	}
}

func (s *Service) emit(ev Event) {
	s.subMu.RLock()
	subs := make([]func(Event), 0, len(s.subscribers))
	for _, fn := range s.subscribers {
		subs = append(subs, fn)
	}
	s.subMu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

func (s *Service) appendLogf(level, format string, args ...any) {
	s.appendLog(level, fmt.Sprintf(format, args...))
}

func (s *Service) appendLog(level, msg string) {
	entry := LogEntry{
		Time:    time.Now().Format("2006-01-02 15:04:05"),
		Level:   level,
		Message: msg,
	}
	s.mu.Lock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > 500 {
		s.logs = s.logs[len(s.logs)-500:]
	}
	s.mu.Unlock()
	s.schedulePersist(false, false, true)
	s.emit(Event{Type: "log", Data: entry})
}

func (s *Service) Logs() []LogEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]LogEntry(nil), s.logs...)
}

func (s *Service) ClearLogs() {
	s.mu.Lock()
	s.logs = s.logs[:0]
	s.mu.Unlock()
	s.persistLogsNow()
}

// GetConfig returns the current persisted configuration.
func (s *Service) GetConfig() config.AppConfig {
	return s.store.Get()
}

// SaveConfig persists configuration and applies port / firmware dir changes live.
func (s *Service) SaveConfig(cfg config.AppConfig) error {
	old := s.store.Get()
	if err := s.store.Save(cfg); err != nil {
		return err
	}
	saved := s.store.Get()
	s.engine.SetSelectedNICs(saved.SelectedNICs)

	if old.ClientUDPPort != saved.ClientUDPPort || old.DeviceUDPPort != saved.DeviceUDPPort || old.EnableMulticast != saved.EnableMulticast {
		if err := s.engine.Restart(saved.ClientUDPPort, saved.DeviceUDPPort, saved.EnableMulticast); err != nil {
			s.appendLogf("error", "重启 UDP 引擎失败: %v", err)
			return err
		}
	}
	if old.FirmwareDir != saved.FirmwareDir || old.HTTPPort != saved.HTTPPort || old.AutoRewriteScriptPort != saved.AutoRewriteScriptPort {
		if err := s.httpSvr.Configure(saved.FirmwareDir, saved.HTTPPort, saved.AutoRewriteScriptPort); err != nil {
			s.appendLogf("warn", "更新 HTTP 升级服务失败: %v", err)
			return err
		}
	}
	return nil
}

// ListInterfaces returns active local IPv4 interfaces.
func (s *Service) ListInterfaces() ([]subnet.LocalInterface, error) {
	return subnet.ListLocalInterfaces()
}

// ValidateSubnetExpr checks a custom subnet/IP range expression and returns how many IPs it expands to.
func (s *Service) ValidateSubnetExpr(expr string) (int, error) {
	return subnet.CountExpr(expr)
}

// DetectServerIP determines the local IPv4 address best able to reach targetIP.
func (s *Service) DetectServerIP(targetIP string) string {
	cfg := s.store.Get()
	if strings.TrimSpace(cfg.OverrideServerIP) != "" {
		return strings.TrimSpace(cfg.OverrideServerIP)
	}
	return subnet.DetectOutboundIP(targetIP)
}

// Devices returns all currently discovered devices.
func (s *Service) Devices() []protocol.Device {
	return s.engine.Devices()
}

// ClearDevices clears discovered devices and persists the empty list.
func (s *Service) ClearDevices() {
	s.engine.ClearDevices()
	s.persistDevicesNow()
}

// RemoveDevice removes a single device by ID and persists the updated list.
func (s *Service) RemoveDevice(id string) bool {
	removed := s.engine.RemoveDevice(id)
	if removed {
		s.persistDevicesNow()
	}
	return removed
}

// ScanProgress returns current scan progress.
func (s *Service) ScanProgress() scanner.ScanProgress {
	return s.engine.Progress()
}

// StartScan launches LAN + enabled custom cross-subnet scans.
// mode: "all" (LAN + custom subnets), "lan" (LAN only), "subnets" (custom subnets only).
func (s *Service) StartScan(ctx context.Context, mode string, clearBefore bool) error {
	cfg := s.store.Get()
	opts := scanner.ScanOptions{
		IncludeLAN:               mode == "all" || mode == "lan",
		IncludeMulticast:         cfg.EnableMulticast,
		IncludeDirectedBroadcast: cfg.IncludeDirectedBroadcast,
		SelectedNICs:             cfg.SelectedNICs,
		DeviceUDPPort:            cfg.DeviceUDPPort,
		Concurrency:              cfg.ScanConcurrency,
		RatePerSec:               cfg.ScanRatePerSec,
		WaitAfterSendMs:          cfg.ScanTimeoutMs,
		ClearBeforeScan:          clearBefore,
	}
	if mode == "all" || mode == "subnets" {
		opts.CustomSubnets = cfg.CustomSubnets
	}
	return s.engine.Scan(ctx, opts)
}

// ScanCustomExpr runs an immediate ad-hoc scan against a custom CIDR/IP range without saving it first.
func (s *Service) ScanCustomExpr(ctx context.Context, expr string, port int, clearBefore bool) error {
	cfg := s.store.Get()
	if port <= 0 {
		port = cfg.DeviceUDPPort
	}
	opts := scanner.ScanOptions{
		IncludeLAN:               false,
		IncludeDirectedBroadcast: cfg.IncludeDirectedBroadcast,
		CustomSubnets: []subnet.Target{
			{ID: "adhoc", Name: expr, Expr: expr, Enabled: true, Port: port},
		},
		DeviceUDPPort:   port,
		Concurrency:     cfg.ScanConcurrency,
		RatePerSec:      cfg.ScanRatePerSec,
		WaitAfterSendMs: cfg.ScanTimeoutMs,
		ClearBeforeScan: clearBefore,
	}
	return s.engine.Scan(ctx, opts)
}

// StopScan cancels an in-progress scan.
func (s *Service) StopScan() {
	s.engine.CancelScan()
}

// BatchModify configures one or multiple devices (supporting DHCP or sequential static IP increment).
func (s *Service) BatchModify(ctx context.Context, req BatchModifyRequest) ([]ModifyResult, error) {
	if len(req.Devices) == 0 {
		return nil, fmt.Errorf("请先选择至少一台终端设备")
	}
	timeout := time.Duration(req.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 6 * time.Second
	}

	results := make([]ModifyResult, 0, len(req.Devices))
	for i, d := range req.Devices {
		cfg := protocol.ModifyConfig{
			ID:                d.ID,
			TargetIP:          d.TargetIP,
			Gateway:           req.Gateway,
			NetMask:           req.NetMask,
			AutoIP:            req.AutoIP,
			UpgradeSvrPort:    req.UpgradeSvrPort,
			MQTTServerAddress: req.MQTTServerAddress,
			MQTTServerPort:    req.MQTTServerPort,
			SN:                req.SN,
			Vendor:            req.Vendor,
			Secret:            req.Secret,
			SIPAccount:        req.SIPAccount,
			SIPPassword:       req.SIPPassword,
			SIPServerAddress:  req.SIPServerAddress,
			SIPServerPort:     req.SIPServerPort,
			SIPDomain:         req.SIPDomain,
			CheckHost:         req.CheckHost,
		}

		assignedIP := ""
		if req.StartIP != "" && (req.AutoIP == nil || *req.AutoIP == "0") {
			offset := 0
			if req.SequentialIP {
				offset = i
			}
			ipStr, err := subnet.IncrementIP(req.StartIP, offset)
			if err != nil {
				results = append(results, ModifyResult{
					ID:       d.ID,
					TargetIP: d.TargetIP,
					Success:  false,
					Message:  err.Error(),
				})
				continue
			}
			assignedIP = ipStr
			cfg.IP = &ipStr
		}

		if req.NamePrefix != "" {
			nameVal := req.NamePrefix
			if req.SequentialName && len(req.Devices) > 1 {
				nameVal = fmt.Sprintf("%s%d", req.NamePrefix, i+1)
			}
			cfg.Name = &nameVal
		}

		ack, err := s.engine.ModifyDevice(ctx, cfg, timeout)
		if err != nil {
			results = append(results, ModifyResult{
				ID:         d.ID,
				TargetIP:   d.TargetIP,
				AssignedIP: assignedIP,
				Success:    false,
				Message:    err.Error(),
			})
			continue
		}
		ok := ack.Result == "0"
		msg := "配置成功，设备正在重启（约需 30 秒）"
		if !ok {
			msg = fmt.Sprintf("设备返回异常状态: %s", ack.Result)
		} else {
			if updated, found := s.engine.UpdateDevice(d.ID, func(dev *protocol.Device) {
				if cfg.AutoIP != nil {
					dev.AutoIP = *cfg.AutoIP
				}
				if cfg.IP != nil {
					dev.IP = *cfg.IP
					dev.SourceIP = *cfg.IP
				}
				if cfg.Gateway != nil {
					dev.Gateway = *cfg.Gateway
				}
				if cfg.NetMask != nil {
					dev.NetMask = *cfg.NetMask
				}
				if cfg.Name != nil {
					dev.Name = *cfg.Name
				}
				if cfg.UpgradeSvrPort != nil {
					dev.UpgradeSvrPort = *cfg.UpgradeSvrPort
				}
				if cfg.MQTTServerAddress != nil {
					dev.MQTTServerAddress = *cfg.MQTTServerAddress
				}
				if cfg.MQTTServerPort != nil {
					dev.MQTTServerPort = *cfg.MQTTServerPort
				}
				if cfg.SN != nil {
					dev.SN = *cfg.SN
				}
				if cfg.Vendor != nil {
					dev.Vendor = *cfg.Vendor
				}
				if cfg.SIPAccount != nil {
					dev.SIPAccount = *cfg.SIPAccount
				}
				if cfg.SIPPassword != nil {
					dev.SIPPassword = *cfg.SIPPassword
				}
				if cfg.SIPServerAddress != nil {
					dev.SIPServerAddress = *cfg.SIPServerAddress
				}
				if cfg.SIPServerPort != nil {
					dev.SIPServerPort = *cfg.SIPServerPort
				}
				if cfg.SIPDomain != nil {
					dev.SIPDomain = *cfg.SIPDomain
				}
				if cfg.CheckHost != nil {
					dev.CheckHost = *cfg.CheckHost
				}
				now := time.Now()
				dev.Online = true
				dev.LastSeen = now
				dev.LastSeenText = now.Format("2006-01-02 15:04:05")
			}); found {
				s.emit(Event{Type: "device", Data: updated})
			}
		}
		results = append(results, ModifyResult{
			ID:         d.ID,
			TargetIP:   d.TargetIP,
			AssignedIP: assignedIP,
			Success:    ok,
			Message:    msg,
		})
	}
	s.persistDevicesNow()
	return results, nil
}

// FirmwareStatus returns HTTP server state and list of files in the firmware directory.
type FirmwareStatus struct {
	Running bool                    `json:"running"`
	Port    int                     `json:"port"`
	Dir     string                  `json:"dir"`
	Files   []upgrader.FirmwareFile `json:"files"`
}

func (s *Service) GetFirmwareStatus() (FirmwareStatus, error) {
	running, port, dir := s.httpSvr.Status()
	files, err := s.httpSvr.ListFiles()
	if err != nil {
		return FirmwareStatus{Running: running, Port: port, Dir: dir}, err
	}
	return FirmwareStatus{Running: running, Port: port, Dir: dir, Files: files}, nil
}

func (s *Service) ImportFirmwareFile(srcPath string) (string, error) {
	name, err := s.httpSvr.ImportFile(srcPath)
	if err != nil {
		return "", err
	}
	s.appendLogf("info", "已导入固件文件到升级目录: %s", name)
	return name, nil
}

func (s *Service) SaveUploadedFirmware(name string, r io.Reader) (string, error) {
	saved, err := s.httpSvr.SaveUploadedFile(name, r)
	if err != nil {
		return "", err
	}
	s.appendLogf("info", "已上传固件文件到升级目录: %s", saved)
	return saved, nil
}

func (s *Service) DeleteFirmwareFile(name string) error {
	if err := s.httpSvr.DeleteFile(name); err != nil {
		return err
	}
	s.appendLogf("info", "已删除固件文件: %s", name)
	return nil
}

// StartUpgrade triggers local/cross-subnet HTTP firmware upgrades on selected devices.
func (s *Service) StartUpgrade(req UpgradeStartRequest) ([]UpgradeTaskState, error) {
	if len(req.Devices) == 0 {
		return nil, fmt.Errorf("请先选择至少一台需要升级的设备")
	}
	if strings.TrimSpace(req.ScriptFile) == "" {
		req.ScriptFile = "comUpgrade"
	}
	if strings.TrimSpace(req.MasterPackage) == "" {
		return nil, fmt.Errorf("请选择待升级的固件包（例如 bfzd.*.tar.bz2）")
	}

	if err := s.httpSvr.Start(); err != nil {
		return nil, err
	}
	_, httpPort, _ := s.httpSvr.Status()

	tasks := make([]UpgradeTaskState, 0, len(req.Devices))
	for _, d := range req.Devices {
		srvIP := strings.TrimSpace(req.ServerIP)
		if srvIP == "" {
			srvIP = s.DetectServerIP(d.TargetIP)
		}
		if srvIP == "" {
			return nil, fmt.Errorf("无法自动探测到达 %s 的本机服务器 IP，请手动指定升级服务器 IP", d.TargetIP)
		}

		state := &UpgradeTaskState{
			DeviceID:      d.ID,
			DeviceIP:      d.TargetIP,
			ServerIP:      srvIP,
			ScriptFile:    req.ScriptFile,
			MasterPackage: req.MasterPackage,
			Stage:         "sent",
			Percent:       5,
			Message:       fmt.Sprintf("已下发升级指令，等待终端从 http://%s:%d 下载", srvIP, httpPort),
			UpdatedAt:     time.Now().Format("15:04:05"),
		}
		err := s.engine.SendUpgradeCommand(d.ID, d.TargetIP, srvIP, httpPort, req.ScriptFile, req.MasterPackage, req.UseBroadcastAck)
		if err != nil {
			state.Stage = "failed"
			state.Message = err.Error()
		}

		s.mu.Lock()
		s.upgrades[strings.ToUpper(d.ID)] = state
		s.mu.Unlock()
		s.emit(Event{Type: "upgradeStatus", Data: *state})
		tasks = append(tasks, *state)
	}
	s.persistUpgradesNow()
	return tasks, nil
}

// GetUpgradeTasks returns current tracked upgrade task states.
func (s *Service) GetUpgradeTasks() []UpgradeTaskState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UpgradeTaskState, 0, len(s.upgrades))
	for _, t := range s.upgrades {
		out = append(out, *t)
	}
	return out
}

func (s *Service) ClearUpgradeTasks() {
	s.mu.Lock()
	s.upgrades = make(map[string]*UpgradeTaskState)
	s.mu.Unlock()
	s.persistUpgradesNow()
}

func (s *Service) handleDownloadEvent(ev upgrader.DownloadEvent) {
	s.emit(Event{Type: "download", Data: ev})

	s.mu.Lock()
	var updated *UpgradeTaskState
	for _, task := range s.upgrades {
		if task.DeviceIP == ev.ClientIP {
			task.UpdatedAt = ev.UpdatedAt
			if ev.Error != "" {
				task.Stage = "failed"
				task.Message = fmt.Sprintf("下载 %s 中断: %s", ev.FileName, ev.Error)
			} else if ev.FileName == task.ScriptFile {
				task.Stage = "downloading_script"
				task.Percent = 10 + ev.Percent*0.15
				task.Message = fmt.Sprintf("终端正在下载脚本 %s (%.0f%%)", ev.FileName, ev.Percent)
			} else if ev.FileName == task.MasterPackage {
				task.Stage = "downloading_pkg"
				task.Percent = 25 + ev.Percent*0.65
				if ev.Done {
					task.Message = "固件包下载完成，终端正在解压覆盖并准备重启（约 1-2 分钟）"
				} else {
					task.Message = fmt.Sprintf("终端正在下载固件包 %s (%.1f%%)", ev.FileName, ev.Percent)
				}
			}
			cp := *task
			updated = &cp
			break
		}
	}
	s.mu.Unlock()

	if updated != nil {
		s.schedulePersist(false, true, false)
		s.emit(Event{Type: "upgradeStatus", Data: *updated})
	}
}

func (s *Service) handleAck(ack protocol.AckMessage) {
	if ack.Cmd != "update" {
		return
	}
	key := strings.ToUpper(strings.TrimSpace(ack.ID))
	s.mu.Lock()
	task, ok := s.upgrades[key]
	if ok {
		task.UpdatedAt = ack.ReceivedAt.Format("15:04:05")
		if ack.Result != "0" {
			task.Stage = "failed"
			task.Message = fmt.Sprintf("终端升级失败 (%s, result=%s)", ack.TargetFile, ack.Result)
		} else if ack.TargetFile == task.ScriptFile {
			task.Stage = "script_ok"
			task.Percent = 25
			task.Message = "升级脚本下载成功，开始执行安装脚本"
		} else {
			task.Stage = "pkg_ok"
			task.Percent = 100
			task.Message = "固件安装成功，终端正在重启"
		}
		cp := *task
		s.mu.Unlock()
		s.schedulePersist(false, true, false)
		s.emit(Event{Type: "upgradeStatus", Data: cp})
		return
	}
	s.mu.Unlock()
}

// ExecCommandBatch executes a shell command on one or more devices concurrently.
func (s *Service) ExecCommandBatch(ctx context.Context, devices []DeviceRef, cmdLine string, timeoutSec int) ([]ExecResult, error) {
	if len(devices) == 0 {
		return nil, fmt.Errorf("请先选择至少一台设备")
	}
	if strings.TrimSpace(cmdLine) == "" {
		return nil, fmt.Errorf("命令不能为空")
	}
	timeout := time.Duration(timeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 12 * time.Second
	}

	results := make([]ExecResult, len(devices))
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Add(1)
		go func(idx int, dev DeviceRef) {
			defer wg.Done()
			ack, err := s.engine.ExecCommand(ctx, dev.ID, dev.TargetIP, cmdLine, timeout)
			if err != nil {
				results[idx] = ExecResult{
					ID:         dev.ID,
					TargetIP:   dev.TargetIP,
					Success:    false,
					Error:      err.Error(),
					ReceivedAt: time.Now().Format("15:04:05.000"),
				}
				return
			}
			recvAt := ack.ReceivedAt
			if recvAt.IsZero() {
				recvAt = time.Now()
			}
			results[idx] = ExecResult{
				ID:         dev.ID,
				TargetIP:   dev.TargetIP,
				Success:    ack.Result == "0",
				Result:     ack.Result,
				Output:     ack.RetInfo,
				ReceivedAt: recvAt.Format("15:04:05.000"),
			}
		}(i, d)
	}
	wg.Wait()
	return results, nil
}
