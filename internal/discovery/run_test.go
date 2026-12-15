package discovery

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestSelect(t *testing.T) {
	a := Adapter{Profile: Private, Index: 5, IP: netip.MustParseAddr("192.168.1.2")}
	b := Adapter{Profile: Private, Index: 6, IP: netip.MustParseAddr("10.0.0.2")}
	blocked := Adapter{Index: 7, IP: a.IP, Excluded: "Public"}
	for _, tc := range []struct {
		all         []Adapter
		index, want int
	}{
		{nil, 0, 0}, {[]Adapter{a, b}, 0, 0}, {[]Adapter{a, b}, 6, 6}, {[]Adapter{blocked, a}, 0, 5}, {[]Adapter{blocked}, 7, 0}, {[]Adapter{a}, 6, 0},
	} {
		got, e := Select(tc.all, tc.index, false)
		if got.Index != tc.want || (e != nil) != (tc.want == 0) {
			t.Error(tc, got, e)
		}
	}
}
func TestLifecycle(t *testing.T) {
	for _, scenario := range []string{"interrupt", "registration-error", "withdraw-error", "changed", "watchdog", "cancel-error"} {
		t.Run(scenario, func(t *testing.T) {
			listener, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			fail := errors.New("test failure")
			var attempts, registered, removed int
			ready := false
			register := func(req context.Context, _ Adapter, s Service) (func() error, error) {
				attempts++
				if s.Type != airPlayType {
					t.Errorf("unexpected registration %q", s.Type)
				}
				if _, ok := req.Deadline(); !ok {
					t.Error("unbounded registration")
				}
				if scenario == "cancel-error" {
					cancel()
					return nil, errors.Join(context.Canceled, fail)
				}
				if scenario == "registration-error" {
					return nil, fail
				}
				registered++
				return func() error {
					removed++
					if scenario == "withdraw-error" {
						return fail
					}
					return nil
				}, nil
			}
			start := time.Now()
			check := func() error {
				if scenario == "changed" || (scenario == "watchdog" && time.Since(start) > 500*time.Millisecond) {
					return fail
				}
				return nil
			}
			e = serve(ctx, listener, Adapter{}, Service{Type: airPlayType}, check, register, nil, func() {
				ready = true
				if registered != 1 {
					t.Error("early readiness")
				}
				if scenario == "withdraw-error" {
					cancel()
					return
				}
				if scenario != "interrupt" {
					return
				}
				defer cancel()
				for range 3 {
					c, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
					if err != nil {
						t.Error(err)
						return
					}
					c.SetReadDeadline(time.Now().Add(time.Second))
					_, err = c.Read(make([]byte, 1))
					c.Close()
					if !errors.Is(err, io.EOF) {
						t.Error(err)
					}
				}
			})
			if attempts != 1 || registered != removed || ready != (scenario == "interrupt" || scenario == "watchdog" || scenario == "withdraw-error") {
				t.Error(registered, removed, ready)
			}
			if scenario == "interrupt" && e != nil || scenario != "interrupt" && !errors.Is(e, fail) {
				t.Error(e)
			}
			if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
				t.Error("listener left open")
			}
		})
	}
}

func TestPublicSelection(t *testing.T) {
	public := Adapter{Index: 5, Profile: Public, IP: netip.MustParseAddr("192.168.0.6")}
	for _, tc := range []struct {
		profile, excluded string
		index             int
		allow, want       bool
	}{
		{Public, "", 0, false, false}, {Public, "", 0, true, false}, {Public, "", 5, false, false},
		{Public, "", 5, true, true}, {Public, "", 6, true, false}, {Public, "virtual", 5, true, false},
		{"", "", 5, true, false}, {"Domain", "", 5, true, false}, {Private, "", 5, true, true},
	} {
		a := public
		a.Profile, a.Excluded = tc.profile, tc.excluded
		got, err := Select([]Adapter{a}, tc.index, tc.allow)
		if (err == nil) != tc.want || tc.want && got != a {
			t.Errorf("%+v: got %+v, %v", tc, got, err)
		}
	}
	for _, from := range []string{Private, Public} {
		a := public
		a.Profile = from
		changed := a
		if from == Public {
			changed.Profile = Private
		} else {
			changed.Profile = Public
		}
		records, err := Records("Receiver", testIdentity(), 7000)
		if err != nil {
			t.Fatal(err)
		}
		err = Run(t.Context(), a, records, func() ([]Adapter, error) { return []Adapter{changed}, nil }, nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "selected network changed") {
			t.Errorf("change from %s: %v", from, err)
		}
	}
}

func TestInvalidAdvertisementsFailBeforeNetworkAccess(t *testing.T) {
	good := Service{Type: airPlayType, Instance: "Receiver", Port: 7000, TXT: map[string]string{"model": "FreeAir1,1"}}
	for _, records := range [][]Service{nil, {good, good}, {{Type: "_other._tcp", Instance: good.Instance, Port: good.Port, TXT: good.TXT}}, {{Type: airPlayType, Instance: good.Instance, TXT: good.TXT}}, {{Type: airPlayType, Port: good.Port, TXT: good.TXT}}, {{Type: airPlayType, Port: good.Port, Instance: good.Instance}}} {
		err := Run(t.Context(), Adapter{}, records, func() ([]Adapter, error) { t.Fatal("unexpected adapter lookup"); return nil, nil }, nil, nil, nil)
		if err == nil {
			t.Fatalf("accepted invalid records: %v", records)
		}
	}
}

func TestHandlerLimitAndShutdown(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	started := make(chan struct{}, maxConnections+1)
	returned := make(chan struct{}, maxConnections+1)
	handle := func(c net.Conn) {
		defer func() { c.Close(); returned <- struct{}{} }()
		started <- struct{}{}
		c.Read(make([]byte, 1)) // blocks until shutdown closes the connection
	}
	register := func(context.Context, Adapter, Service) (func() error, error) { return func() error { return nil }, nil }
	err = serve(ctx, listener, Adapter{}, Service{Type: airPlayType}, func() error { return nil }, register, handle, func() {
		defer cancel()
		var held []net.Conn
		for range maxConnections {
			c, err := net.Dial("tcp4", listener.Addr().String())
			if err != nil {
				t.Error(err)
				return
			}
			held = append(held, c)
			<-started
		}
		extra, err := net.Dial("tcp4", listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		extra.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := extra.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Error("connection over the limit was not closed:", err)
		}
		extra.Close()
		for _, c := range held {
			defer c.Close()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(returned) != maxConnections {
		t.Errorf("%d handlers returned before serve, want %d", len(returned), maxConnections)
	}
}
