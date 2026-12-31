//go:build linux

package scanner

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// l2RawSocket provides optional zero-CGo Linux AF_PACKET Layer-2 frame capture and injection.
// When permitted (CAP_NET_RAW or root), it completely bypasses strict rp_filter, missing gateways,
// and unconfigured NIC IPv4 addresses so mismatched-subnet devices on the same L2 switch are always found.
type l2RawSocket struct {
	fd         int
	listenPort uint16
	mcastPort  uint16
	closed     atomic.Bool
	mu         sync.Mutex
	onPacket   func(payload []byte, srcIP string)
}

func htons(v uint16) uint16 {
	return (v<<8)&0xff00 | (v>>8)&0x00ff
}

func startL2Raw(listenPort, mcastPort int, onPacket func(payload []byte, srcIP string)) *l2RawSocket {
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, int(htons(unix.ETH_P_IP)))
	if err != nil {
		return nil
	}
	_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 1024*1024)
	_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 0, Usec: 350000})

	s := &l2RawSocket{
		fd:         fd,
		listenPort: uint16(listenPort),
		mcastPort:  uint16(mcastPort),
		onPacket:   onPacket,
	}
	s.joinL2MulticastOnAllNICs()
	go s.readLoop()
	return s
}

func (s *l2RawSocket) Close() {
	if s == nil {
		return
	}
	if s.closed.Swap(true) {
		return
	}
	s.mu.Lock()
	fd := s.fd
	s.fd = -1
	s.mu.Unlock()
	if fd >= 0 {
		_ = unix.Close(fd)
	}
}

func (s *l2RawSocket) joinL2MulticastOnAllNICs() {
	if s == nil || s.closed.Load() {
		return
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	s.mu.Lock()
	fd := s.fd
	s.mu.Unlock()
	if fd < 0 {
		return
	}

	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 || len(ifi.HardwareAddr) != 6 {
			continue
		}
		var mreq unix.PacketMreq
		mreq.Ifindex = int32(ifi.Index)
		mreq.Type = unix.PACKET_MR_MULTICAST
		mreq.Alen = 6
		copy(mreq.Address[:6], mcast230111MAC)
		_ = unix.SetsockoptPacketMreq(fd, unix.SOL_PACKET, unix.PACKET_ADD_MEMBERSHIP, &mreq)
	}
}

func (s *l2RawSocket) readLoop() {
	buf := make([]byte, 65536)
	for !s.closed.Load() {
		s.mu.Lock()
		fd := s.fd
		s.mu.Unlock()
		if fd < 0 {
			return
		}
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			if err == unix.EAGAIN || err == unix.EWOULDBLOCK || err == unix.EINTR {
				continue
			}
			if s.closed.Load() {
				return
			}
			continue
		}
		if n < 14+20+8 {
			continue
		}
		srcIP, _, dstPort, payload, ok := parseL2UDPv4Frame(buf[:n])
		if !ok || len(payload) == 0 || payload[0] != '{' {
			continue
		}
		if dstPort != s.listenPort && dstPort != s.mcastPort {
			continue
		}
		if s.onPacket != nil {
			s.onPacket(payload, srcIP)
		}
	}
}

// SendRawL2 injects raw Layer-2 broadcast (255.255.255.255:<devicePort>) and/or multicast
// (230.1.1.2:40001) frames out every selected UP interface — even interfaces without an IPv4 address.
func (s *l2RawSocket) SendRawL2(selectedNICs []string, srcPort, devicePort int, payload []byte, sendBroadcast, sendMulticast bool) {
	if s == nil || s.closed.Load() {
		return
	}
	s.joinL2MulticastOnAllNICs()

	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	selectedSet := make(map[string]bool)
	for _, n := range selectedNICs {
		selectedSet[n] = true
	}

	s.mu.Lock()
	fd := s.fd
	s.mu.Unlock()
	if fd < 0 {
		return
	}

	mcastDstIP := net.IPv4(230, 1, 1, 2)
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 || len(ifi.HardwareAddr) != 6 {
			continue
		}
		srcIP := firstIPv4OfInterface(&ifi)
		if len(selectedSet) > 0 && !selectedSet[ifi.Name] && (srcIP == nil || !selectedSet[srcIP.String()]) {
			continue
		}

		if sendBroadcast {
			frame := buildL2UDPv4Frame(ifi.HardwareAddr, ethBroadcastMAC, srcIP, net.IPv4bcast, uint16(srcPort), uint16(devicePort), 64, payload)
			if len(frame) > 0 {
				var sa unix.SockaddrLinklayer
				sa.Protocol = htons(unix.ETH_P_IP)
				sa.Ifindex = ifi.Index
				sa.Halen = 6
				copy(sa.Addr[:6], ethBroadcastMAC)
				_ = unix.Sendto(fd, frame, 0, &sa)
			}
		}
		if sendMulticast {
			frame := buildL2UDPv4Frame(ifi.HardwareAddr, mcast230112MAC, srcIP, mcastDstIP, uint16(srcPort), 40001, 2, payload)
			if len(frame) > 0 {
				var sa unix.SockaddrLinklayer
				sa.Protocol = htons(unix.ETH_P_IP)
				sa.Ifindex = ifi.Index
				sa.Halen = 6
				copy(sa.Addr[:6], mcast230112MAC)
				_ = unix.Sendto(fd, frame, 0, &sa)
			}
		}
	}
}

func firstIPv4OfInterface(ifi *net.Interface) net.IP {
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok {
			if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
				return ip4
			}
		}
	}
	return nil
}

// checkLinuxRPFilterWarning checks whether strict rp_filter=1 is active on any selected/UP NIC,
// which can drop incoming L2 packets from mismatched subnets unless CAP_NET_RAW is granted.
func checkLinuxRPFilterWarning(selectedNICs []string) string {
	readInt := func(p string) int {
		b, err := os.ReadFile(p)
		if err != nil {
			return 0
		}
		v, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return v
	}
	allVal := readInt("/proc/sys/net/ipv4/conf/all/rp_filter")

	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	selectedSet := make(map[string]bool)
	for _, n := range selectedNICs {
		selectedSet[n] = true
	}

	var strict []string
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(selectedSet) > 0 && !selectedSet[ifi.Name] {
			continue
		}
		if !ifaceHasIPv4(&ifi) {
			continue
		}
		ifVal := readInt(fmt.Sprintf("/proc/sys/net/ipv4/conf/%s/rp_filter", ifi.Name))
		eff := ifVal
		if allVal > eff {
			eff = allVal
		}
		if eff == 1 {
			strict = append(strict, ifi.Name)
		}
	}
	if len(strict) == 0 {
		return ""
	}
	return fmt.Sprintf("检测到网卡 [%s] 启用了严格 rp_filter=1，可能丢弃二层异网段终端回包；如需免改本机 IP 扫描不同网段，可执行 sudo setcap cap_net_raw+ep ./open-scantool 或将 rp_filter 调整为 2", strings.Join(strict, ", "))
}
