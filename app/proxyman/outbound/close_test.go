package outbound_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"
	_ "github.com/xtls/xray-core/main/distro/all"
)

// silentServer takes connections and packets and never answers. It counts the
// connections opened so far, those still open, and the packets.
type silentServer struct {
	port                  net.Port
	opened, open, packets atomic.Int32
}

func startSilentServer(t *testing.T) *silentServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	address := listener.Addr().(*net.TCPAddr)
	socket, err := net.ListenUDP("udp", &net.UDPAddr{IP: address.IP, Port: address.Port})
	if err != nil {
		t.Skip("the port is in use for UDP: ", err)
	}
	t.Cleanup(func() { socket.Close() })
	server := &silentServer{port: net.Port(address.Port)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server.opened.Add(1)
			server.open.Add(1)
			go func() {
				io.Copy(io.Discard, conn)
				conn.Close()
				server.open.Add(-1)
			}()
		}
	}()
	go func() {
		for {
			if _, _, err := socket.ReadFrom(make([]byte, 2048)); err != nil {
				return
			}
			server.packets.Add(1)
		}
	}()
	return server
}

// TestAClosedInstanceLeavesItsServer checks that nothing of a closed instance
// stays with the server, over the transports that share connections.
func TestAClosedInstanceLeavesItsServer(t *testing.T) {
	for name, settings := range map[string]string{
		"grpc":     `"network": "grpc", "grpcSettings": {"serviceName": "a"}, "tlsSettings": {"serverName": "localhost"}`,
		"xhttp h1": `"network": "xhttp", "xhttpSettings": {"path": "/a"}, "tlsSettings": {"serverName": "localhost", "alpn": ["http/1.1"]}`,
		"xhttp h2": `"network": "xhttp", "xhttpSettings": {"path": "/a"}, "tlsSettings": {"serverName": "localhost", "alpn": ["h2"]}`,
		"xhttp h3": `"network": "xhttp", "xhttpSettings": {"path": "/a"}, "tlsSettings": {"serverName": "localhost", "alpn": ["h3"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := startSilentServer(t)
			config, err := serial.LoadJSONConfig(strings.NewReader(fmt.Sprintf(`{"log": {"loglevel": "none"}, "outbounds": [{
				"protocol": "vless", "settings": {"address": "127.0.0.1", "port": %d, "id": "a3482e88-686a-4a58-8126-99c9df64b7bf", "encryption": "none"},
				"streamSettings": {"security": "tls", %s}}]}`, server.port, settings)))
			if err != nil {
				t.Fatal(err)
			}
			instance, err := core.New(config)
			if err != nil {
				t.Fatal(err)
			}
			if err := instance.Start(); err != nil {
				t.Fatal(err)
			}
			t.Parallel()
			for range 3 {
				conn, err := core.Dial(context.Background(), instance, net.TCPDestination(net.ParseAddress("198.51.100.1"), 443))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				conn.Write([]byte("hello"))
			}
			time.Sleep(time.Second)
			if server.opened.Load()+server.packets.Load() == 0 {
				t.Fatal("the server heard nothing")
			}

			instance.Close()
			time.Sleep(time.Second)
			if open := server.open.Load(); open != 0 {
				t.Errorf("%d of %d connections are still open", open, server.opened.Load())
			}
			opened, packets := server.opened.Load(), server.packets.Load()
			time.Sleep(4 * time.Second)
			if more := server.opened.Load() - opened; more != 0 {
				t.Errorf("opened %d more", more)
			}
			if more := server.packets.Load() - packets; more != 0 {
				t.Errorf("sent %d more packets", more)
			}
		})
	}
}
