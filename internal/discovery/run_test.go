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
	for _, scenario := range []string{"interrupt", "partial", "changed", "watchdog", "cancel-error"} {
		t.Run(scenario, func(t *testing.T) {
			listener, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			fail := errors.New("test failure")
			var registered, removed int
			ready := false
			register := func(req context.Context, _ Adapter, _ Service) (func() error, error) {
				if _, ok := req.Deadline(); !ok {
					t.Error("unbounded registration")
				}
				if scenario == "cancel-error" {
					cancel()
					return nil, errors.Join(context.Canceled, fail)
				}
				if scenario == "partial" && registered == 1 {
					return nil, fail
				}
				registered++
				return func() error { removed++; return nil }, nil
			}
			start := time.Now()
			check := func() error {
				if scenario == "changed" || (scenario == "watchdog" && time.Since(start) > 500*time.Millisecond) {
					return fail
				}
				return nil
			}
			e = serve(ctx, listener, Adapter{}, []Service{{}, {}}, check, register, func() {
				ready = true
				if registered != 2 {
					t.Error("early readiness")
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
			if registered != removed || ready != (scenario == "interrupt" || scenario == "watchdog") {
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
		err := Run(t.Context(), a, []Service{{Port: 7000}, {Port: 7000}}, func() ([]Adapter, error) { return []Adapter{changed}, nil }, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "selected network changed") {
			t.Errorf("change from %s: %v", from, err)
		}
	}
}
