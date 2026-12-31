package shadowsocks_test

import (
	"strings"
	"testing"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	. "github.com/xtls/xray-core/proxy/shadowsocks"
)

// packets keeps what is written to it.
type packets [][]byte

func (p *packets) Write(b []byte) (int, error) {
	*p = append(*p, append([]byte(nil), b...))
	return len(b), nil
}

func TestTooLargeUDPPacketIsDropped(t *testing.T) {
	for cipher, added := range map[CipherType]int{
		CipherType_AES_128_GCM:        16 + 16,
		CipherType_AES_256_GCM:        32 + 16,
		CipherType_CHACHA20_POLY1305:  32 + 16,
		CipherType_XCHACHA20_POLY1305: 32 + 16,
	} {
		for _, address := range []net.Address{
			net.LocalHostIP, net.LocalHostIPv6, net.DomainAddress(strings.Repeat("a", 255)),
		} {
			header := 1 + 2 // type and port
			if address.Family().IsDomain() {
				header += 1 + 255
			} else {
				header += len(address.IP())
			}
			largest := buf.Size - added - header

			var sent packets
			writer := &UDPWriter{Writer: &sent, Request: &protocol.RequestHeader{
				Version: Version, Command: protocol.RequestCommandUDP, Address: address, Port: 53,
				User: &protocol.MemoryUser{Account: toAccount(&Account{Password: "password", CipherType: cipher})},
			}}
			var mb buf.MultiBuffer
			for _, size := range []int{100, largest + 1, largest, buf.Size, 200} {
				b := buf.New()
				common.Must2(b.Write(make([]byte, size)))
				mb = append(mb, b)
			}
			common.Must(writer.WriteMultiBuffer(mb))

			if len(sent) != 3 {
				t.Fatalf("%v, %v: %d packets sent, want 3", cipher, address.Family(), len(sent))
			}
			for i, size := range []int{100, largest, 200} {
				if want := size + added + header; len(sent[i]) != want {
					t.Errorf("%v, %v: packet %d has %d bytes, want %d", cipher, address.Family(), i, len(sent[i]), want)
				}
			}
		}
	}
}
