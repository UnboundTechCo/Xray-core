package reality

import (
	"io"
	"sync"
	"time"

	"github.com/xtls/xray-core/common/crypto"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/retry"
)

// A server that takes the client for a stranger hands it to the site it poses
// as, and the client visits that site: each refused connection loads a page
// and stays open, and the outbounds dial four more times. With short refusals
// on, most of them end after the handshake.
const (
	// visitInterval is how long a server isn't visited again.
	visitInterval = 10 * time.Minute
	// visitTimeout ends a visit whose page takes too long.
	visitTimeout = 15 * time.Second
	// refusalsInRow is after how many of them a server is dialed only once
	// for a connection. A server that accepts some keeps its five tries.
	refusalsInRow = 20
	// maxRefusingServers bounds what is remembered: the server that refused
	// longest ago is forgotten first.
	maxRefusingServers = 256
)

var refusals refusingServers

// SetShortRefusals sets whether a refused connection is short. Then a server
// that refuses is visited once every visitInterval, all its refused
// connections are closed after a few seconds, and Retry gives up sooner. It is
// off by default.
func SetShortRefusals(on bool) { refusals.setShort(on) }

// ForgetRefusals forgets which servers refused. On another network they may
// not.
func ForgetRefusals() { refusals.forget() }

// Retry is strategy for a connection to server, but tries it only once while
// server refuses every connection.
func Retry(server net.Destination, strategy retry.Strategy) retry.Strategy {
	return untilRefused{strategy, server}
}

type untilRefused struct {
	retry.Strategy
	server net.Destination
}

// On implements retry.Strategy.On.
func (u untilRefused) On(method func() error) error {
	var last error
	err := u.Strategy.On(func() error {
		last = method()
		if last != nil && refusals.refuses(u.server) {
			return nil // ends the strategy
		}
		return last
	})
	if err == nil {
		return last
	}
	return err
}

// closeSoon closes a refused connection after 2 to 5 seconds, or once the
// site does. At once would stand out, and so would the reset that closing
// sends when something the site sent wasn't read.
func closeSoon(conn net.Conn) {
	end := time.AfterFunc(time.Duration(crypto.RandBetween(2000, 5000))*time.Millisecond, func() { conn.Close() })
	defer end.Stop()
	io.Copy(io.Discard, conn)
	conn.Close()
}

// refusingServers remembers the servers that refused, by address and port.
type refusingServers struct {
	access  sync.Mutex
	short   bool
	servers map[string]*refusingServer
}

type refusingServer struct {
	inRow         int
	last, visited time.Time
}

func (r *refusingServers) setShort(on bool) {
	r.access.Lock()
	defer r.access.Unlock()
	if r.short = on; !on {
		r.servers = nil
	}
}

func (r *refusingServers) forget() {
	r.access.Lock()
	defer r.access.Unlock()
	r.servers = nil
}

// refused notes that server refused a connection, and reports whether to
// visit the site with it, and whether to keep it short.
func (r *refusingServers) refused(server net.Destination) (visit, short bool) {
	r.access.Lock()
	defer r.access.Unlock()
	if !r.short {
		return true, false
	}
	now, address := time.Now(), server.NetAddr()
	s := r.servers[address]
	if s == nil {
		s = r.addLocked(address)
	}
	s.inRow++
	s.last = now
	if visit = s.visited.IsZero() || now.Sub(s.visited) >= visitInterval; visit {
		s.visited = now
	}
	return visit, true
}

func (r *refusingServers) addLocked(address string) *refusingServer {
	if r.servers == nil {
		r.servers = make(map[string]*refusingServer)
	}
	if len(r.servers) >= maxRefusingServers {
		var oldest string
		for other, s := range r.servers {
			if oldest == "" || s.last.Before(r.servers[oldest].last) {
				oldest = other
			}
		}
		delete(r.servers, oldest)
	}
	s := new(refusingServer)
	r.servers[address] = s
	return s
}

// accepted notes that server accepted a connection.
func (r *refusingServers) accepted(server net.Destination) {
	r.access.Lock()
	defer r.access.Unlock()
	if s := r.servers[server.NetAddr()]; s != nil {
		s.inRow = 0
	}
}

// refuses reports whether server refused the last refusalsInRow connections.
func (r *refusingServers) refuses(server net.Destination) bool {
	r.access.Lock()
	defer r.access.Unlock()
	s := r.servers[server.NetAddr()]
	return s != nil && s.inRow >= refusalsInRow
}
