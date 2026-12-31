package scanner

import (
	"context"
	"fmt"
	"net"
	"runtime"

	"golang.org/x/net/ipv4"
)

// openMultiNICMulticastListener binds a reusable UDP4 socket on 0.0.0.0:<port> and joins
// the multicast group on EVERY active non-loopback IPv4 interface so Layer-2 cross-subnet
// multicast replies (230.1.1.1:40000) are received regardless of which NIC is the default route.
func openMultiNICMulticastListener(groupIP string, port int) (*net.UDPConn, *ipv4.PacketConn, []string, error) {
	lc := net.ListenConfig{Control: setUDPSocketOptions}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return nil, nil, nil, err
	}
	udpConn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, nil, nil, fmt.Errorf("unexpected packet conn type")
	}
	_ = udpConn.SetReadBuffer(1024 * 1024)

	p := ipv4.NewPacketConn(udpConn)
	joined := joinMulticastOnAllNICs(p, groupIP)
	return udpConn, p, joined, nil
}

// joinMulticastOnAllNICs ensures the multicast group is joined on every currently UP
// multicast-capable IPv4 interface (safe to re-call before scans to pick up hot-plugged NICs).
func joinMulticastOnAllNICs(p *ipv4.PacketConn, groupIP string) []string {
	if p == nil {
		return nil
	}
	grp := net.ParseIP(groupIP)
	if grp == nil {
		return nil
	}
	groupAddr := &net.UDPAddr{IP: grp}

	ifaces, err := net.Interfaces()
	if err != nil {
		if err2 := p.JoinGroup(nil, groupAddr); err2 == nil {
			return []string{"default"}
		}
		return nil
	}

	var joined []string
	for i := range ifaces {
		ifi := ifaces[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if !ifaceHasIPv4(&ifi) {
			continue
		}
		if err := p.JoinGroup(&ifi, groupAddr); err == nil {
			joined = append(joined, ifi.Name)
		}
	}
	if len(joined) == 0 {
		if err := p.JoinGroup(nil, groupAddr); err == nil {
			joined = append(joined, "default")
		}
	}
	return joined
}

func ifaceHasIPv4(ifi *net.Interface) bool {
	addrs, err := ifi.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil {
			return true
		}
	}
	return false
}

// sendPerNICMulticast transmits a multicast UDP datagram explicitly out a specific NIC
// using IP_MULTICAST_IF (works unprivileged on Linux, macOS, and Windows).
func sendPerNICMulticast(iface *net.Interface, localIP string, dst *net.UDPAddr, payload []byte) error {
	bindAddr := "0.0.0.0:0"
	if runtime.GOOS == "windows" && localIP != "" {
		bindAddr = localIP + ":0"
	}
	lc := net.ListenConfig{Control: setUDPSocketOptions}
	pc, err := lc.ListenPacket(context.Background(), "udp4", bindAddr)
	if err != nil {
		return err
	}
	defer pc.Close()

	p := ipv4.NewPacketConn(pc)
	if iface != nil {
		_ = p.SetMulticastInterface(iface)
	}
	_ = p.SetMulticastTTL(2)
	_ = p.SetMulticastLoopback(false)

	var cm *ipv4.ControlMessage
	if iface != nil && runtime.GOOS != "windows" {
		cm = &ipv4.ControlMessage{IfIndex: iface.Index}
	}
	_, err = p.WriteTo(payload, cm, dst)
	return err
}

// sendPerNICLimitedBroadcast sends a 255.255.255.255 limited broadcast explicitly out a
// specific NIC. On Linux, IP_PKTINFO (ControlMessage.IfIndex) routes 255.255.255.255 out
// that exact interface without needing root; on Windows/macOS, binding to localIP selects the NIC.
func sendPerNICLimitedBroadcast(iface *net.Interface, localIP string, port int, payload []byte) error {
	dst := &net.UDPAddr{IP: net.IPv4bcast, Port: port}
	lc := net.ListenConfig{Control: setUDPSocketOptions}

	if runtime.GOOS == "linux" && iface != nil {
		pc, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:0")
		if err != nil {
			return err
		}
		defer pc.Close()
		p := ipv4.NewPacketConn(pc)
		cm := &ipv4.ControlMessage{
			IfIndex: iface.Index,
			Src:     net.ParseIP(localIP),
		}
		_, err = p.WriteTo(payload, cm, dst)
		return err
	}

	// Windows / macOS / fallback
	bindAddr := localIP + ":0"
	if localIP == "" {
		bindAddr = "0.0.0.0:0"
	}
	pc, err := lc.ListenPacket(context.Background(), "udp4", bindAddr)
	if err != nil {
		return err
	}
	defer pc.Close()
	_, err = pc.WriteTo(payload, dst)
	return err
}
