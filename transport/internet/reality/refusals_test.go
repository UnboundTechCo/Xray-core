package reality

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/retry"
)

func useShortRefusals(t *testing.T, on bool) {
	SetShortRefusals(on)
	t.Cleanup(func() { SetShortRefusals(false) })
}

func serverAt(address string) net.Destination {
	host, port, _ := net.SplitHostPort(address)
	number, _ := net.PortFromString(port)
	return net.TCPDestination(net.ParseAddress(host), number)
}

func TestAServerIsVisitedOnceInAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useShortRefusals(t, true)
		one, other := serverAt("192.0.2.1:443"), serverAt("192.0.2.2:443")
		visits := func(server net.Destination, want bool) {
			t.Helper()
			if visit, short := refusals.refused(server); visit != want || !short {
				t.Errorf("visit %v, short %v, want %v, true", visit, short, want)
			}
		}
		visits(one, true)
		visits(one, false)
		visits(other, true)
		time.Sleep(visitInterval - time.Second)
		refusals.accepted(one)
		visits(one, false)
		time.Sleep(time.Second)
		visits(one, true)
		visits(one, false)
		ForgetRefusals()
		visits(one, true)
	})
}

func TestTriesOfARefusingServer(t *testing.T) {
	useShortRefusals(t, true)
	server, other := serverAt("192.0.2.1:443"), serverAt("192.0.2.2:443")
	failed := errors.New("refused")
	// tries has a connection to server refused until it gives up, or
	// accepted at its try number accepted.
	tries := func(server net.Destination, accepted int) (n int) {
		err := Retry(server, retry.Timed(5, 0)).On(func() error {
			if n++; n == accepted {
				refusals.accepted(server)
				return nil
			}
			refusals.refused(server)
			return failed
		})
		if (err == nil) != (n == accepted) {
			t.Errorf("got %v after %d tries", err, n)
		}
		return n
	}
	for _, step := range []struct {
		name           string
		server         net.Destination
		accepted, want int
	}{
		{"1 to 5", server, 0, 5},
		{"6 to 10", server, 0, 5},
		{"11 to 15", server, 0, 5},
		{"16 to 18, and one accepted", server, 4, 4},
		{"1 to 5 again", server, 0, 5},
		{"6 to 10 again", server, 0, 5},
		{"11 to 15 again", server, 0, 5},
		{"another server", other, 0, 5},
		{"16 to 20", server, 0, 5},
		{"21", server, 0, 1},
		{"22", server, 0, 1},
		{"still five for the other", other, 0, 5},
		{"accepted", server, 1, 1},
		{"five again", server, 0, 5},
	} {
		if got := tries(step.server, step.accepted); got != step.want {
			t.Errorf("%s: %d tries, want %d", step.name, got, step.want)
		}
	}
	t.Run("a connection under way stops too", func(t *testing.T) {
		ForgetRefusals()
		for range refusalsInRow - 2 {
			refusals.refused(server)
		}
		if got := tries(server, 0); got != 2 {
			t.Errorf("%d tries, want 2", got)
		}
	})
	t.Run("off", func(t *testing.T) {
		SetShortRefusals(false)
		for range 6 {
			if got := tries(server, 0); got != 5 {
				t.Errorf("%d tries, want 5", got)
			}
		}
	})
}

func TestRefusingServersAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useShortRefusals(t, true)
		server := func(i int) net.Destination { return serverAt(fmt.Sprintf("192.0.2.1:%d", 1000+i)) }
		refuse := func(i int) (visit bool) {
			time.Sleep(time.Millisecond)
			visit, _ = refusals.refused(server(i))
			return visit
		}
		for i := range maxRefusingServers {
			refuse(i)
		}
		refuse(0) // so 1 is the one that refused longest ago
		refuse(maxRefusingServers)
		if kept := len(refusals.servers); kept != maxRefusingServers {
			t.Errorf("%d servers kept, want %d", kept, maxRefusingServers)
		}
		if refuse(0) {
			t.Error("a server that refused lately was forgotten")
		}
		if !refuse(1) {
			t.Error("the server that refused longest ago was kept")
		}
	})
}
