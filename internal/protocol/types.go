package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultDeviceUDPPort is the UDP port the embedded terminal `update` daemon listens on.
	DefaultDeviceUDPPort = 9528
	// DefaultClientUDPPort is the UDP port ScanTool binds to receive replies and ACKs.
	DefaultClientUDPPort = 9527
	// DefaultHTTPPort is the local HTTP port expected by the `comUpgrade` script.
	DefaultHTTPPort = 6900

	// MulticastSendAddr is the multicast group:port the terminal listens on.
	MulticastSendAddr = "230.1.1.2:40001"
	// MulticastRecvAddr is the multicast group:port the terminal replies to when triggered via multicast.
	MulticastRecvAddr = "230.1.1.1:40000"

	// SourceLocalBroadcast ("Z") causes `modify` to reply unicast to sender:9527 AND broadcast 255.255.255.255:9527,
	// whereas `update`/`execCmdLine` broadcast ACK to 255.255.255.255:9527.
	SourceLocalBroadcast = "Z"
	// SourceUnicast ("J") causes `update` and `execCmdLine` to reply unicast directly back to the
	// sender's exact IP and UDP source port — essential for cross-subnet L3 routed communication.
	SourceUnicast = "J"

	// Reboot4GCommand is the exact hardware LED/PB3 power-cycle command used by ScanTool to reboot the 4G module.
	Reboot4GCommand = "echo 0 >/sys/bus/platform/devices/leds/leds/PB3/brightness; sleep 3; echo 1 >/sys/bus/platform/devices/leds/leds/PB3/brightness;"
)

// FlexString unmarshals JSON strings, numbers, or nulls cleanly into a Go string.
type FlexString string

func (f *FlexString) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		*f = FlexString(str)
		return nil
	}
	*f = FlexString(s)
	return nil
}

func (f FlexString) String() string {
	return string(f)
}

// DeviceTypeInfo maps the 4-digit terminal type code to its firmware prefix and human-readable label.
type DeviceTypeInfo struct {
	Code   string `json:"code"`
	Prefix string `json:"prefix"`
	Label  string `json:"label"`
}

var KnownDeviceTypes = map[string]DeviceTypeInfo{
	"1111": {Code: "1111", Prefix: "bfzd", Label: "播放终端/音柱 (bfzd)"},
	"2222": {Code: "2222", Prefix: "bgmb", Label: "壁挂面板 (bgmb)"},
	"3333": {Code: "3333", Prefix: "xfbj", Label: "消防报警 (xfbj)"},
	"4444": {Code: "4444", Prefix: "xhht", Label: "寻呼话筒 (xhht)"},
	"5555": {Code: "5555", Prefix: "cbjz", Label: "采播基站 (cbjz)"},
	"6666": {Code: "6666", Prefix: "zbqh", Label: "主备切换 (zbqh)"},
	"7777": {Code: "7777", Prefix: "ykdb", Label: "遥控点播 (ykdb)"},
}

// LookupDeviceType returns display info for a given device type code.
func LookupDeviceType(code string) DeviceTypeInfo {
	if info, ok := KnownDeviceTypes[code]; ok {
		return info
	}
	return DeviceTypeInfo{Code: code, Prefix: "", Label: fmt.Sprintf("未知类型 (%s)", code)}
}

// Device represents a discovered network broadcast terminal.
type Device struct {
	ID                string     `json:"id"`
	MAC               string     `json:"mac"`
	Name              string     `json:"name"`
	Type              string     `json:"type"`
	TypeLabel         string     `json:"typeLabel"`
	Version           string     `json:"version"`
	IP                string     `json:"ip"`
	SourceIP          string     `json:"sourceIP"` // Actual UDP peer IP (reliable across NAT / cross-subnet)
	Gateway           string     `json:"gw"`
	NetMask           string     `json:"netMask"`
	AutoIP            string     `json:"autoip"` // "0"=static, "1"=DHCP
	UpgradeSvrPort    string     `json:"upgradeSvrPort"`
	FreeSpaceKB       FlexString `json:"size"`
	MQTTServerAddress string     `json:"mqtt_server_address"`
	MQTTServerPort    string     `json:"mqtt_server_port"`
	SN                string     `json:"sn"`
	Vendor            string     `json:"vendor"`
	Secret            string     `json:"secret,omitempty"`
	SIPAccount        string     `json:"sip_account"`
	SIPPassword       string     `json:"sip_password"`
	SIPServerAddress  string     `json:"sip_server_address"`
	SIPServerPort     string     `json:"sip_server_port"`
	SIPDomain         string     `json:"sip_domain"`
	CheckHost         string     `json:"check_host"`
	ModuleInfo4G      string     `json:"4g_module_info"`
	Op                string     `json:"op"`

	// Runtime discovery metadata (not from device JSON)
	Online        bool      `json:"online"`        // true = responded in current session; false = loaded from disk cache
	DiscoveryMode string    `json:"discoveryMode"` // "lan", "multicast", "l2cross", "subnet"
	SubnetTag     string    `json:"subnetTag"`     // Which custom subnet/NIC found this device
	LastSeen      time.Time `json:"lastSeen"`
	LastSeenText  string    `json:"lastSeenText"`
}

// EffectiveIP returns the best IP to reach this device over UDP.
func (d Device) EffectiveIP() string {
	if d.SourceIP != "" && d.SourceIP != "0.0.0.0" {
		return d.SourceIP
	}
	return d.IP
}

// ScanRequest is sent to UDP port 9528 to trigger a device info response.
type ScanRequest struct {
	Cmd string `json:"cmd"`
}

// RawPacket is used to inspect incoming UDP JSON packets before decoding by `cmd`.
type RawPacket struct {
	Cmd        string     `json:"cmd"`
	ID         string     `json:"id"`
	Result     FlexString `json:"result"`
	TargetFile string     `json:"targetFile"`
	RetInfo    string     `json:"retInfo"`
}

// ModifyConfig holds the configurable parameters for a single terminal.
// Nil pointer fields are omitted so existing values on the device are preserved.
type ModifyConfig struct {
	ID                string  `json:"id"`
	TargetIP          string  `json:"targetIP"` // Unicast target IP (empty = broadcast on LAN)
	IP                *string `json:"ip,omitempty"`
	Gateway           *string `json:"gw,omitempty"`
	NetMask           *string `json:"netMask,omitempty"`
	Name              *string `json:"name,omitempty"`
	AutoIP            *string `json:"autoip,omitempty"`
	UpgradeSvrPort    *string `json:"upgradeSvrPort,omitempty"`
	MQTTServerAddress *string `json:"mqtt_server_address,omitempty"`
	MQTTServerPort    *string `json:"mqtt_server_port,omitempty"`
	SN                *string `json:"sn,omitempty"`
	Vendor            *string `json:"vendor,omitempty"`
	Secret            *string `json:"secret,omitempty"`
	SIPAccount        *string `json:"sip_account,omitempty"`
	SIPPassword       *string `json:"sip_password,omitempty"`
	SIPServerAddress  *string `json:"sip_server_address,omitempty"`
	SIPServerPort     *string `json:"sip_server_port,omitempty"`
	SIPDomain         *string `json:"sip_domain,omitempty"`
	CheckHost         *string `json:"check_host,omitempty"`
}

// UpgradeRequest triggers the local HTTP firmware upgrade flow on a terminal.
type UpgradeRequest struct {
	Cmd           string `json:"cmd"`
	ID            string `json:"id"`
	Source        string `json:"source"`
	ServerIP      string `json:"serverIP"`
	Port          string `json:"port"`
	TargetFile    string `json:"targetFile"`
	FileAlias     string `json:"fileAlias"`
	MasterPackage string `json:"masterPackage"`
}

// ExecCmdRequest triggers remote shell execution on a terminal.
type ExecCmdRequest struct {
	Cmd     string `json:"cmd"`
	ID      string `json:"id"`
	Source  string `json:"source"`
	CmdLine string `json:"cmdLine"`
}

// AckMessage represents a unified ACK response for modify, update, or execCmdLine.
type AckMessage struct {
	Cmd        string    `json:"cmd"`
	ID         string    `json:"id"`
	Result     string    `json:"result"` // "0" = success, "-1" = failure
	TargetFile string    `json:"targetFile,omitempty"`
	RetInfo    string    `json:"retInfo,omitempty"`
	SourceIP   string    `json:"sourceIP"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// Parse4GInfo extracts structured fields from the terminal's `4g_module_info` text blob.
type Info4G struct {
	Raw         string `json:"raw"`
	USBIfIP     string `json:"usbIfIP"`
	NetworkOK   string `json:"networkOK"`
	PB3Present  string `json:"pb3Present"`
	TTYUSBFound bool   `json:"ttyUSBFound"`
}

func Parse4GInfo(raw string) Info4G {
	info := Info4G{Raw: raw}
	if raw == "" || strings.Contains(raw, "faile to read") {
		return info
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "+usb0_if:"):
			info.USBIfIP = strings.TrimSpace(strings.TrimPrefix(line, "+usb0_if:"))
		case strings.HasPrefix(line, "+4g_network:"):
			info.NetworkOK = strings.TrimSpace(strings.TrimPrefix(line, "+4g_network:"))
		case strings.HasPrefix(line, "+4g_pb3:"):
			info.PB3Present = strings.TrimSpace(strings.TrimPrefix(line, "+4g_pb3:"))
		case strings.Contains(line, "ttyUSB"):
			info.TTYUSBFound = true
		}
	}
	return info
}
