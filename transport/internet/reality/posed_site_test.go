package reality_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const siteName = "site.example"

// posedSite is a site a server poses as. Without that server before it, it
// answers as if the server took every client for a stranger.
type posedSite struct {
	address               string
	opened, closed, pages atomic.Int64
}

func (s *posedSite) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.pages.Add(1)
	io.WriteString(w, `<a href="/next">next</a>`)
}

// startSite starts a site whose certificate this process trusts.
func startSite(t *testing.T) *posedSite {
	t.Helper()
	certificate, err := siteCertificate()
	if err != nil {
		t.Fatal(err)
	}
	site := new(posedSite)
	server := httptest.NewUnstartedServer(site)
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			site.opened.Add(1)
		case http.StateClosed:
			site.closed.Add(1)
		}
	}
	server.StartTLS()
	t.Cleanup(func() { server.CloseClientConnections(); server.Listener.Close() })
	site.address = server.Listener.Addr().String()
	return site
}

// siteCertificate is made once, as a process sets its fallback roots once.
var siteCertificate = sync.OnceValues(func() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{siteName}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	trusted, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(trusted)
	x509.SetFallbackRoots(roots)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
})
