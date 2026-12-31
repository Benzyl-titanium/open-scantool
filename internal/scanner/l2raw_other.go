//go:build !linux

package scanner

type l2RawSocket struct{}

func startL2Raw(listenPort, mcastPort int, onPacket func(payload []byte, srcIP string)) *l2RawSocket {
	return nil
}

func (s *l2RawSocket) Close() {}

func (s *l2RawSocket) SendRawL2(selectedNICs []string, srcPort, devicePort int, payload []byte, sendBroadcast, sendMulticast bool) {
}

func checkLinuxRPFilterWarning(selectedNICs []string) string {
	return ""
}
