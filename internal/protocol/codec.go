package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// EncodeScan builds the `{"cmd":"scan"}` payload.
func EncodeScan() ([]byte, error) {
	return json.Marshal(ScanRequest{Cmd: "scan"})
}

// EncodeModify builds a `modify` command payload.
// Per reverse-engineering of `root/app/update`, `source: "Z"` causes the device to send its ACK
// unicast to `<sender_ip>:9527` first, then broadcast `255.255.255.255:9527` — working both on LAN and cross-subnet.
func EncodeModify(cfg ModifyConfig) ([]byte, error) {
	if cfg.ID == "" {
		return nil, fmt.Errorf("device id is required")
	}
	payload := map[string]any{
		"cmd":    "modify",
		"id":     cfg.ID,
		"source": SourceLocalBroadcast,
	}
	setIfPresent := func(key string, val *string) {
		if val != nil {
			payload[key] = *val
		}
	}
	setIfPresent("ip", cfg.IP)
	setIfPresent("gw", cfg.Gateway)
	setIfPresent("netMask", cfg.NetMask)
	setIfPresent("name", cfg.Name)
	setIfPresent("autoip", cfg.AutoIP)
	setIfPresent("upgradeSvrPort", cfg.UpgradeSvrPort)
	setIfPresent("mqtt_server_address", cfg.MQTTServerAddress)
	setIfPresent("mqtt_server_port", cfg.MQTTServerPort)
	setIfPresent("sn", cfg.SN)
	setIfPresent("vendor", cfg.Vendor)
	setIfPresent("secret", cfg.Secret)
	setIfPresent("sip_account", cfg.SIPAccount)
	setIfPresent("sip_password", cfg.SIPPassword)
	setIfPresent("sip_server_address", cfg.SIPServerAddress)
	setIfPresent("sip_server_port", cfg.SIPServerPort)
	setIfPresent("sip_domain", cfg.SIPDomain)
	setIfPresent("check_host", cfg.CheckHost)

	return json.Marshal(payload)
}

// EncodeUpgrade builds an `update` command payload.
// Using source="J" instructs `root/app/update` to send both ACKs unicast directly back to the
// sender's IP and source UDP port, which works across L3 routers/VLANs as well as local LAN.
func EncodeUpgrade(deviceID, serverIP string, httpPort int, scriptName, masterPackage string, useBroadcastAck bool) ([]byte, error) {
	if deviceID == "" {
		return nil, fmt.Errorf("device id is required")
	}
	if serverIP == "" {
		return nil, fmt.Errorf("server IP is required")
	}
	if scriptName == "" {
		scriptName = "comUpgrade"
	}
	if httpPort <= 0 {
		httpPort = DefaultHTTPPort
	}
	src := SourceUnicast
	if useBroadcastAck {
		src = SourceLocalBroadcast
	}
	return json.Marshal(UpgradeRequest{
		Cmd:           "update",
		ID:            deviceID,
		Source:        src,
		ServerIP:      serverIP,
		Port:          fmt.Sprintf("%d", httpPort),
		TargetFile:    scriptName,
		FileAlias:     scriptName,
		MasterPackage: masterPackage,
	})
}

// EncodeExecCmd builds an `execCmdLine` command payload.
func EncodeExecCmd(deviceID, cmdLine string, useBroadcastAck bool) ([]byte, error) {
	if deviceID == "" {
		return nil, fmt.Errorf("device id is required")
	}
	if cmdLine == "" {
		return nil, fmt.Errorf("command line is required")
	}
	src := SourceUnicast
	if useBroadcastAck {
		src = SourceLocalBroadcast
	}
	return json.Marshal(ExecCmdRequest{
		Cmd:     "execCmdLine",
		ID:      deviceID,
		Source:  src,
		CmdLine: cmdLine,
	})
}

// DecodePacket parses a raw UDP packet from a terminal into either a Device (scan) or AckMessage.
func DecodePacket(data []byte, sourceIP string) (*Device, *AckMessage, error) {
	trimmed := bytes.TrimRight(bytes.TrimSpace(data), "\x00")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("invalid JSON packet")
	}

	var head RawPacket
	if err := json.Unmarshal(trimmed, &head); err != nil {
		return nil, nil, fmt.Errorf("parse packet header: %w", err)
	}

	now := time.Now()
	switch head.Cmd {
	case "scan":
		var dev Device
		if err := json.Unmarshal(trimmed, &dev); err != nil {
			return nil, nil, fmt.Errorf("parse scan device: %w", err)
		}
		if dev.ID == "" && dev.MAC != "" {
			dev.ID = dev.MAC
		}
		if dev.MAC == "" && dev.ID != "" {
			dev.MAC = dev.ID
		}
		dev.SourceIP = sourceIP
		dev.TypeLabel = LookupDeviceType(dev.Type).Label
		dev.LastSeen = now
		dev.LastSeenText = now.Format("2006-01-02 15:04:05")
		return &dev, nil, nil

	case "modify", "update", "execCmdLine":
		ack := &AckMessage{
			Cmd:        head.Cmd,
			ID:         head.ID,
			Result:     head.Result.String(),
			TargetFile: head.TargetFile,
			RetInfo:    head.RetInfo,
			SourceIP:   sourceIP,
			ReceivedAt: now,
		}
		return nil, ack, nil

	default:
		return nil, nil, fmt.Errorf("unknown cmd %q", head.Cmd)
	}
}
