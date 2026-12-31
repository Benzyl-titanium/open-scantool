package service_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Benzyl-titanium/open-scantool/internal/config"
	"github.com/Benzyl-titanium/open-scantool/internal/service"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
)

func startTinyMockDevice(t *testing.T, devPort, replyPort int) func() {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: devPort})
	if err != nil {
		t.Fatalf("mock listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-done:
					return
				default:
					continue
				}
			}
			var msg map[string]any
			if err := json.Unmarshal(buf[:n], &msg); err != nil {
				continue
			}
			switch msg["cmd"] {
			case "scan":
				reply := map[string]any{
					"cmd":                 "scan",
					"id":                  "AA:BB:CC:DD:EE:01",
					"mac":                 "AA:BB:CC:DD:EE:01",
					"type":                "1111",
					"version":             "20260101000000",
					"ip":                  "192.168.50.10",
					"gw":                  "192.168.50.1",
					"netMask":             "255.255.255.0",
					"name":                "Zone-1",
					"autoip":              "0",
					"sn":                  "ls20://AABBCCDDEE01",
					"mqtt_server_address": "192.168.50.2",
					"mqtt_server_port":    "21883",
				}
				b, _ := json.Marshal(reply)
				_, _ = conn.WriteToUDP(b, &net.UDPAddr{IP: from.IP, Port: replyPort})
			case "modify":
				ack, _ := json.Marshal(map[string]string{
					"cmd":    "modify",
					"result": "0",
					"id":     "AA:BB:CC:DD:EE:01",
				})
				_, _ = conn.WriteToUDP(ack, &net.UDPAddr{IP: from.IP, Port: replyPort})
			}
		}
	}()
	return func() {
		close(done)
		_ = conn.Close()
	}
}

func TestPersistenceAcrossRestarts(t *testing.T) {
	const (
		clientPort = 29527
		devicePort = 29528
		httpPort   = 26900
	)
	stopMock := startTinyMockDevice(t, devicePort, clientPort)
	defer stopMock()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	fwDir := filepath.Join(dir, "program")
	_ = os.MkdirAll(fwDir, 0o755)
	_ = os.WriteFile(filepath.Join(fwDir, "comUpgrade"), []byte("#!/bin/sh\necho ok\n"), 0o755)
	_ = os.WriteFile(filepath.Join(fwDir, "bfzd.test.tar.bz2"), []byte("DATA"), 0o644)

	// Session 1: configure, scan, modify, start upgrade, and shutdown
	svc1 := service.New(cfgPath)
	cfg := svc1.GetConfig()
	cfg.ClientUDPPort = clientPort
	cfg.DeviceUDPPort = devicePort
	cfg.HTTPPort = httpPort
	cfg.EnableMulticast = false
	cfg.ScanTimeoutMs = 300
	cfg.FirmwareDir = fwDir
	cfg.Theme = "light"
	cfg.ClearBeforeScan = true
	cfg.LastQuickExpr = "127.0.0.1"
	cfg.LastUpgradeServerIP = "127.0.0.1"
	cfg.LastOpsCmd = "uptime"
	cfg.CustomCommands = []config.SavedCommand{{ID: "c1", Name: "查看时间", Cmd: "date"}}
	cfg.CmdHistory = []string{"ifconfig", "uptime"}
	cfg.CustomSubnets = []subnet.Target{
		{ID: "s1", Name: "TestLoopback", Expr: "127.0.0.1", Port: devicePort, Enabled: true},
	}
	if err := svc1.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if err := svc1.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := svc1.StartScan(context.Background(), "subnets", true); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	if got := svc1.Devices(); len(got) != 1 || got[0].SN != "ls20://AABBCCDDEE01" || !got[0].Online {
		t.Fatalf("unexpected scanned devices: %+v", got)
	}

	newGW := "192.168.50.254"
	newName := "Zone-Updated"
	res, err := svc1.BatchModify(context.Background(), service.BatchModifyRequest{
		Devices:    []service.DeviceRef{{ID: "AA:BB:CC:DD:EE:01", TargetIP: "127.0.0.1"}},
		Gateway:    &newGW,
		NamePrefix: newName,
		TimeoutSec: 3,
	})
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("BatchModify failed: res=%+v err=%v", res, err)
	}

	if _, err := svc1.StartUpgrade(service.UpgradeStartRequest{
		Devices:       []service.DeviceRef{{ID: "AA:BB:CC:DD:EE:01", TargetIP: "127.0.0.1"}},
		ScriptFile:    "comUpgrade",
		MasterPackage: "bfzd.test.tar.bz2",
		ServerIP:      "127.0.0.1",
	}); err != nil {
		t.Fatalf("StartUpgrade: %v", err)
	}

	svc1.Shutdown()

	// Verify all persistence files exist on disk
	for _, f := range []string{"config.json", "devices.json", "upgrade_tasks.json", "logs.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("expected persisted file %s to exist: %v", f, err)
		}
	}

	// Session 2: reopen from the same configPath and verify full restoration
	svc2 := service.New(cfgPath)
	defer svc2.Shutdown()

	cfg2 := svc2.GetConfig()
	if cfg2.Theme != "light" || !cfg2.ClearBeforeScan || cfg2.LastQuickExpr != "127.0.0.1" ||
		cfg2.LastUpgradeServerIP != "127.0.0.1" || cfg2.LastOpsCmd != "uptime" || len(cfg2.CustomSubnets) != 1 ||
		len(cfg2.CustomCommands) != 1 || cfg2.CustomCommands[0].Cmd != "date" || len(cfg2.CmdHistory) != 2 {
		t.Fatalf("restored config mismatch: %+v", cfg2)
	}

	devs2 := svc2.Devices()
	if len(devs2) != 1 {
		t.Fatalf("expected 1 restored device, got %d", len(devs2))
	}
	if devs2[0].ID != "AA:BB:CC:DD:EE:01" || devs2[0].SN != "ls20://AABBCCDDEE01" ||
		devs2[0].Gateway != newGW || devs2[0].Name != newName || devs2[0].Online {
		t.Fatalf("restored device mismatch (expected Online=false for cached): %+v", devs2[0])
	}

	tasks2 := svc2.GetUpgradeTasks()
	if len(tasks2) != 1 || tasks2[0].MasterPackage != "bfzd.test.tar.bz2" {
		t.Fatalf("restored upgrade tasks mismatch: %+v", tasks2)
	}

	if len(svc2.Logs()) == 0 {
		t.Fatalf("expected persisted logs to be restored")
	}

	// Single-device removal and clear operations must persist across restart
	if !svc2.RemoveDevice("AA:BB:CC:DD:EE:01") {
		t.Fatalf("expected RemoveDevice to return true")
	}
	svc2.ClearUpgradeTasks()
	svc2.ClearLogs()
	svc2.Shutdown()

	svc3 := service.New(cfgPath)
	defer svc3.Shutdown()
	if len(svc3.Devices()) != 0 || len(svc3.GetUpgradeTasks()) != 0 || len(svc3.Logs()) != 0 {
		t.Fatalf("expected cleared state to persist: devs=%d tasks=%d logs=%d",
			len(svc3.Devices()), len(svc3.GetUpgradeTasks()), len(svc3.Logs()))
	}
}
