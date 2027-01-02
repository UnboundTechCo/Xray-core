package outbound

import (
	"context"
	gonet "net"
	"testing"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/transport"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/stat"
	"github.com/xtls/xray-core/transport/pipe"
)

// reachable is a dialer that reaches the server, whose end of the connection is server.
type reachable struct {
	internet.Dialer
	server chan gonet.Conn
}

func (d *reachable) Dial(context.Context, net.Destination) (stat.Connection, error) {
	client, server := gonet.Pipe()
	d.server <- server
	return client, nil
}

// UDP with Vision used to panic once the server was reached, which ended the whole program.
func TestVisionSendsUDP(t *testing.T) {
	site := net.ParseAddress("192.0.2.1")
	for _, test := range []struct {
		name string
		flow string
		port net.Port
	}{
		{"DNS", vless.XRV, 53},
		{"a call", vless.XRV, 3478},
		{"QUIC with -udp443", vless.XRV + "-udp443", 443},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := &Handler{
				server: &protocol.ServerSpec{
					Destination: net.TCPDestination(net.LocalHostIP, 443),
					User:        &protocol.MemoryUser{Account: &vless.MemoryAccount{ID: protocol.NewID([16]byte{1}), Flow: test.flow}},
				},
				policyManager: policy.DefaultManager{},
				cone:          true,
			}
			target := net.UDPDestination(site, test.port)
			ctx := session.ContextWithOutbounds(context.Background(), []*session.Outbound{{Target: target}})

			upReader, upWriter := pipe.New(pipe.WithoutSizeLimit())
			_, downWriter := pipe.New(pipe.WithoutSizeLimit())
			packet := buf.FromBytes([]byte("packet"))
			packet.UDP = &target
			if err := upWriter.WriteMultiBuffer(buf.MultiBuffer{packet}); err != nil {
				t.Fatal(err)
			}

			dialer := &reachable{server: make(chan gonet.Conn, 1)}
			done := make(chan error, 1)
			go func() { done <- handler.Process(ctx, &transport.Link{Reader: upReader, Writer: downWriter}, dialer) }()

			server := <-dialer.server
			if n, err := server.Read(make([]byte, 2048)); err != nil || n == 0 {
				t.Errorf("the server got %d bytes: %v", n, err)
			}
			server.Close()
			<-done // ends with an error, as the server hung up
		})
	}
}
