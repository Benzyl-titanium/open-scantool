package scanner

import (
	"encoding/binary"
	"net"
	"sync/atomic"
)

var (
	ethBroadcastMAC   = net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	mcast230112MAC    = net.HardwareAddr{0x01, 0x00, 0x5e, 0x01, 0x01, 0x02} // 230.1.1.2
	mcast230111MAC    = net.HardwareAddr{0x01, 0x00, 0x5e, 0x01, 0x01, 0x01} // 230.1.1.1
	ipFrameIDCounter  atomic.Uint32
)

// buildL2UDPv4Frame constructs a complete Ethernet + IPv4 + UDP frame suitable for
// Layer-2 injection (bypasses IP routing tables and works even on unconfigured NICs).
func buildL2UDPv4Frame(srcMAC, dstMAC net.HardwareAddr, srcIP, dstIP net.IP, srcPort, dstPort uint16, ttl uint8, payload []byte) []byte {
	if len(srcMAC) != 6 || len(dstMAC) != 6 {
		return nil
	}
	sIP := srcIP.To4()
	if sIP == nil {
		sIP = net.IPv4zero.To4()
	}
	dIP := dstIP.To4()
	if dIP == nil {
		return nil
	}
	if ttl == 0 {
		ttl = 64
	}

	udpLen := 8 + len(payload)
	ipLen := 20 + udpLen
	frame := make([]byte, 14+ipLen)

	// Ethernet header (14 bytes)
	copy(frame[0:6], dstMAC)
	copy(frame[6:12], srcMAC)
	binary.BigEndian.PutUint16(frame[12:14], 0x0800) // EtherType IPv4

	// IPv4 header (20 bytes)
	ip := frame[14 : 14+20]
	ip[0] = 0x45 // Version 4, IHL 5 (20 bytes)
	ip[1] = 0x00 // DSCP/ECN
	binary.BigEndian.PutUint16(ip[2:4], uint16(ipLen))
	binary.BigEndian.PutUint16(ip[4:6], uint16(ipFrameIDCounter.Add(1)))
	binary.BigEndian.PutUint16(ip[6:8], 0x0000)
	ip[8] = ttl
	ip[9] = 17 // Protocol UDP
	copy(ip[12:16], sIP)
	copy(ip[16:20], dIP)
	binary.BigEndian.PutUint16(ip[10:12], ipChecksum(ip))

	// UDP header (8 bytes) + payload
	udp := frame[14+20:]
	binary.BigEndian.PutUint16(udp[0:2], srcPort)
	binary.BigEndian.PutUint16(udp[2:4], dstPort)
	binary.BigEndian.PutUint16(udp[4:6], uint16(udpLen))
	copy(udp[8:], payload)
	binary.BigEndian.PutUint16(udp[6:8], udpChecksum(sIP, dIP, udp))

	return frame
}

// parseL2UDPv4Frame extracts IPv4 source address, UDP ports, and payload from a raw Ethernet frame.
// Supports plain Ethernet II and 802.1Q / QinQ VLAN-tagged frames.
func parseL2UDPv4Frame(frame []byte) (srcIP string, srcPort, dstPort uint16, payload []byte, ok bool) {
	if len(frame) < 14+20+8 {
		return "", 0, 0, nil, false
	}
	offset := 12
	ethType := binary.BigEndian.Uint16(frame[offset : offset+2])
	offset += 2

	// Unwrap up to 2 VLAN tags (802.1Q / 802.1ad)
	for i := 0; i < 2 && (ethType == 0x8100 || ethType == 0x88a8); i++ {
		if len(frame) < offset+4+20+8 {
			return "", 0, 0, nil, false
		}
		ethType = binary.BigEndian.Uint16(frame[offset+2 : offset+4])
		offset += 4
	}
	if ethType != 0x0800 {
		return "", 0, 0, nil, false
	}

	ip := frame[offset:]
	if len(ip) < 20 || ip[0]>>4 != 4 {
		return "", 0, 0, nil, false
	}
	ihl := int(ip[0]&0x0f) * 4
	if ihl < 20 || len(ip) < ihl+8 {
		return "", 0, 0, nil, false
	}
	if ip[9] != 17 { // UDP
		return "", 0, 0, nil, false
	}
	totalLen := int(binary.BigEndian.Uint16(ip[2:4]))
	if totalLen < ihl+8 || totalLen > len(ip) {
		return "", 0, 0, nil, false
	}

	udp := ip[ihl:totalLen]
	udpLen := int(binary.BigEndian.Uint16(udp[4:6]))
	if udpLen < 8 || udpLen > len(udp) {
		return "", 0, 0, nil, false
	}

	srcIP = net.IPv4(ip[12], ip[13], ip[14], ip[15]).String()
	srcPort = binary.BigEndian.Uint16(udp[0:2])
	dstPort = binary.BigEndian.Uint16(udp[2:4])
	payload = append([]byte(nil), udp[8:udpLen]...)
	return srcIP, srcPort, dstPort, payload, true
}

func ipChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i : i+2]))
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum >> 16) + (sum & 0xffff)
	}
	return ^uint16(sum)
}

func udpChecksum(srcIP, dstIP, udpSegment []byte) uint16 {
	var sum uint32
	// IPv4 pseudo-header
	sum += uint32(binary.BigEndian.Uint16(srcIP[0:2]))
	sum += uint32(binary.BigEndian.Uint16(srcIP[2:4]))
	sum += uint32(binary.BigEndian.Uint16(dstIP[0:2]))
	sum += uint32(binary.BigEndian.Uint16(dstIP[2:4]))
	sum += uint32(17) // UDP protocol
	sum += uint32(len(udpSegment))

	for i := 0; i+1 < len(udpSegment); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(udpSegment[i : i+2]))
	}
	if len(udpSegment)%2 == 1 {
		sum += uint32(udpSegment[len(udpSegment)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum >> 16) + (sum & 0xffff)
	}
	cs := ^uint16(sum)
	if cs == 0 {
		return 0xffff
	}
	return cs
}
