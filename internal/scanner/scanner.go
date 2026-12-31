package scanner

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
)

// ScanProgress reports live progress for LAN and custom cross-subnet scans.
type ScanProgress struct {
	Running       bool   `json:"running"`
	Phase         string `json:"phase"`         // "idle", "lan", "subnet", "done"
	CurrentTarget string `json:"currentTarget"` // Active CIDR/range label
	Sent          int    `json:"sent"`
	Total         int    `json:"total"`
	Found         int    `json:"found"`
	Message       string `json:"message"`
}

// ScanOptions controls what a scan run probes.
type ScanOptions struct {
	IncludeLAN               bool            `json:"includeLAN"`
	IncludeMulticast         bool            `json:"includeMulticast"`
	IncludeDirectedBroadcast bool            `json:"includeDirectedBroadcast"`
	SelectedNICs             []string        `json:"selectedNICs"`
	CustomSubnets            []subnet.Target `json:"customSubnets"`
	DeviceUDPPort            int             `json:"deviceUDPPort"`
	Concurrency              int             `json:"concurrency"`
	RatePerSec               int             `json:"ratePerSec"`
	WaitAfterSendMs          int             `json:"waitAfterSendMs"`
	ClearBeforeScan          bool            `json:"clearBeforeScan"`
}

// Callbacks allows GUI / Web SSE / CLI consumers to subscribe to live engine events.
type Callbacks struct {
	OnDevice   func(dev protocol.Device)
	OnAck      func(ack protocol.AckMessage)
	OnProgress func(p ScanProgress)
	OnLog      func(level, message string)
}

// Engine manages UDP sockets, device discovery (LAN + multi-NIC + multicast + custom subnets),
// device configuration, firmware upgrade triggers, and remote shell execution.
type Engine struct {
	mu            sync.RWMutex
	listenPort    int
	devicePort    int
	conn          *net.UDPConn
	mcastConn     *net.UDPConn
	running       bool
	stopCh        chan struct{}
	devices       map[string]protocol.Device // keyed by normalized device ID (or SourceIP fallback)
	ipToSubnetTag map[string]string          // tracks which custom subnet probed an IP
	callbacks     Callbacks

	scanMu     sync.Mutex
	scanCancel context.CancelFunc
	progress   ScanProgress

	ackMu      sync.Mutex
	ackWaiters map[string][]chan protocol.AckMessage
}

func NewEngine(listenPort, devicePort int, cb Callbacks) *Engine {
	if listenPort <= 0 {
		listenPort = protocol.DefaultClientUDPPort
	}
	if devicePort <= 0 {
		devicePort = protocol.DefaultDeviceUDPPort
	}
	return &Engine{
		listenPort:    listenPort,
		devicePort:    devicePort,
		devices:       make(map[string]protocol.Device),
		ipToSubnetTag: make(map[string]string),
		callbacks:     cb,
		ackWaiters:    make(map[string][]chan protocol.AckMessage),
		progress:      ScanProgress{Phase: "idle"},
	}
}

func (e *Engine) log(level, format string, args ...any) {
	if e.callbacks.OnLog != nil {
		e.callbacks.OnLog(level, fmt.Sprintf(format, args...))
	}
}

// Start opens the UDP listener on 0.0.0.0:<listenPort> and optionally joins multicast 230.1.1.1:40000.
func (e *Engine) Start(enableMulticast bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return nil
	}

	lc := net.ListenConfig{Control: setUDPSocketOptions}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", e.listenPort))
	if err != nil {
		return fmt.Errorf("绑定 UDP 端口 %d 失败（请检查是否被旧版 ScanTool 占用）: %w", e.listenPort, err)
	}
	udpConn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return fmt.Errorf("unexpected packet conn type")
	}
	_ = udpConn.SetReadBuffer(2 * 1024 * 1024)
	_ = udpConn.SetWriteBuffer(1 * 1024 * 1024)

	e.conn = udpConn
	e.stopCh = make(chan struct{})
	e.running = true

	go e.readLoop(udpConn, "udp")

	if enableMulticast {
		if mAddr, err := net.ResolveUDPAddr("udp4", protocol.MulticastRecvAddr); err == nil {
			if mc, err := net.ListenMulticastUDP("udp4", nil, mAddr); err == nil {
				_ = mc.SetReadBuffer(512 * 1024)
				e.mcastConn = mc
				go e.readLoop(mc, "multicast")
			} else {
				e.log("warn", "组播接收 %s 初始化失败（不影响广播与跨网段单播）: %v", protocol.MulticastRecvAddr, err)
			}
		}
	}

	e.log("info", "UDP 引擎已启动，监听端口 :%d（终端端口 :%d）", e.listenPort, e.devicePort)
	return nil
}

// Stop closes sockets and cancels any active scan.
func (e *Engine) Stop() {
	e.CancelScan()
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running {
		return
	}
	e.running = false
	close(e.stopCh)
	if e.conn != nil {
		_ = e.conn.Close()
		e.conn = nil
	}
	if e.mcastConn != nil {
		_ = e.mcastConn.Close()
		e.mcastConn = nil
	}
}

// Restart re-binds sockets when user changes ports or multicast settings.
func (e *Engine) Restart(listenPort, devicePort int, enableMulticast bool) error {
	e.Stop()
	e.mu.Lock()
	if listenPort > 0 {
		e.listenPort = listenPort
	}
	if devicePort > 0 {
		e.devicePort = devicePort
	}
	e.mu.Unlock()
	return e.Start(enableMulticast)
}

func (e *Engine) ListenPort() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.listenPort
}

func (e *Engine) readLoop(conn *net.UDPConn, transport string) {
	buf := make([]byte, 65536)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-e.stopCh:
				return
			default:
				if ne, ok := err.(net.Error); ok && ne.Temporary() {
					continue
				}
				return
			}
		}
		if n <= 0 || remote == nil {
			continue
		}
		payload := append([]byte(nil), buf[:n]...)
		srcIP := remote.IP.String()
		e.handleIncoming(payload, srcIP, transport)
	}
}

func (e *Engine) handleIncoming(payload []byte, srcIP, transport string) {
	dev, ack, err := protocol.DecodePacket(payload, srcIP)
	if err != nil {
		return
	}

	if dev != nil {
		key := strings.ToUpper(strings.TrimSpace(dev.ID))
		if key == "" {
			key = srcIP
		}

		e.mu.Lock()
		tag := e.ipToSubnetTag[srcIP]
		if tag != "" {
			dev.DiscoveryMode = "subnet"
			dev.SubnetTag = tag
		} else if transport == "multicast" {
			dev.DiscoveryMode = "multicast"
			dev.SubnetTag = "组播 230.1.1.x"
		} else if subnet.IsInLocalSubnet(srcIP) {
			dev.DiscoveryMode = "lan"
			dev.SubnetTag = "局域网"
		} else {
			dev.DiscoveryMode = "subnet"
			dev.SubnetTag = "跨网段"
		}
		e.devices[key] = *dev
		foundCount := len(e.devices)
		e.mu.Unlock()

		e.scanMu.Lock()
		e.progress.Found = foundCount
		prog := e.progress
		e.scanMu.Unlock()

		if e.callbacks.OnDevice != nil {
			e.callbacks.OnDevice(*dev)
		}
		if e.callbacks.OnProgress != nil && prog.Running {
			e.callbacks.OnProgress(prog)
		}
		return
	}

	if ack != nil {
		e.log("info", "收到终端 ACK [%s] id=%s ip=%s result=%s file=%s",
			ack.Cmd, ack.ID, ack.SourceIP, ack.Result, ack.TargetFile)
		e.dispatchAck(*ack)
		if e.callbacks.OnAck != nil {
			e.callbacks.OnAck(*ack)
		}
	}
}

func ackKey(cmd, id string) string {
	return cmd + "|" + strings.ToUpper(strings.TrimSpace(id))
}

func (e *Engine) registerAckWaiter(cmd, id string) (chan protocol.AckMessage, func()) {
	key := ackKey(cmd, id)
	ch := make(chan protocol.AckMessage, 8)
	e.ackMu.Lock()
	e.ackWaiters[key] = append(e.ackWaiters[key], ch)
	e.ackMu.Unlock()

	cleanup := func() {
		e.ackMu.Lock()
		defer e.ackMu.Unlock()
		list := e.ackWaiters[key]
		for i, c := range list {
			if c == ch {
				e.ackWaiters[key] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(e.ackWaiters[key]) == 0 {
			delete(e.ackWaiters, key)
		}
	}
	return ch, cleanup
}

func (e *Engine) dispatchAck(ack protocol.AckMessage) {
	key := ackKey(ack.Cmd, ack.ID)
	e.ackMu.Lock()
	waiters := append([]chan protocol.AckMessage(nil), e.ackWaiters[key]...)
	e.ackMu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- ack:
		default:
		}
	}
}

// ClearDevices empties the current discovered device table.
func (e *Engine) ClearDevices() {
	e.mu.Lock()
	e.devices = make(map[string]protocol.Device)
	e.ipToSubnetTag = make(map[string]string)
	e.mu.Unlock()
}

// LoadDevices restores previously persisted devices into the engine cache.
func (e *Engine) LoadDevices(devs []protocol.Device) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range devs {
		key := strings.ToUpper(strings.TrimSpace(d.ID))
		if key == "" {
			key = strings.TrimSpace(d.EffectiveIP())
		}
		if key == "" {
			continue
		}
		if d.TypeLabel == "" && d.Type != "" {
			d.TypeLabel = protocol.LookupDeviceType(d.Type).Label
		}
		if d.LastSeenText == "" && !d.LastSeen.IsZero() {
			d.LastSeenText = d.LastSeen.Format("2006-01-02 15:04:05")
		}
		e.devices[key] = d
	}
}

// UpdateDevice applies an in-place mutation to a cached device if present and returns the updated copy.
func (e *Engine) UpdateDevice(id string, fn func(*protocol.Device)) (protocol.Device, bool) {
	key := strings.ToUpper(strings.TrimSpace(id))
	e.mu.Lock()
	defer e.mu.Unlock()
	dev, ok := e.devices[key]
	if !ok {
		return protocol.Device{}, false
	}
	fn(&dev)
	e.devices[key] = dev
	return dev, true
}

// Devices returns a deterministic IP-sorted snapshot of discovered devices.
func (e *Engine) Devices() []protocol.Device {
	e.mu.RLock()
	out := make([]protocol.Device, 0, len(e.devices))
	for _, d := range e.devices {
		out = append(out, d)
	}
	e.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		ai, erri := netip.ParseAddr(out[i].EffectiveIP())
		aj, errj := netip.ParseAddr(out[j].EffectiveIP())
		if erri == nil && errj == nil {
			if cmp := ai.Compare(aj); cmp != 0 {
				return cmp < 0
			}
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Progress returns the latest scan progress.
func (e *Engine) Progress() ScanProgress {
	e.scanMu.Lock()
	defer e.scanMu.Unlock()
	return e.progress
}

func (e *Engine) updateProgress(fn func(p *ScanProgress)) {
	e.scanMu.Lock()
	fn(&e.progress)
	p := e.progress
	e.scanMu.Unlock()
	if e.callbacks.OnProgress != nil {
		e.callbacks.OnProgress(p)
	}
}

// CancelScan stops an active scan if one is running.
func (e *Engine) CancelScan() {
	e.scanMu.Lock()
	cancel := e.scanCancel
	e.scanCancel = nil
	e.scanMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// sendPacket transmits raw JSON bytes from our bound UDP listener socket (`:9527`) so that
// terminal replies using either fixed port 9527 or `recvfrom` sender source port always reach us.
func (e *Engine) sendPacket(ip string, port int, payload []byte) error {
	e.mu.RLock()
	conn := e.conn
	e.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("UDP 引擎未启动")
	}
	addr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", ip, port))
	if err != nil {
		return err
	}
	_, err = conn.WriteToUDP(payload, addr)
	return err
}

// sendFromNICBroadcast sends a broadcast packet explicitly bound to a specific local NIC IP
// so multi-NIC hosts (VPN, Docker, VMware, dual Ethernet) reliably emit broadcasts on each selected NIC.
func sendFromNICBroadcast(localIP, bcastIP string, port int, payload []byte) error {
	lc := net.ListenConfig{Control: setUDPSocketOptions}
	pc, err := lc.ListenPacket(context.Background(), "udp4", localIP+":0")
	if err != nil {
		return err
	}
	defer pc.Close()
	dst, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", bcastIP, port))
	if err != nil {
		return err
	}
	_, err = pc.WriteTo(payload, dst)
	return err
}

// Scan executes LAN broadcast/multicast and/or custom cross-subnet unicast scans.
func (e *Engine) Scan(parentCtx context.Context, opts ScanOptions) error {
	e.CancelScan()

	if opts.ClearBeforeScan {
		e.ClearDevices()
	}
	if opts.DeviceUDPPort <= 0 {
		e.mu.RLock()
		opts.DeviceUDPPort = e.devicePort
		e.mu.RUnlock()
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 64
	}
	if opts.RatePerSec <= 0 {
		opts.RatePerSec = 500
	}
	if opts.WaitAfterSendMs <= 0 {
		opts.WaitAfterSendMs = 1800
	}

	ctx, cancel := context.WithCancel(parentCtx)
	e.scanMu.Lock()
	e.scanCancel = cancel
	e.progress = ScanProgress{
		Running: true,
		Phase:   "lan",
		Found:   len(e.Devices()),
		Message: "正在准备扫描...",
	}
	e.scanMu.Unlock()
	defer func() {
		cancel()
		e.scanMu.Lock()
		e.scanCancel = nil
		e.progress.Running = false
		if e.progress.Phase != "idle" {
			e.progress.Phase = "done"
		}
		e.progress.Found = len(e.Devices())
		p := e.progress
		e.scanMu.Unlock()
		if e.callbacks.OnProgress != nil {
			e.callbacks.OnProgress(p)
		}
	}()

	scanPayload, err := protocol.EncodeScan()
	if err != nil {
		return err
	}

	type probeTask struct {
		ip   string
		port int
		tag  string
	}
	var subnetTasks []probeTask

	for _, t := range opts.CustomSubnets {
		if !t.Enabled {
			continue
		}
		addrs, err := subnet.ParseExpr(t.Expr, opts.IncludeDirectedBroadcast)
		if err != nil {
			e.log("warn", "跳过无效自定义网段 %q (%s): %v", t.Name, t.Expr, err)
			continue
		}
		port := t.Port
		if port <= 0 {
			port = opts.DeviceUDPPort
		}
		tag := t.Name
		if tag == "" {
			tag = t.Expr
		}
		for _, a := range addrs {
			subnetTasks = append(subnetTasks, probeTask{
				ip:   a.String(),
				port: port,
				tag:  tag,
			})
		}
	}

	lanCount := 0
	if opts.IncludeLAN {
		lanCount = 1
	}
	totalTasks := lanCount + len(subnetTasks)
	if totalTasks == 0 {
		e.updateProgress(func(p *ScanProgress) {
			p.Message = "未选择局域网或任何启用的自定义网段"
		})
		return nil
	}

	var sent atomic.Int64
	e.updateProgress(func(p *ScanProgress) {
		p.Total = totalTasks
		p.Sent = 0
		p.Message = fmt.Sprintf("开始扫描（共 %d 个探测目标）", totalTasks)
	})

	// Phase 1: Multi-NIC LAN Broadcast + Multicast
	if opts.IncludeLAN {
		e.updateProgress(func(p *ScanProgress) {
			p.Phase = "lan"
			p.CurrentTarget = "局域网广播/组播"
			p.Message = "正在发送多网卡局域网广播..."
		})

		// 1a. Global limited broadcast via main socket
		if err := e.sendPacket("255.255.255.255", opts.DeviceUDPPort, scanPayload); err != nil {
			e.log("warn", "发送 255.255.255.255 广播失败: %v", err)
		}

		// 1b. Per-NIC directed broadcast + limited broadcast (fixes multi-NIC / VMware / Docker issues)
		ifaces, err := subnet.ListLocalInterfaces()
		if err == nil {
			selectedSet := make(map[string]bool)
			for _, n := range opts.SelectedNICs {
				selectedSet[n] = true
			}
			for _, nic := range ifaces {
				if len(selectedSet) > 0 && !selectedSet[nic.Name] && !selectedSet[nic.IP] {
					continue
				}
				_ = e.sendPacket(nic.Broadcast, opts.DeviceUDPPort, scanPayload)
				_ = sendFromNICBroadcast(nic.IP, nic.Broadcast, opts.DeviceUDPPort, scanPayload)
				_ = sendFromNICBroadcast(nic.IP, "255.255.255.255", opts.DeviceUDPPort, scanPayload)
			}
		}

		// 1c. Multicast scan (230.1.1.2:40001)
		if opts.IncludeMulticast {
			if mAddr, err := net.ResolveUDPAddr("udp4", protocol.MulticastSendAddr); err == nil {
				e.mu.RLock()
				conn := e.conn
				e.mu.RUnlock()
				if conn != nil {
					_, _ = conn.WriteToUDP(scanPayload, mAddr)
				}
			}
		}

		sent.Add(1)
		e.updateProgress(func(p *ScanProgress) {
			p.Sent = int(sent.Load())
		})
	}

	// Phase 2: Custom Cross-Subnet Unicast Scan (rate-limited concurrent pool)
	if len(subnetTasks) > 0 {
		e.log("info", "开始跨网段自定义扫描，共 %d 个 IP（并发=%d，速率=%d/s）",
			len(subnetTasks), opts.Concurrency, opts.RatePerSec)

		// Record tags for attribution
		e.mu.Lock()
		for _, task := range subnetTasks {
			e.ipToSubnetTag[task.ip] = task.tag
		}
		e.mu.Unlock()

		e.updateProgress(func(p *ScanProgress) {
			p.Phase = "subnet"
			p.CurrentTarget = subnetTasks[0].tag
			p.Message = fmt.Sprintf("正在跨网段扫描 %d 个地址...", len(subnetTasks))
		})

		interval := time.Second / time.Duration(opts.RatePerSec)
		if interval < 200*time.Microsecond {
			interval = 200 * time.Microsecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		taskCh := make(chan probeTask, opts.Concurrency*2)
		var wg sync.WaitGroup
		workers := opts.Concurrency
		if workers > len(subnetTasks) {
			workers = len(subnetTasks)
		}

		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range taskCh {
					if ctx.Err() != nil {
						return
					}
					_ = e.sendPacket(t.ip, t.port, scanPayload)
					cur := int(sent.Add(1))
					if cur%25 == 0 || cur == totalTasks {
						e.updateProgress(func(p *ScanProgress) {
							p.Sent = cur
							p.CurrentTarget = t.tag
							p.Found = len(e.Devices())
							p.Message = fmt.Sprintf("跨网段扫描中 [%s] %d / %d", t.tag, cur, totalTasks)
						})
					}
				}
			}()
		}

	feedLoop:
		for _, t := range subnetTasks {
			select {
			case <-ctx.Done():
				break feedLoop
			case <-ticker.C:
				select {
				case taskCh <- t:
				case <-ctx.Done():
					break feedLoop
				}
			}
		}
		close(taskCh)
		wg.Wait()
	}

	// Wait briefly for in-flight UDP replies to arrive
	if ctx.Err() == nil {
		e.updateProgress(func(p *ScanProgress) {
			p.Message = "等待终端响应..."
		})
		timer := time.NewTimer(time.Duration(opts.WaitAfterSendMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}

	found := len(e.Devices())
	e.updateProgress(func(p *ScanProgress) {
		p.Found = found
		if ctx.Err() != nil {
			p.Message = fmt.Sprintf("扫描已停止，共发现 %d 台设备", found)
		} else {
			p.Message = fmt.Sprintf("扫描完成，共发现 %d 台设备", found)
		}
	})
	e.log("info", "扫描完成，共发现 %d 台设备", found)
	return nil
}

// ModifyDevice sends a `modify` configuration command and waits for ACK (up to timeout).
// Works both on local LAN and across L3 subnets via unicast to targetIP:9528.
func (e *Engine) ModifyDevice(ctx context.Context, cfg protocol.ModifyConfig, timeout time.Duration) (*protocol.AckMessage, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	payload, err := protocol.EncodeModify(cfg)
	if err != nil {
		return nil, err
	}

	ch, cleanup := e.registerAckWaiter("modify", cfg.ID)
	defer cleanup()

	e.mu.RLock()
	port := e.devicePort
	e.mu.RUnlock()

	targetIP := strings.TrimSpace(cfg.TargetIP)
	if targetIP != "" && targetIP != "0.0.0.0" {
		if err := e.sendPacket(targetIP, port, payload); err != nil {
			return nil, fmt.Errorf("发送配置到 %s:%d 失败: %w", targetIP, port, err)
		}
		// If device is on local LAN, also send a directed broadcast fallback in case device IP is mismatched
		if subnet.IsInLocalSubnet(targetIP) {
			_ = e.sendPacket("255.255.255.255", port, payload)
		}
	} else {
		if err := e.sendPacket("255.255.255.255", port, payload); err != nil {
			return nil, fmt.Errorf("广播发送配置失败: %w", err)
		}
	}

	e.log("info", "已下发配置到设备 id=%s target=%s", cfg.ID, targetIP)

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ack := <-ch:
		return &ack, nil
	case <-timer.C:
		return nil, fmt.Errorf("等待设备 %s 配置确认超时（%v）", cfg.ID, timeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SendUpgradeCommand triggers a terminal to download `scriptName` and `masterPackage` from local HTTP server.
// Uses source="J" by default so ACKs return unicast across subnets as well as on LAN.
func (e *Engine) SendUpgradeCommand(deviceID, targetIP, serverIP string, httpPort int, scriptName, masterPackage string, useBroadcastAck bool) error {
	payload, err := protocol.EncodeUpgrade(deviceID, serverIP, httpPort, scriptName, masterPackage, useBroadcastAck)
	if err != nil {
		return err
	}
	e.mu.RLock()
	port := e.devicePort
	e.mu.RUnlock()

	dst := strings.TrimSpace(targetIP)
	if dst == "" {
		dst = "255.255.255.255"
	}
	if err := e.sendPacket(dst, port, payload); err != nil {
		return fmt.Errorf("发送升级指令到 %s:%d 失败: %w", dst, port, err)
	}
	e.log("info", "已发送升级指令 id=%s target=%s http://%s:%d/%s (%s)",
		deviceID, dst, serverIP, httpPort, scriptName, masterPackage)
	return nil
}

// ExecCommand sends `execCmdLine` to a device and waits for its output (`retInfo`).
func (e *Engine) ExecCommand(ctx context.Context, deviceID, targetIP, cmdLine string, timeout time.Duration) (*protocol.AckMessage, error) {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	payload, err := protocol.EncodeExecCmd(deviceID, cmdLine, false)
	if err != nil {
		return nil, err
	}

	ch, cleanup := e.registerAckWaiter("execCmdLine", deviceID)
	defer cleanup()

	e.mu.RLock()
	port := e.devicePort
	e.mu.RUnlock()

	dst := strings.TrimSpace(targetIP)
	if dst == "" {
		dst = "255.255.255.255"
	}
	if err := e.sendPacket(dst, port, payload); err != nil {
		return nil, fmt.Errorf("发送远程命令到 %s:%d 失败: %w", dst, port, err)
	}
	e.log("info", "已发送远程命令 id=%s target=%s cmd=%q", deviceID, dst, cmdLine)

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ack := <-ch:
		return &ack, nil
	case <-timer.C:
		return nil, fmt.Errorf("等待设备 %s 命令执行结果超时（%v）", deviceID, timeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
