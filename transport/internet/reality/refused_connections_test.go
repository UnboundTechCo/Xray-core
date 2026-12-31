//go:debug x509usefallbackroots=1

package reality_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/transport/internet/reality"
)

func useShortRefusals(t *testing.T, on bool) {
	reality.SetShortRefusals(on)
	t.Cleanup(func() { reality.SetShortRefusals(false) })
}

func strangerKey(t *testing.T) []byte {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key.PublicKey().Bytes()
}

// closedConn is a connection that looks, when it is closed, whether something
// that came in wasn't read.
type closedConn struct {
	net.Conn
	unread *atomic.Int64
	once   sync.Once
}

func (c *closedConn) Close() error {
	c.once.Do(func() {
		c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		if n, _ := c.Read(make([]byte, 1)); n > 0 {
			c.unread.Add(1)
		}
	})
	return c.Conn.Close()
}

// TestRefusedConnections has a site answer five connections, with short
// refusals off and then on.
func TestRefusedConnections(t *testing.T) {
	useShortRefusals(t, false)
	var unread atomic.Int64
	refuseFive := func(site *posedSite) {
		destination, err := net.ParseDestination("tcp:" + site.address)
		if err != nil {
			t.Fatal(err)
		}
		for range 5 {
			conn, err := net.Dial("tcp", site.address)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := reality.UClient(&closedConn{Conn: conn, unread: &unread}, &reality.Config{
				Fingerprint: "chrome", ServerName: siteName, PublicKey: strangerKey(t),
				ShortId: make([]byte, 8), SpiderX: "/", SpiderY: make([]int64, 10),
			}, context.Background(), destination); err == nil || !strings.Contains(err.Error(), "processed invalid connection") {
				t.Fatalf("got %v", err)
			}
		}
	}
	long, short := startSite(t), startSite(t)
	refuseFive(long)
	reality.SetShortRefusals(true)
	refuseFive(short)
	refused := time.Now()

	waitFor(t, "five pages of the one", func() bool { return long.pages.Load() == 5 })
	waitFor(t, "a page of the other", func() bool { return short.pages.Load() == 1 })
	time.Sleep(time.Until(refused.Add(1500 * time.Millisecond)))
	if closed := short.closed.Load(); closed != 0 {
		t.Errorf("%d connections closed at once", closed)
	}
	waitFor(t, "all five closed", func() bool { return short.closed.Load() == 5 })
	if unread := unread.Load(); unread != 0 {
		t.Errorf("%d connections closed with something unread, which resets them", unread)
	}
	if pages := short.pages.Load(); pages != 1 {
		t.Errorf("%d pages loaded, want 1", pages)
	}
	if closed := long.closed.Load(); closed != 0 {
		t.Errorf("%d connections closed while off", closed)
	}
}

// TestOutboundsAndARefusingServer has each outbound that REALITY is used with
// dial a server that refuses every connection.
func TestOutboundsAndARefusingServer(t *testing.T) {
	useShortRefusals(t, true)
	t.Run("outbounds", func(t *testing.T) {
		const id = "a3482e88-686a-4a58-8126-99c9df64b7bf"
		for protocol, settings := range map[string]string{
			"vless":  `{"vnext": [{"address": "127.0.0.1", "port": %s, "users": [{"id": "` + id + `", "encryption": "none"}]}]}`,
			"vmess":  `{"vnext": [{"address": "127.0.0.1", "port": %s, "users": [{"id": "` + id + `"}]}]}`,
			"trojan": `{"servers": [{"address": "127.0.0.1", "port": %s, "password": "password"}]}`,
		} {
			t.Run(protocol, func(t *testing.T) {
				site := startSite(t)
				instance := startOutbound(t, protocol, settings, site)
				t.Parallel()
				ended := make(chan struct{})
				for range 4 {
					go func() { useOnce(t, instance); ended <- struct{}{} }()
				}
				for range 4 {
					<-ended
				}
				if opened := site.opened.Load(); opened != 20 {
					t.Fatalf("%d connections to the server for 4, want 20", opened)
				}
				useOnce(t, instance)
				if opened := site.opened.Load() - 20; opened != 1 {
					t.Errorf("%d connections to the server for the fifth, want 1", opened)
				}
			})
		}
	})
}

func startOutbound(t *testing.T, protocol, settings string, site *posedSite) *core.Instance {
	t.Helper()
	_, port, _ := net.SplitHostPort(site.address)
	config, err := serial.LoadJSONConfig(strings.NewReader(fmt.Sprintf(`{"log": {"loglevel": "none"}, "outbounds": [{
		"protocol": %q, "settings": %s, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings":
			{"serverName": %q, "fingerprint": "chrome", "publicKey": %q, "shortId": "ab"}}}]}`,
		protocol, fmt.Sprintf(settings, port), siteName, base64.RawURLEncoding.EncodeToString(strangerKey(t)))))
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
	t.Cleanup(func() { instance.Close() })
	return instance
}

// useOnce has instance carry a connection, and returns once it has ended.
func useOnce(t *testing.T, instance *core.Instance) {
	conn, err := core.Dial(context.Background(), instance, net.TCPDestination(net.ParseAddress("198.51.100.1"), 443))
	if err != nil {
		t.Error(err)
		return
	}
	defer conn.Close()
	conn.Write([]byte("hello"))
	if got, _ := io.ReadAll(conn); len(got) != 0 {
		t.Errorf("a refused connection answered %q", got)
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for began := time.Now(); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Since(began) > 8*time.Second {
			t.Fatalf("no sign of %s", what)
		}
	}
}
