package protocol

import (
	"encoding/json"
	"testing"
)

func TestEncodeModifyOmitsNilFields(t *testing.T) {
	ip := "10.0.1.50"
	name := "Zone-A"
	raw, err := EncodeModify(ModifyConfig{
		ID:   "02:01:AF:7F:C8:31",
		IP:   &ip,
		Name: &name,
	})
	if err != nil {
		t.Fatalf("EncodeModify: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["cmd"] != "modify" || m["source"] != "Z" || m["ip"] != ip || m["name"] != name {
		t.Fatalf("unexpected payload: %v", m)
	}
	if _, exists := m["secret"]; exists {
		t.Fatalf("nil secret field should not be serialized")
	}
	if _, exists := m["sip_account"]; exists {
		t.Fatalf("nil sip_account field should not be serialized")
	}
}

func TestEncodeUpgradeSourceSelection(t *testing.T) {
	bUnicast, err := EncodeUpgrade("02:01:AF:7F:C8:31", "10.0.0.1", 6900, "comUpgrade", "bfzd.20240419145152.tar.bz2", false)
	if err != nil {
		t.Fatalf("EncodeUpgrade unicast: %v", err)
	}
	var req UpgradeRequest
	if err := json.Unmarshal(bUnicast, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Source != SourceUnicast || req.Port != "6900" || req.FileAlias != "comUpgrade" {
		t.Fatalf("unexpected unicast upgrade req: %+v", req)
	}

	bBcast, err := EncodeUpgrade("02:01:AF:7F:C8:31", "10.0.0.1", 6900, "comUpgrade", "bfzd.20240419145152.tar.bz2", true)
	if err != nil {
		t.Fatalf("EncodeUpgrade bcast: %v", err)
	}
	if err := json.Unmarshal(bBcast, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Source != SourceLocalBroadcast {
		t.Fatalf("expected source Z, got %q", req.Source)
	}
}

func TestDecodeScanFlexSizeAnd4G(t *testing.T) {
	sample := []byte(`{"cmd":"scan","id":"02:01:AF:7F:C8:31","type":"1111","version":"20240419145152","ip":"192.168.0.252","size":28672,"4g_module_info":"+usb0_if:192.168.43.100\n+4g_network:OK\n+4g_pb3:YES\n+ttyUSB1"}`)
	dev, ack, err := DecodePacket(sample, "10.10.0.55")
	if err != nil || ack != nil || dev == nil {
		t.Fatalf("DecodePacket failed: dev=%v ack=%v err=%v", dev, ack, err)
	}
	if dev.SourceIP != "10.10.0.55" || dev.EffectiveIP() != "10.10.0.55" {
		t.Fatalf("expected EffectiveIP 10.10.0.55, got %s", dev.EffectiveIP())
	}
	if dev.FreeSpaceKB.String() != "28672" {
		t.Fatalf("expected FlexString size 28672, got %q", dev.FreeSpaceKB)
	}
	info4g := Parse4GInfo(dev.ModuleInfo4G)
	if info4g.USBIfIP != "192.168.43.100" || info4g.NetworkOK != "OK" || info4g.PB3Present != "YES" || !info4g.TTYUSBFound {
		t.Fatalf("unexpected 4G info: %+v", info4g)
	}
}
