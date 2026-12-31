package scanner_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/scanner"
	"github.com/Benzyl-titanium/open-scantool/internal/subnet"
	"github.com/Benzyl-titanium/open-scantool/internal/upgrader"
)

// startMockDevice emulates `root/app/update` wire behavior on localhost:devPort -> replies to clientPort or sender port.
func startMockDevice(t *testing.T, devPort, clientReplyPort int) (func(), func() protocol.Device) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: devPort})
	if err != nil {
		t.Fatalf("mock device listen: %v", err)
	}

	var mu sync.Mutex
	state := &protocol.Device{
		ID:                "02:01:AF:7F:C8:31",
		MAC:               "02:01:AF:7F:C8:31",
		Name:              "6666",
		Type:              "1111",
		Version:           "20240419145152",
		IP:                "127.0.0.1",
		Gateway:           "192.168.0.1",
		NetMask:           "255.255.255.0",
		AutoIP:            "0",
		UpgradeSvrPort:    "11111",
		FreeSpaceKB:       "12345",
		MQTTServerAddress: "127.0.0.1",
		MQTTServerPort:    "21883",
		SN:                "ls20://0201AF7FC831",
		Vendor:            "ls20",
		CheckHost:         "114.114.114.114",
		ModuleInfo4G:      "+usb0_if:192.168.43.100\n+4g_network:OK\n+4g_pb3:YES\n+ttyUSB1",
	}

	done := make(chan struct{})
	go func() {
		buf := make([]byte, 8192)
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
			cmd, _ := msg["cmd"].(string)
			switch cmd {
			case "scan":
				mu.Lock()
				reply := map[string]any{
					"cmd":                 "scan",
					"id":                  state.ID,
					"mac":                 state.MAC,
					"op":                  "manual",
					"type":                state.Type,
					"version":             state.Version,
					"ip":                  state.IP,
					"gw":                  state.Gateway,
					"netMask":             state.NetMask,
					"name":                state.Name,
					"upgradeSvrPort":      state.UpgradeSvrPort,
					"autoip":              state.AutoIP,
					"size":                string(state.FreeSpaceKB),
					"mqtt_server_address": state.MQTTServerAddress,
					"mqtt_server_port":    state.MQTTServerPort,
					"sn":                  state.SN,
					"vendor":              state.Vendor,
					"check_host":          state.CheckHost,
					"4g_module_info":      state.ModuleInfo4G,
				}
				mu.Unlock()
				b, _ := json.Marshal(reply)
				_, _ = conn.WriteToUDP(b, &net.UDPAddr{IP: from.IP, Port: clientReplyPort})

			case "modify":
				mu.Lock()
				id := state.ID
				if msg["id"] != id {
					mu.Unlock()
					continue
				}
				if v, ok := msg["name"].(string); ok {
					state.Name = v
				}
				if v, ok := msg["ip"].(string); ok {
					state.IP = v
				}
				mu.Unlock()
				ack, _ := json.Marshal(map[string]string{
					"cmd":    "modify",
					"result": "0",
					"id":     id,
				})
				_, _ = conn.WriteToUDP(ack, &net.UDPAddr{IP: from.IP, Port: clientReplyPort})

			case "execCmdLine":
				mu.Lock()
				id := state.ID
				mu.Unlock()
				if msg["id"] != id {
					continue
				}
				cmdLine, _ := msg["cmdLine"].(string)
				ack, _ := json.Marshal(map[string]string{
					"cmd":     "execCmdLine",
					"result":  "0",
					"id":      id,
					"retInfo": "executed: " + cmdLine,
				})
				// Mirror `update` source="J" behavior: reply directly to sender's IP:port
				_, _ = conn.WriteToUDP(ack, from)

			case "update":
				mu.Lock()
				id := state.ID
				mu.Unlock()
				if msg["id"] != id {
					continue
				}
				srvIP, _ := msg["serverIP"].(string)
				port, _ := msg["port"].(string)
				targetFile, _ := msg["targetFile"].(string)
				masterPkg, _ := msg["masterPackage"].(string)

				go func(peer *net.UDPAddr) {
					// 1. Download script
					resp1, err := http.Get(fmt.Sprintf("http://%s:%s/%s", srvIP, port, targetFile))
					if err != nil {
						return
					}
					_, _ = io.ReadAll(resp1.Body)
					resp1.Body.Close()

					ack1, _ := json.Marshal(map[string]string{
						"cmd":        "update",
						"result":     "0",
						"targetFile": targetFile,
						"id":         id,
					})
					_, _ = conn.WriteToUDP(ack1, peer)

					// 2. Download masterPackage
					resp2, err := http.Get(fmt.Sprintf("http://%s:%s/%s", srvIP, port, masterPkg))
					if err != nil {
						return
					}
					_, _ = io.ReadAll(resp2.Body)
					resp2.Body.Close()

					ack2, _ := json.Marshal(map[string]string{
						"cmd":        "update",
						"result":     "0",
						"targetFile": masterPkg,
						"id":         id,
					})
					_, _ = conn.WriteToUDP(ack2, peer)
				}(from)
			}
		}
	}()

	getState := func() protocol.Device {
		mu.Lock()
		defer mu.Unlock()
		return *state
	}
	return func() {
		close(done)
		_ = conn.Close()
	}, getState
}

func TestEndToEndProtocolFlow(t *testing.T) {
	const (
		clientPort = 19527
		devicePort = 19528
		httpPort   = 16900
	)

	stopMock, getMockState := startMockDevice(t, devicePort, clientPort)
	defer stopMock()

	ackCh := make(chan protocol.AckMessage, 8)
	eng := scanner.NewEngine(clientPort, devicePort, scanner.Callbacks{
		OnAck: func(ack protocol.AckMessage) {
			ackCh <- ack
		},
	})
	if err := eng.Start(false); err != nil {
		t.Fatalf("engine start: %v", err)
	}
	defer eng.Stop()

	// 1. Custom subnet unicast scan targeting 127.0.0.1
	err := eng.Scan(context.Background(), scanner.ScanOptions{
		IncludeLAN:      false,
		CustomSubnets:   []subnet.Target{{ID: "t1", Name: "Loopback VLAN", Expr: "127.0.0.1", Enabled: true, Port: devicePort}},
		DeviceUDPPort:   devicePort,
		Concurrency:     4,
		RatePerSec:      100,
		WaitAfterSendMs: 400,
		ClearBeforeScan: true,
	})
	if err != nil {
		t.Fatalf("scan error: %v", err)
	}
	devs := eng.Devices()
	if len(devs) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devs))
	}
	if devs[0].ID != "02:01:AF:7F:C8:31" || devs[0].SubnetTag != "Loopback VLAN" {
		t.Fatalf("unexpected device: %+v", devs[0])
	}

	// 2. Cross-subnet unicast modify
	newName := "Speaker-A01"
	newIP := "10.20.30.40"
	ack, err := eng.ModifyDevice(context.Background(), protocol.ModifyConfig{
		ID:       devs[0].ID,
		TargetIP: "127.0.0.1",
		Name:     &newName,
		IP:       &newIP,
	}, 3*time.Second)
	if err != nil {
		t.Fatalf("modify failed: %v", err)
	}
	curMock := getMockState()
	if ack.Result != "0" || curMock.Name != newName || curMock.IP != newIP {
		t.Fatalf("modify mismatch: ack=%+v state=%+v", ack, curMock)
	}

	// 3. Cross-subnet execCmdLine
	execAck, err := eng.ExecCommand(context.Background(), devs[0].ID, "127.0.0.1", "uptime", 3*time.Second)
	if err != nil {
		t.Fatalf("exec failed: %v", err)
	}
	if execAck.Result != "0" || execAck.RetInfo != "executed: uptime" {
		t.Fatalf("unexpected exec ack: %+v", execAck)
	}

	// 4. Local/Cross-subnet HTTP upgrade with script port auto-rewriting
	tmpDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpDir, "comUpgrade"), []byte("#!/bin/sh\nvar4=6900\necho ok\n"), 0o755)
	_ = os.WriteFile(filepath.Join(tmpDir, "bfzd.20261230.tar.bz2"), []byte("FAKE_FIRMWARE_BYTES"), 0o644)

	dlDone := make(chan upgrader.DownloadEvent, 4)
	httpSrv := upgrader.NewServer(tmpDir, httpPort, true, func(ev upgrader.DownloadEvent) {
		if ev.Done {
			dlDone <- ev
		}
	}, nil)
	if err := httpSrv.Start(); err != nil {
		t.Fatalf("http server start: %v", err)
	}
	defer httpSrv.Stop()

	if err := eng.SendUpgradeCommand(devs[0].ID, "127.0.0.1", "127.0.0.1", httpPort, "comUpgrade", "bfzd.20261230.tar.bz2", false); err != nil {
		t.Fatalf("send upgrade: %v", err)
	}

	// Wait for both upgrade ACKs (script + masterPackage)
	gotScriptAck, gotPkgAck := false, false
	deadline := time.After(4 * time.Second)
	for !(gotScriptAck && gotPkgAck) {
		select {
		case a := <-ackCh:
			if a.Cmd == "update" && a.Result == "0" {
				if a.TargetFile == "comUpgrade" {
					gotScriptAck = true
				}
				if a.TargetFile == "bfzd.20261230.tar.bz2" {
					gotPkgAck = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for upgrade ACKs (script=%v pkg=%v)", gotScriptAck, gotPkgAck)
		}
	}
}
