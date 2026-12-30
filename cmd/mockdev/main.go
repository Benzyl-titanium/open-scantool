package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// Standalone broadcast terminal simulator (emulates embedded Linux `root/app/update`)
// for development, CI testing, and UI demonstrations without physical hardware.
func main() {
	bindIP := flag.String("bind", "0.0.0.0", "绑定监听 IP")
	port := flag.Int("port", 9528, "模拟终端 UDP 监听端口")
	replyPort := flag.Int("reply-port", 9527, "ScanTool 接收端口")
	mac := flag.String("mac", "02:01:AF:7F:C8:31", "模拟设备 MAC/ID")
	name := flag.String("name", "8001", "设备编号")
	devType := flag.String("type", "1111", "设备类型码 (1111=bfzd, 4444=xhht)")
	version := flag.String("version", "20240419145152", "当前固件版本")
	flag.Parse()

	cfg := map[string]string{
		"id":                  *mac,
		"mac":                 *mac,
		"name":                *name,
		"type":                *devType,
		"version":             *version,
		"ip":                  "192.168.10.101",
		"gw":                  "192.168.10.1",
		"netMask":             "255.255.255.0",
		"autoip":              "0",
		"upgradeSvrPort":      "11111",
		"size":                "28672",
		"mqtt_server_address": "192.168.10.10",
		"mqtt_server_port":    "21883",
		"sn":                  "ls20://" + strings.ReplaceAll(*mac, ":", ""),
		"vendor":              "ls20",
		"sip_account":         "1001",
		"sip_password":        "",
		"sip_server_address":  "192.168.10.10",
		"sip_server_port":     "5060",
		"sip_domain":          "192.168.10.10",
		"check_host":          "114.114.114.114",
		"4g_module_info":      "+usb0_if:192.168.43.100\n+4g_network:OK\n+4g_pb3:YES\n+ttyUSB1",
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(*bindIP), Port: *port})
	if err != nil {
		log.Fatalf("listen UDP %s:%d failed: %v", *bindIP, *port, err)
	}
	defer conn.Close()
	log.Printf("[mockdev] 模拟广播终端启动 id=%s name=%s 监听 %s:%d", *mac, *name, *bindIP, *port)

	buf := make([]byte, 8192)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal(buf[:n], &msg); err != nil {
			continue
		}
		cmd, _ := msg["cmd"].(string)
		log.Printf("[mockdev] recv cmd=%s from %s", cmd, from)

		switch cmd {
		case "scan":
			resp := map[string]any{"cmd": "scan", "op": "manual"}
			for k, v := range cfg {
				resp[k] = v
			}
			b, _ := json.Marshal(resp)
			_, _ = conn.WriteToUDP(b, &net.UDPAddr{IP: from.IP, Port: *replyPort})

		case "modify":
			if msg["id"] != cfg["id"] {
				continue
			}
			for k := range cfg {
				if k == "id" || k == "mac" || k == "type" || k == "version" {
					continue
				}
				if v, ok := msg[k].(string); ok {
					cfg[k] = v
				}
			}
			ack, _ := json.Marshal(map[string]string{"cmd": "modify", "result": "0", "id": cfg["id"]})
			_, _ = conn.WriteToUDP(ack, &net.UDPAddr{IP: from.IP, Port: *replyPort})
			log.Printf("[mockdev] 配置已更新 ip=%s name=%s autoip=%s", cfg["ip"], cfg["name"], cfg["autoip"])

		case "execCmdLine":
			if msg["id"] != cfg["id"] {
				continue
			}
			cmdLine, _ := msg["cmdLine"].(string)
			ack, _ := json.Marshal(map[string]string{
				"cmd":     "execCmdLine",
				"result":  "0",
				"id":      cfg["id"],
				"retInfo": fmt.Sprintf("[mock %s] OK: %s\n", time.Now().Format("15:04:05"), cmdLine),
			})
			_, _ = conn.WriteToUDP(ack, from)

		case "update":
			if msg["id"] != cfg["id"] {
				continue
			}
			srvIP, _ := msg["serverIP"].(string)
			httpPort, _ := msg["port"].(string)
			targetFile, _ := msg["targetFile"].(string)
			masterPkg, _ := msg["masterPackage"].(string)
			go func(peer *net.UDPAddr) {
				u1 := fmt.Sprintf("http://%s:%s/%s", srvIP, httpPort, targetFile)
				resp1, err := http.Get(u1)
				if err != nil {
					log.Printf("[mockdev] download %s failed: %v", u1, err)
					return
				}
				_, _ = io.ReadAll(resp1.Body)
				resp1.Body.Close()
				ack1, _ := json.Marshal(map[string]string{"cmd": "update", "result": "0", "targetFile": targetFile, "id": cfg["id"]})
				_, _ = conn.WriteToUDP(ack1, peer)

				time.Sleep(500 * time.Millisecond)
				u2 := fmt.Sprintf("http://%s:%s/%s", srvIP, httpPort, masterPkg)
				resp2, err := http.Get(u2)
				if err != nil {
					log.Printf("[mockdev] download %s failed: %v", u2, err)
					return
				}
				_, _ = io.ReadAll(resp2.Body)
				resp2.Body.Close()
				ack2, _ := json.Marshal(map[string]string{"cmd": "update", "result": "0", "targetFile": masterPkg, "id": cfg["id"]})
				_, _ = conn.WriteToUDP(ack2, peer)
				log.Printf("[mockdev] 模拟升级完成: %s", masterPkg)
			}(from)
		}
	}
}
