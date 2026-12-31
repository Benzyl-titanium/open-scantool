package subnet

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const (
	// MaxHostsPerTarget caps single target expansion to protect users from accidentally scanning /8 networks.
	MaxHostsPerTarget = 65536
)

// Target represents a user-defined custom scan target (CIDR, IP range, single IP, or directed broadcast).
type Target struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Expr    string `json:"expr"` // e.g. "192.168.10.0/24", "10.0.1.1-10.0.1.100", "10.0.1.1-254", "172.16.5.20"
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port,omitempty"` // Optional override; defaults to 9528
}

// ParseExpr expands a flexible IPv4 target expression into concrete IPv4 target addresses.
// Supported forms:
//   - Single IP:          "192.168.10.50"
//   - CIDR:               "192.168.10.0/24" (for prefix <= 30, excludes network & broadcast unless /31 or /32; also appends directed broadcast if includeBroadcast is true)
//   - Full IP range:      "192.168.10.10-192.168.10.80"
//   - Shorthand range:    "192.168.10.10-80"
//   - Comma/newline list: "192.168.10.0/24, 10.0.5.10"
func ParseExpr(expr string, includeDirectedBroadcast bool) ([]netip.Addr, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("网段表达式不能为空")
	}

	parts := strings.FieldsFunc(expr, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})

	seen := make(map[netip.Addr]struct{})
	var result []netip.Addr
	add := func(a netip.Addr) error {
		if _, ok := seen[a]; ok {
			return nil
		}
		if len(result) >= MaxHostsPerTarget {
			return fmt.Errorf("目标 IP 数量超过上限 (%d)，请缩小网段范围", MaxHostsPerTarget)
		}
		seen[a] = struct{}{}
		result = append(result, a)
		return nil
	}

	for _, raw := range parts {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}

		switch {
		case strings.Contains(token, "/"):
			prefix, err := netip.ParsePrefix(token)
			if err != nil {
				return nil, fmt.Errorf("无效 CIDR 网段 %q: %w", token, err)
			}
			if !prefix.Addr().Is4() {
				return nil, fmt.Errorf("暂仅支持 IPv4 网段: %q", token)
			}
			prefix = prefix.Masked()
			bits := prefix.Bits()
			hostBits := 32 - bits
			if hostBits > 16 {
				return nil, fmt.Errorf("CIDR %q 主机数过大（最小支持 /16，最多 65536 个地址）", token)
			}
			base := ip4ToUint32(prefix.Addr())
			count := uint32(1) << hostBits
			if bits == 32 {
				if err := add(prefix.Addr()); err != nil {
					return nil, err
				}
			} else if bits == 31 {
				for i := uint32(0); i < 2; i++ {
					if err := add(uint32ToIP4(base + i)); err != nil {
						return nil, err
					}
				}
			} else {
				// Host addresses: base+1 .. base+count-2
				for i := uint32(1); i < count-1; i++ {
					if err := add(uint32ToIP4(base + i)); err != nil {
						return nil, err
					}
				}
				if includeDirectedBroadcast {
					if err := add(uint32ToIP4(base + count - 1)); err != nil {
						return nil, err
					}
				}
			}

		case strings.Contains(token, "-"):
			halves := strings.SplitN(token, "-", 2)
			startStr := strings.TrimSpace(halves[0])
			endStr := strings.TrimSpace(halves[1])
			startAddr, err := netip.ParseAddr(startStr)
			if err != nil || !startAddr.Is4() {
				return nil, fmt.Errorf("无效起始 IP %q", startStr)
			}
			var endAddr netip.Addr
			if !strings.Contains(endStr, ".") {
				lastOctet, err := strconv.Atoi(endStr)
				if err != nil || lastOctet < 0 || lastOctet > 255 {
					return nil, fmt.Errorf("无效结束主机号 %q", endStr)
				}
				b := startAddr.As4()
				b[3] = byte(lastOctet)
				endAddr = netip.AddrFrom4(b)
			} else {
				endAddr, err = netip.ParseAddr(endStr)
				if err != nil || !endAddr.Is4() {
					return nil, fmt.Errorf("无效结束 IP %q", endStr)
				}
			}
			sVal := ip4ToUint32(startAddr)
			eVal := ip4ToUint32(endAddr)
			if eVal < sVal {
				return nil, fmt.Errorf("IP 范围无效: 结束地址 %s 小于起始地址 %s", endAddr, startAddr)
			}
			if eVal-sVal+1 > MaxHostsPerTarget {
				return nil, fmt.Errorf("IP 范围 %q 超过单次上限 %d", token, MaxHostsPerTarget)
			}
			for v := sVal; v <= eVal; v++ {
				if err := add(uint32ToIP4(v)); err != nil {
					return nil, err
				}
			}

		default:
			addr, err := netip.ParseAddr(token)
			if err != nil || !addr.Is4() {
				return nil, fmt.Errorf("无效 IPv4 地址 %q", token)
			}
			if err := add(addr); err != nil {
				return nil, err
			}
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("未解析出任何有效 IP 地址")
	}
	return result, nil
}

// CountExpr returns how many IPv4 hosts an expression expands to, validating syntax at the same time.
func CountExpr(expr string) (int, error) {
	addrs, err := ParseExpr(expr, false)
	if err != nil {
		return 0, err
	}
	return len(addrs), nil
}

// IncrementIP returns ip + offset for sequential batch IP assignment.
func IncrementIP(baseIP string, offset int) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(baseIP))
	if err != nil || !addr.Is4() {
		return "", fmt.Errorf("无效 IPv4 地址 %q", baseIP)
	}
	v := uint64(ip4ToUint32(addr)) + uint64(offset)
	if v > 0xFFFFFFFF {
		return "", fmt.Errorf("IP 地址递增溢出")
	}
	return uint32ToIP4(uint32(v)).String(), nil
}

// LocalInterface describes an active IPv4 network interface on the host machine.
type LocalInterface struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	MAC       string `json:"mac"`
	IP        string `json:"ip"`
	NetMask   string `json:"netMask"`
	CIDR      string `json:"cidr"`
	Broadcast string `json:"broadcast"`
	IsUp      bool   `json:"isUp"`
}

// ListLocalInterfaces enumerates all non-loopback IPv4 interfaces and calculates their directed broadcast address.
func ListLocalInterfaces() ([]LocalInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []LocalInterface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLinkLocalUnicast() {
				continue
			}
			mask := net.IP(ipNet.Mask).To4()
			if mask == nil {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip4[i] | ^mask[i]
			}
			ones, _ := ipNet.Mask.Size()
			netIP := ip4.Mask(ipNet.Mask)
			out = append(out, LocalInterface{
				Index:     iface.Index,
				Name:      iface.Name,
				MAC:       iface.HardwareAddr.String(),
				IP:        ip4.String(),
				NetMask:   mask.String(),
				CIDR:      fmt.Sprintf("%s/%d", netIP.String(), ones),
				Broadcast: bcast.String(),
				IsUp:      true,
			})
		}
	}
	return out, nil
}

// DetectOutboundIP determines which local IPv4 address the OS routing table selects to reach targetIP.
// This is essential for cross-subnet HTTP upgrades so the terminal knows which PC IP to wget from.
func DetectOutboundIP(targetIP string) string {
	targetIP = strings.TrimSpace(targetIP)
	if targetIP == "" {
		targetIP = "8.8.8.8"
	}
	conn, err := net.Dial("udp4", net.JoinHostPort(targetIP, "9528"))
	if err != nil {
		if ifaces, err2 := ListLocalInterfaces(); err2 == nil && len(ifaces) > 0 {
			return ifaces[0].IP
		}
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		return addr.IP.String()
	}
	return ""
}

// IsInLocalSubnet checks whether ipStr belongs to any directly connected local IPv4 subnet.
func IsInLocalSubnet(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				if ipNet.Contains(ip) {
					return true
				}
			}
		}
	}
	return false
}

func ip4ToUint32(a netip.Addr) uint32 {
	b := a.As4()
	return binary.BigEndian.Uint32(b[:])
}

func uint32ToIP4(v uint32) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return netip.AddrFrom4(b)
}
