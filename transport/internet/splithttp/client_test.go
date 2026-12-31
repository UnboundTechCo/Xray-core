package splithttp_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
	. "github.com/xtls/xray-core/transport/internet/splithttp"
	"github.com/xtls/xray-core/transport/internet/tls"
)

// TestDialEndsWithItsContext dials a server that takes connections and never
// says a word.
func TestDialEndsWithItsContext(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	port := silent.Addr().(*net.TCPAddr).Port
	silentUDP, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IP{127, 0, 0, 1}, Port: port})
	if err != nil {
		t.Skip("the port is in use for UDP: ", err)
	}
	t.Cleanup(func() { silentUDP.Close() })
	destination := net.TCPDestination(net.LocalHostIP, net.Port(port))

	for _, alpn := range []string{"http/1.1", "h2", "h3"} {
		for _, mode := range []string{"packet-up", "stream-up", "stream-one"} {
			t.Run(mode+" "+alpn, func(t *testing.T) {
				t.Parallel()
				settings := &internet.MemoryStreamConfig{
					ProtocolName:     "splithttp",
					ProtocolSettings: &Config{Path: "/", Mode: mode},
					SecurityType:     "tls",
					SecuritySettings: &tls.Config{ServerName: "localhost", NextProtocol: []string{alpn}},
				}
				ctx, end := context.WithCancel(context.Background())
				defer end()
				ended := make(chan struct{})
				go func() {
					defer close(ended)
					if conn, err := Dial(ctx, destination, settings); err == nil {
						conn.Read(make([]byte, 1))
						conn.Close()
					}
				}()
				select {
				case <-ended:
					t.Fatal("gave up before its context ended")
				case <-time.After(300 * time.Millisecond):
				}
				end()
				select {
				case <-ended:
				case <-time.After(2 * time.Second):
					t.Fatal("still waits for the server")
				}
			})
		}
	}
}

// TestAFailedDialClosesItsSocket has HTTP/3 dials give up on a server that never answers.
func TestAFailedDialClosesItsSocket(t *testing.T) {
	silent, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IP{127, 0, 0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	destination := net.TCPDestination(net.LocalHostIP, net.Port(silent.LocalAddr().(*net.UDPAddr).Port))
	dials := func() {
		for range 20 {
			ctx, end := context.WithTimeout(context.Background(), 10*time.Millisecond)
			settings := &internet.MemoryStreamConfig{
				ProtocolName:     "splithttp",
				ProtocolSettings: &Config{Path: "/"},
				SecurityType:     "tls",
				SecuritySettings: &tls.Config{ServerName: "localhost", NextProtocol: []string{"h3"}},
			}
			if conn, err := Dial(ctx, destination, settings); err == nil {
				conn.Close()
			}
			internet.CloseTransport(settings)
			end()
		}
	}
	dials()
	time.Sleep(time.Second)
	before := runtime.NumGoroutine()
	dials()
	for range 100 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("%d goroutines more after 20 failed dials", runtime.NumGoroutine()-before)
}
