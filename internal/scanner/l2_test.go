package scanner

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestL2UDPv4FrameRoundTrip(t *testing.T) {
	srcMAC := net.HardwareAddr{0xaa, 0xbb, 0xcc, 0x11, 0x22, 0x33}
	srcIP := net.IPv4(192, 168, 124, 10)
	dstIP := net.IPv4(230, 1, 1, 2)
	payload := []byte(`{"cmd":"scan"}`)

	frame := buildL2UDPv4Frame(srcMAC, mcast230112MAC, srcIP, dstIP, 9527, 40001, 2, payload)
	if len(frame) != 14+20+8+len(payload) {
		t.Fatalf("unexpected frame len: %d", len(frame))
	}

	// Verify IPv4 header checksum validates to 0
	if c := ipChecksum(frame[14 : 14+20]); c != 0 {
		t.Fatalf("invalid IPv4 header checksum: got 0x%04x, want 0", c)
	}

	gotIP, gotSrcPort, gotDstPort, gotPayload, ok := parseL2UDPv4Frame(frame)
	if !ok {
		t.Fatalf("parseL2UDPv4Frame returned ok=false")
	}
	if gotIP != "192.168.124.10" || gotSrcPort != 9527 || gotDstPort != 40001 || string(gotPayload) != string(payload) {
		t.Fatalf("parsed mismatch: ip=%s sport=%d dport=%d payload=%q", gotIP, gotSrcPort, gotDstPort, gotPayload)
	}

	// Also verify 802.1Q VLAN-tagged frame parsing
	vlanFrame := make([]byte, 0, len(frame)+4)
	vlanFrame = append(vlanFrame, frame[:12]...)
	var tag [4]byte
	binary.BigEndian.PutUint16(tag[0:2], 0x8100)
	binary.BigEndian.PutUint16(tag[2:4], 100) // VLAN ID 100
	vlanFrame = append(vlanFrame, tag[:]...)
	vlanFrame = append(vlanFrame, frame[12:]...)

	vIP, vSP, vDP, vPayload, vOK := parseL2UDPv4Frame(vlanFrame)
	if !vOK || vIP != "192.168.124.10" || vSP != 9527 || vDP != 40001 || string(vPayload) != string(payload) {
		t.Fatalf("VLAN parsed mismatch: ok=%v ip=%s sp=%d dp=%d payload=%q", vOK, vIP, vSP, vDP, vPayload)
	}
}

func TestL2CrossSubnetAttribution(t *testing.T) {
	eng := NewEngine(39527, 39528, Callbacks{})
	sample := []byte(`{"cmd":"scan","id":"02:01:AF:7F:99:01","mac":"02:01:AF:7F:99:01","type":"1111","ip":"192.168.9.100","gw":"192.168.9.1","netMask":"255.255.255.0","name":"RemoteL2","autoip":"0","sn":"ls20://0201AF7F9901"}`)

	// Simulate reply arriving from a different subnet (192.168.9.100) over L2 multicast/broadcast
	eng.handleIncoming(sample, "192.168.9.100", "multicast")

	devs := eng.Devices()
	if len(devs) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devs))
	}
	if devs[0].DiscoveryMode != "l2cross" || devs[0].SubnetTag != "二层异网段" {
		t.Fatalf("expected l2cross / 二层异网段, got mode=%q tag=%q", devs[0].DiscoveryMode, devs[0].SubnetTag)
	}
}
