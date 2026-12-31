package outbound

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/stat"
)

// unreachable is a dialer that never reaches the server and counts the tries.
type unreachable struct {
	internet.Dialer
	dials int
}

func (d *unreachable) Dial(context.Context, net.Destination) (stat.Connection, error) {
	d.dials++
	return nil, errors.New("unreachable")
}

func TestRejectedUDP443DialsNoServer(t *testing.T) {
	site := net.ParseAddress("192.0.2.1")
	for _, test := range []struct {
		name   string
		flow   string
		target net.Destination
		dials  bool
	}{
		{"Vision rejects UDP/443", vless.XRV, net.UDPDestination(site, 443), false},
		{"Vision takes other UDP", vless.XRV, net.UDPDestination(site, 3478), true},
		{"Vision takes TCP/443", vless.XRV, net.TCPDestination(site, 443), true},
		{"Vision with -udp443 takes UDP/443", vless.XRV + "-udp443", net.UDPDestination(site, 443), true},
		{"no flow takes UDP/443", "", net.UDPDestination(site, 443), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { // the waits between the tries take no time
				handler := &Handler{server: &protocol.ServerSpec{
					Destination: net.TCPDestination(net.LocalHostIP, 443),
					User:        &protocol.MemoryUser{Account: &vless.MemoryAccount{Flow: test.flow}},
				}}
				ctx := session.ContextWithOutbounds(context.Background(), []*session.Outbound{{Target: test.target}})
				dialer := &unreachable{}
				if err := handler.Process(ctx, nil, dialer); err == nil {
					t.Error("no error, although the server can't be reached")
				}
				if dialed := dialer.dials > 0; dialed != test.dials {
					t.Errorf("dialed the server %d times", dialer.dials)
				}
			})
		})
	}
}
