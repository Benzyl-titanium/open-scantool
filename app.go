package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/Benzyl-titanium/open-scantool/internal/config"
	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/scanner"
	"github.com/Benzyl-titanium/open-scantool/internal/service"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
)

// App exposes Go backend methods directly to the Wails desktop WebView frontend.
type App struct {
	ctx   context.Context
	svc   *service.Service
	unsub func()
}

func NewApp() *App {
	return &App{
		svc: service.New(""),
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.unsub = a.svc.Subscribe(func(ev service.Event) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "scantool:"+ev.Type, ev.Data)
		}
	})
	_ = a.svc.Start()
}

func (a *App) shutdown(ctx context.Context) {
	if a.unsub != nil {
		a.unsub()
	}
	a.svc.Shutdown()
}

func (a *App) GetAppInfo() map[string]any {
	return map[string]any{
		"name":       "OpenScanTool",
		"version":    Version,
		"mode":       "desktop",
		"configPath": a.svc.ConfigPath(),
		"dataDir":    a.svc.DataDir(),
		"l2Mode":     a.svc.L2DiscoveryMode(),
		"reboot4g":   protocol.Reboot4GCommand,
	}
}

func (a *App) GetConfig() config.AppConfig {
	return a.svc.GetConfig()
}

func (a *App) SaveConfig(cfg config.AppConfig) error {
	return a.svc.SaveConfig(cfg)
}

func (a *App) ListInterfaces() ([]subnet.LocalInterface, error) {
	return a.svc.ListInterfaces()
}

func (a *App) ValidateSubnetExpr(expr string) (int, error) {
	return a.svc.ValidateSubnetExpr(expr)
}

func (a *App) DetectServerIP(targetIP string) string {
	return a.svc.DetectServerIP(targetIP)
}

func (a *App) GetDevices() []protocol.Device {
	return a.svc.Devices()
}

func (a *App) ClearDevices() {
	a.svc.ClearDevices()
}

func (a *App) RemoveDevice(id string) bool {
	return a.svc.RemoveDevice(id)
}

func (a *App) GetScanProgress() scanner.ScanProgress {
	return a.svc.ScanProgress()
}

func (a *App) StartScan(mode string, clearBefore bool) error {
	go func() {
		_ = a.svc.StartScan(a.ctx, mode, clearBefore)
	}()
	return nil
}

func (a *App) ScanCustomExpr(expr string, port int, clearBefore bool) error {
	if _, err := a.svc.ValidateSubnetExpr(expr); err != nil {
		return err
	}
	go func() {
		_ = a.svc.ScanCustomExpr(a.ctx, expr, port, clearBefore)
	}()
	return nil
}

func (a *App) StopScan() {
	a.svc.StopScan()
}

func (a *App) BatchModify(req service.BatchModifyRequest) ([]service.ModifyResult, error) {
	return a.svc.BatchModify(a.ctx, req)
}

func (a *App) GetFirmwareStatus() (service.FirmwareStatus, error) {
	return a.svc.GetFirmwareStatus()
}

func (a *App) PickAndImportFirmware() ([]string, error) {
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择升级脚本或固件包（如 comUpgrade、bfzd.*.tar.bz2）",
		Filters: []runtime.FileFilter{
			{DisplayName: "固件包与升级脚本", Pattern: "*.tar.bz2;*.tar.gz;comUpgrade;*"},
		},
	})
	if err != nil {
		return nil, err
	}
	var imported []string
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		name, err := a.svc.ImportFirmwareFile(p)
		if err != nil {
			return imported, fmt.Errorf("导入 %s 失败: %w", p, err)
		}
		imported = append(imported, name)
	}
	return imported, nil
}

func (a *App) PickFirmwareDir() (string, error) {
	cfg := a.svc.GetConfig()
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "选择固件存放目录",
		DefaultDirectory: cfg.FirmwareDir,
	})
	if err != nil || dir == "" {
		return cfg.FirmwareDir, err
	}
	cfg.FirmwareDir = dir
	if err := a.svc.SaveConfig(cfg); err != nil {
		return "", err
	}
	return dir, nil
}

func (a *App) DeleteFirmwareFile(name string) error {
	return a.svc.DeleteFirmwareFile(name)
}

func (a *App) StartUpgrade(req service.UpgradeStartRequest) ([]service.UpgradeTaskState, error) {
	return a.svc.StartUpgrade(req)
}

func (a *App) GetUpgradeTasks() []service.UpgradeTaskState {
	return a.svc.GetUpgradeTasks()
}

func (a *App) ClearUpgradeTasks() {
	a.svc.ClearUpgradeTasks()
}

func (a *App) ExecCommandBatch(devices []service.DeviceRef, cmdLine string, timeoutSec int) ([]service.ExecResult, error) {
	return a.svc.ExecCommandBatch(a.ctx, devices, cmdLine, timeoutSec)
}

func (a *App) Parse4GInfo(raw string) protocol.Info4G {
	return protocol.Parse4GInfo(raw)
}

func (a *App) GetLogs() []service.LogEntry {
	return a.svc.Logs()
}

func (a *App) ClearLogs() {
	a.svc.ClearLogs()
}
