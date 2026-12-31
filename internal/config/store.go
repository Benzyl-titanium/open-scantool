package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
)

// SavedCommand represents a user-defined reusable remote shell snippet.
type SavedCommand struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cmd  string `json:"cmd"`
}

// AppConfig stores persisted user settings (custom subnets, ports, scan behavior, upgrade folder, UI state).
type AppConfig struct {
	ClientUDPPort            int             `json:"clientUDPPort"`
	DeviceUDPPort            int             `json:"deviceUDPPort"`
	HTTPPort                 int             `json:"httpPort"`
	EnableMulticast          bool            `json:"enableMulticast"`
	IncludeDirectedBroadcast bool            `json:"includeDirectedBroadcast"`
	ScanConcurrency          int             `json:"scanConcurrency"`
	ScanRatePerSec           int             `json:"scanRatePerSec"`
	ScanTimeoutMs            int             `json:"scanTimeoutMs"`
	SelectedNICs             []string        `json:"selectedNICs"` // empty = all active NICs
	CustomSubnets            []subnet.Target `json:"customSubnets"`
	FirmwareDir              string          `json:"firmwareDir"`
	OverrideServerIP         string          `json:"overrideServerIP"`
	AutoRewriteScriptPort    bool            `json:"autoRewriteScriptPort"`
	Theme                    string          `json:"theme"`
	ClearBeforeScan          bool            `json:"clearBeforeScan"`
	LastQuickExpr            string          `json:"lastQuickExpr"`
	LastUpgradeServerIP      string          `json:"lastUpgradeServerIP"`
	LastOpsCmd               string          `json:"lastOpsCmd"`
	CustomCommands           []SavedCommand  `json:"customCommands"`
	CmdHistory               []string        `json:"cmdHistory"`
}

// DefaultConfig returns sensible defaults ready for both LAN and cross-subnet workflows.
func DefaultConfig() AppConfig {
	return AppConfig{
		ClientUDPPort:            protocol.DefaultClientUDPPort,
		DeviceUDPPort:            protocol.DefaultDeviceUDPPort,
		HTTPPort:                 protocol.DefaultHTTPPort,
		EnableMulticast:          true,
		IncludeDirectedBroadcast: true,
		ScanConcurrency:          64,
		ScanRatePerSec:           500,
		ScanTimeoutMs:            2500,
		SelectedNICs:             []string{},
		CustomSubnets:            []subnet.Target{},
		FirmwareDir:              detectDefaultFirmwareDir(),
		OverrideServerIP:         "",
		AutoRewriteScriptPort:    true,
		Theme:                    "dark",
		ClearBeforeScan:          false,
		LastQuickExpr:            "",
		LastUpgradeServerIP:      "",
		LastOpsCmd:               "",
		CustomCommands:           []SavedCommand{},
		CmdHistory:               []string{},
	}
}

func detectDefaultFirmwareDir() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "program"),
			filepath.Join(dir, "..", "program"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "program"),
			filepath.Join(wd, "..", "program"),
		)
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			return abs
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil {
		p := filepath.Join(cfgDir, "open-scantool", "program")
		_ = os.MkdirAll(p, 0o755)
		return p
	}
	return "program"
}

// Store handles thread-safe loading and saving of AppConfig.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  AppConfig
}

func NewStore(customPath string) *Store {
	path := customPath
	if path == "" {
		base, err := os.UserConfigDir()
		if err != nil || base == "" {
			base = "."
		}
		path = filepath.Join(base, "open-scantool", "config.json")
	}
	s := &Store{
		path: path,
		cfg:  DefaultConfig(),
	}
	_ = s.Load()
	return s
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Dir() string {
	return filepath.Dir(s.path)
}

// EnsureSaved writes the current config to disk if the config file does not exist yet.
func (s *Store) EnsureSaved() error {
	if _, err := os.Stat(s.path); err == nil {
		return nil
	}
	return s.Save(s.Get())
}

// WriteJSONAtomic marshals v as indented JSON and atomically replaces path via temp file + rename.
func WriteJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ReadJSON reads and unmarshals a JSON file into dst.
func ReadJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	s.normalize(&cfg)
	s.cfg = cfg
	return nil
}

func (s *Store) Get() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.SelectedNICs = append([]string{}, s.cfg.SelectedNICs...)
	cp.CustomSubnets = append([]subnet.Target{}, s.cfg.CustomSubnets...)
	cp.CustomCommands = append([]SavedCommand{}, s.cfg.CustomCommands...)
	cp.CmdHistory = append([]string{}, s.cfg.CmdHistory...)
	return cp
}

func (s *Store) Save(cfg AppConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.normalize(&cfg)
	s.cfg = cfg
	return WriteJSONAtomic(s.path, cfg)
}

func (s *Store) normalize(cfg *AppConfig) {
	if cfg.ClientUDPPort <= 0 || cfg.ClientUDPPort > 65535 {
		cfg.ClientUDPPort = protocol.DefaultClientUDPPort
	}
	if cfg.DeviceUDPPort <= 0 || cfg.DeviceUDPPort > 65535 {
		cfg.DeviceUDPPort = protocol.DefaultDeviceUDPPort
	}
	if cfg.HTTPPort <= 0 || cfg.HTTPPort > 65535 {
		cfg.HTTPPort = protocol.DefaultHTTPPort
	}
	if cfg.ScanConcurrency <= 0 {
		cfg.ScanConcurrency = 64
	}
	if cfg.ScanConcurrency > 512 {
		cfg.ScanConcurrency = 512
	}
	if cfg.ScanRatePerSec <= 0 {
		cfg.ScanRatePerSec = 500
	}
	if cfg.ScanTimeoutMs <= 0 {
		cfg.ScanTimeoutMs = 2500
	}
	if cfg.FirmwareDir == "" {
		cfg.FirmwareDir = detectDefaultFirmwareDir()
	}
	if cfg.SelectedNICs == nil {
		cfg.SelectedNICs = []string{}
	}
	if cfg.CustomSubnets == nil {
		cfg.CustomSubnets = []subnet.Target{}
	}
	if cfg.CustomCommands == nil {
		cfg.CustomCommands = []SavedCommand{}
	}
	if cfg.CmdHistory == nil {
		cfg.CmdHistory = []string{}
	}
	if len(cfg.CmdHistory) > 100 {
		cfg.CmdHistory = cfg.CmdHistory[len(cfg.CmdHistory)-100:]
	}
	if cfg.Theme != "light" && cfg.Theme != "dark" {
		cfg.Theme = "dark"
	}
}
