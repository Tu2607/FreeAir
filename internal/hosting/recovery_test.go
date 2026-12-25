package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"freeair/internal/capture"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

// mac is a Mac whose displays change. The first session starts on display 2,
// with three pictures ready.
type mac struct {
	*source
	t      *testing.T
	log    bytes.Buffer
	first  *fakeCapture
	opens  []opening // results of later starts; the last one repeats
	starts []capture.Options
	lists  int
	sent   []sent
}

type opening func(context.Context) (capturer, error)

// sent is a picture that the sender accepted.
type sent struct {
	id, pts uint64
	config  proto.SessionConfig
	picture byte
}

func onDisplay(t *testing.T, id uint32, width, height int, kinds string) *fakeCapture {
	c := newFakeCapture(t)
	c.display = capture.Display{ID: id, Width: width, Height: height, Main: true}
	c.queue(kinds)
	return c
}

func opens(c *fakeCapture, after time.Duration) opening {
	return func(context.Context) (capturer, error) {
		time.Sleep(after) // like a native call, whatever happens to the context
		return c, nil
	}
}

func fails(err error) opening {
	return func(context.Context) (capturer, error) { return nil, err }
}

func newMac(t *testing.T, later ...opening) *mac {
	m := &mac{t: t, first: onDisplay(t, 2, 2560, 1440, "IPP"), opens: later}
	m.source = newSource(m.first, &m.log)
	m.start = func(ctx context.Context, o capture.Options) (capturer, error) {
		m.starts = append(m.starts, o)
		n := len(m.starts) - 1
		if n == 0 {
			return m.first, nil
		}
		return m.opens[min(n, len(m.opens))-1](ctx)
	}
	m.displays = func() ([]capture.Display, error) {
		m.lists++
		return []capture.Display{{ID: 50, Main: true}, {ID: 51}}, nil
	}
	return m
}

// send holds the source to the rules that transport.Sender enforces.
func (m *mac) send(_ context.Context, cfg proto.SessionConfig, f proto.Frame, release func()) error {
	last := sent{config: proto.SessionConfig{ConfigID: 1}}
	if len(m.sent) > 0 {
		last = m.sent[len(m.sent)-1]
	}
	if f.FrameID != last.id+1 {
		m.t.Errorf("frame %d follows frame %d", f.FrameID, last.id)
	}
	// Every fake capture starts with its only IDR, picture 0.
	if len(m.sent) > 0 && cfg != last.config && (cfg.ConfigID != last.config.ConfigID+1 || f.Payload[0] != 0) {
		m.t.Errorf("picture %d changes configuration %+v to %+v", f.Payload[0], last.config, cfg)
	}
	m.sent = append(m.sent, sent{f.FrameID, f.PTSMicros, cfg, f.Payload[0]})
	release()
	return nil
}

// stopped is what macOS reports when a display is disconnected.
var stopped = errors.Join(capture.ErrDisplayLost, errors.New("capture stopped"))

// ended waits for run and checks how long that took.
func (m *mac) ended(r *session, after time.Duration) error {
	m.t.Helper()
	began := time.Now()
	err := r.wait(m.t)
	if took := time.Since(began); took != after {
		m.t.Errorf("run ended after %v, want %v", took, after)
	}
	return err
}

// servesAgain checks that the source is ready for the next viewer.
func (m *mac) servesAgain() {
	m.t.Helper()
	next := onDisplay(m.t, 9, 1920, 1080, "I")
	m.start = func(context.Context, capture.Options) (capturer, error) { return next, nil }
	cfg, err := m.Configure(m.t.Context(), hello)
	m.Close()
	if err != nil || cfg.ConfigID != 1 || cfg.Width != 1920 || next.closes != 1 {
		m.t.Errorf("next session: %+v, %v, closed %d times", cfg, err, next.closes)
	}
}

func TestRecoveryContinuity(t *testing.T) {
	for name, size := range map[string][2]int{"same size": {2560, 1440}, "different size": {1920, 1080}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				second, third := onDisplay(t, 8, size[0], size[1], "IP"), onDisplay(t, 2, 2560, 1440, "I")
				m := newMac(t, opens(second, 150*time.Millisecond), opens(third, 200*time.Millisecond))
				m.options.BitrateMbps = 40
				r := startSession(t, m.source, m.send)
				time.Sleep(2500 * time.Millisecond)
				m.first.lost <- stopped
				time.Sleep(2500 * time.Millisecond)
				second.lost <- stopped
				time.Sleep(time.Second)
				r.cancel()
				if err := r.wait(t); !errors.Is(err, context.Canceled) {
					t.Errorf("run: %v", err)
				}
				m.Close()

				config := func(id uint32, w, h int) proto.SessionConfig {
					return proto.SessionConfig{ConfigID: id, Width: uint32(w), Height: uint32(h), FPS: 60,
						Codec: "hevc", Chroma: "420-10bit", BitDepth: 10, ColorSpace: "bt709"}
				}
				one, two, three := config(1, 2560, 1440), config(2, size[0], size[1]), config(3, 2560, 1440)
				want := []sent{
					{1, 0, one, 0}, {2, 1000, one, 1}, {3, 2000, one, 2},
					{4, 2_650_000, two, 0}, {5, 2_651_000, two, 1},
					{6, 5_200_000, three, 0},
				}
				if !slices.Equal(m.sent, want) {
					t.Errorf("sent\n%+v\nwant\n%+v", m.sent, want)
				}
				o := capture.Options{FPS: 60, BitrateMbps: 40}
				if !slices.Equal(m.starts, []capture.Options{o, o, o}) {
					t.Errorf("capture options %+v", m.starts)
				}
				for _, c := range []*fakeCapture{m.first, second, third} {
					c.releasedOnce(c.made)
					if c.closes != 1 {
						t.Errorf("display %d closed %d times", c.display.ID, c.closes)
					}
				}
				for _, line := range []string{
					"display lost: main display (ID 2), 2560x1440; looking for the new main display\n",
					fmt.Sprintf("stream resumed after 150 ms: main display (ID 8), %dx%d\n", size[0], size[1]),
					"stream resumed after 200 ms: main display (ID 2), 2560x1440\n",
				} {
					if !strings.Contains(m.log.String(), line) {
						t.Errorf("log lacks %q:\n%s", line, m.log.String())
					}
				}
			})
		})
	}
}

func TestRecoveryTimestampsIncrease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMac(t, opens(onDisplay(t, 8, 2560, 1440, "IP"), 0))
		m.first.lost <- stopped // before the clock reaches the last timestamp
		r := startSession(t, m.source, m.send)
		synctest.Wait()
		r.cancel()
		r.wait(t)
		m.Close()
		var pts []uint64
		for _, s := range m.sent {
			pts = append(pts, s.pts)
		}
		if want := []uint64{0, 1000, 2000, 2001, 3001}; !slices.Equal(pts, want) {
			t.Errorf("timestamps %v, want %v", pts, want)
		}
	})
}

func TestRecoveryAfterBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second := onDisplay(t, 8, 2560, 1440, "IP")
		m := newMac(t, opens(second, 0))
		m.first.queue("P")
		r := startSession(t, m.source, func(ctx context.Context, cfg proto.SessionConfig, f proto.Frame, release func()) error {
			if cfg.ConfigID == 1 && f.FrameID == 3 {
				return transport.ErrBackpressure // the display is lost before a refresh arrives
			}
			return m.send(ctx, cfg, f, release)
		})
		m.first.lost <- stopped
		synctest.Wait()
		r.cancel()
		r.wait(t)
		m.Close()
		var got [][2]uint64
		for _, s := range m.sent {
			got = append(got, [2]uint64{s.id, uint64(s.config.ConfigID)})
		}
		if want := [][2]uint64{{1, 1}, {2, 1}, {3, 2}, {4, 2}}; !slices.Equal(got, want) {
			t.Errorf("sent frames and configurations %v, want %v", got, want)
		}
		m.first.releasedOnce(4)
		second.releasedOnce(2)
	})
}

func TestRecoveryRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		brief, second := onDisplay(t, 8, 1920, 1080, ""), onDisplay(t, 9, 1920, 1080, "I")
		brief.failure = stopped // gone again before its first picture
		m := newMac(t, fails(capture.ErrNoMainDisplay), fails(capture.ErrNoMainDisplay), opens(brief, 0), opens(second, 0))
		m.displays = func() ([]capture.Display, error) { return nil, capture.ErrNoMainDisplay }
		r := startSession(t, m.source, m.send)
		m.first.lost <- stopped
		time.Sleep(time.Second)
		r.cancel()
		r.wait(t)
		m.Close()
		// Failed attempts use neither a frame ID nor a configuration ID.
		if last := m.sent[len(m.sent)-1]; len(m.sent) != 4 || last.id != 4 || last.config.ConfigID != 2 || last.config.Width != 1920 {
			t.Errorf("sent %+v", m.sent)
		}
		if len(m.starts) != 5 || m.first.closes != 1 || brief.closes != 1 || second.closes != 1 {
			t.Errorf("%d starts; closed %d, %d and %d times", len(m.starts), m.first.closes, brief.closes, second.closes)
		}
		if !strings.Contains(m.log.String(), "stream resumed after 300 ms: main display (ID 9), 1920x1080\n") {
			t.Errorf("log:\n%s", m.log.String())
		}
	})
}

func TestRecoveryDeadline(t *testing.T) {
	var captures []*fakeCapture
	tests := map[string]func(t *testing.T) opening{
		"no main display": func(*testing.T) opening { return fails(capture.ErrNoMainDisplay) },
		"no picture":      func(t *testing.T) opening { return opens(onDisplay(t, 8, 2560, 1440, ""), 0) },
		// Losing further displays must not extend the deadline.
		"displays keep disappearing": func(t *testing.T) opening {
			return func(context.Context) (capturer, error) {
				c := onDisplay(t, uint32(10+len(captures)), 2560, 1440, "")
				captures = append(captures, c)
				time.AfterFunc(3*time.Second, func() { c.lost <- stopped })
				return c, nil
			}
		},
	}
	for name, later := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				captures = nil
				m := newMac(t, later(t))
				r := startSession(t, m.source, m.send)
				time.Sleep(time.Minute)
				m.first.lost <- stopped
				if err := m.ended(r, 10*time.Second); !errors.Is(err, ErrNoReplacement) {
					t.Errorf("run: %v", err)
				}
				m.Close()
				if len(m.sent) != 3 || m.first.closes != 1 {
					t.Errorf("sent %d pictures, closed %d times", len(m.sent), m.first.closes)
				}
				for _, c := range captures {
					if c.closes != 1 {
						t.Errorf("display %d closed %d times", c.display.ID, c.closes)
					}
				}
				if name == "displays keep disappearing" && len(captures) != 4 {
					t.Errorf("%d replacements, want 4", len(captures))
				}
				m.servesAgain()
			})
		})
	}
}

func TestRecoveryDeadlineRestartsAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second, third := onDisplay(t, 8, 2560, 1440, "I"), onDisplay(t, 2, 2560, 1440, "I")
		m := newMac(t, opens(second, 8*time.Second), opens(third, 8*time.Second))
		r := startSession(t, m.source, m.send)
		m.first.lost <- stopped
		time.Sleep(9 * time.Second)
		second.lost <- stopped
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if n := len(m.sent); n != 5 || m.sent[n-1].config.ConfigID != 3 {
			t.Errorf("sent %+v", m.sent)
		}
		r.cancel()
		r.wait(t)
		m.Close()
	})
}

// A native call that cannot be interrupted must delay neither the deadline nor
// the end of a session whose viewer was unpaired. Close waits for the call, so
// transport refuses new viewers until then.
func TestRecoveryWithStuckNativeCall(t *testing.T) {
	const stuck = 15 * time.Second
	tests := map[string]func(*mac, *fakeCapture){
		"lock check": func(m *mac, _ *fakeCapture) { m.locked = func() bool { time.Sleep(stuck); return false } },
		"close":      func(m *mac, _ *fakeCapture) { m.first.closing = stuck },
		"list": func(m *mac, _ *fakeCapture) {
			m.displays = func() ([]capture.Display, error) { time.Sleep(stuck); return nil, nil }
		},
		"start": func(m *mac, c *fakeCapture) { m.opens = []opening{opens(c, stuck)} },
		"failing start": func(m *mac, _ *fakeCapture) {
			m.opens = []opening{func(context.Context) (capturer, error) { time.Sleep(stuck); return nil, stopped }}
		},
	}
	for name, change := range tests {
		for _, unpaired := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					second := onDisplay(t, 8, 2560, 1440, "I")
					m := newMac(t, func(ctx context.Context) (capturer, error) {
						if err := ctx.Err(); err != nil {
							return nil, err // as capture.StartContext does
						}
						return second, nil
					})
					change(m, second)
					r := startSession(t, m.source, m.send)
					began := time.Now()
					m.first.lost <- stopped
					end, want := 10*time.Second, ErrNoReplacement
					if unpaired {
						end, want = time.Second, context.Canceled
						time.AfterFunc(end, r.cancel)
					}
					if err := m.ended(r, end); !errors.Is(err, want) {
						t.Errorf("run: %v, want %v", err, want)
					}
					m.Close()
					if took := time.Since(began); took != stuck {
						t.Errorf("Close returned after %v, want %v", took, stuck)
					}
					late := 0
					if name == "start" {
						late = 1
					}
					if len(m.sent) != 3 || m.first.closes != 1 || second.closes != late {
						t.Errorf("sent %d pictures; closed %d and %d times", len(m.sent), m.first.closes, second.closes)
					}
					m.servesAgain()
				})
			})
		}
	}
}

func TestLossesThatEndTheSession(t *testing.T) {
	permission := errors.New("capture: Screen Recording permission is required")
	encoder := errors.New("capture: no hardware HEVC encoder is available")
	tests := map[string]struct {
		change        func(*mac, *fakeCapture)
		cause         error // from the first capture
		want          string
		lists, starts int
	}{
		"fixed display":                 {func(m *mac, _ *fakeCapture) { m.options.Display, m.options.DisplayID = 1, 2 }, stopped, "disconnected", 0, 1},
		"permission removed":            {func(*mac, *fakeCapture) {}, permission, "permission", 0, 1},
		"encoder failure":               {func(*mac, *fakeCapture) {}, encoder, "encoder", 0, 1},
		"locked":                        {func(m *mac, _ *fakeCapture) { m.locked = func() bool { return true } }, stopped, "locked", 0, 1},
		"locked before the new picture": {func(m *mac, _ *fakeCapture) { m.locked = func() bool { return len(m.starts) > 1 } }, stopped, "locked", 1, 2},
		"display still connected": {func(m *mac, _ *fakeCapture) {
			m.displays = func() ([]capture.Display, error) {
				m.lists++
				return []capture.Display{{ID: 8, Main: true}, {ID: 2}}, nil
			}
		}, stopped, "still connected", 1, 1},
		"permission removed before the lookup": {func(m *mac, _ *fakeCapture) {
			m.displays = func() ([]capture.Display, error) { m.lists++; return nil, permission }
		}, stopped, "permission", 1, 1},
		"permission removed before the restart": {func(m *mac, _ *fakeCapture) { m.opens = []opening{fails(permission)} }, stopped, "permission", 1, 2},
		"encoder failure at the restart":        {func(m *mac, _ *fakeCapture) { m.opens = []opening{fails(encoder)} }, stopped, "encoder", 1, 2},
		"encoder failure before the picture": {func(_ *mac, c *fakeCapture) {
			<-c.frames
			c.failure = encoder
		}, stopped, "encoder", 1, 2},
		"exact size requested": {func(m *mac, c *fakeCapture) { c.display.Width, c.display.Height = 1920, 1080 }, stopped, "captured at 1920x1080", 1, 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				second := onDisplay(t, 8, 2560, 1440, "I")
				m := newMac(t, opens(second, 0))
				tt.change(m, second)
				exact := hello
				exact.Width, exact.Height = 2560, 1440
				if _, err := m.Configure(t.Context(), exact); err != nil {
					t.Fatal(err)
				}
				r := &session{done: make(chan error, 1)}
				go func() { r.done <- m.run(t.Context(), m.send, nil, nil) }()
				m.first.lost <- tt.cause
				if err := m.ended(r, 0); err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("run: %v, want %q", err, tt.want)
				}
				m.Close()
				if len(m.sent) != 3 || m.lists != tt.lists || len(m.starts) != tt.starts {
					t.Errorf("sent %d pictures, %d lookups, %d starts, want 3, %d, %d", len(m.sent), m.lists, len(m.starts), tt.lists, tt.starts)
				}
				opened := 0
				if tt.starts == 2 && !strings.HasSuffix(name, "restart") {
					opened = 1
				}
				if m.first.closes != 1 || second.closes != opened {
					t.Errorf("closed %d and %d times, want 1 and %d", m.first.closes, second.closes, opened)
				}
				if name == "locked before the new picture" {
					second.releasedOnce(1)
				}
				m.options.Display, m.options.DisplayID = 0, 0
				m.servesAgain()
			})
		})
	}
}

// fakeCapture reports any call on a closed capture.
func TestRecoveryRefreshAndStatistics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second := onDisplay(t, 8, 2560, 1440, "I")
		m := newMac(t, opens(second, 2200*time.Millisecond))
		m.first.stats = capture.Stats{Frames: 60, IDRs: 1, Bytes: 125000, Drops: 1, EncodeTime: 600 * time.Millisecond}
		second.stats = capture.Stats{Frames: 30, IDRs: 1, Bytes: 250000, Drops: 2, EncodeTime: 360 * time.Millisecond}
		r := startSession(t, m.source, m.send)
		time.Sleep(500 * time.Millisecond)
		r.refresh <- struct{}{}
		time.Sleep(time.Second)
		m.first.lost <- stopped
		time.Sleep(time.Second)
		r.refresh <- struct{}{} // 2.5 s: no capture is running
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()
		if m.first.refreshes != 1 || second.refreshes != 0 {
			t.Errorf("refreshes %d and %d during recovery", m.first.refreshes, second.refreshes)
		}
		time.Sleep(900 * time.Millisecond)
		r.refresh <- struct{}{} // 4.5 s
		synctest.Wait()
		if m.first.refreshes != 1 || second.refreshes != 1 {
			t.Errorf("refreshes %d and %d after recovery", m.first.refreshes, second.refreshes)
		}
		r.cancel()
		r.wait(t)
		m.Close()
		want := `viewer connected: main display (ID 2), 2560x1440, 60 fps, 100 Mbps
 60 fps |    1.0 Mbps | encode  10.0 ms | IDR 1 | drops 1 | sent 3 | client presented none (q=0 drop=0)
display lost: main display (ID 2), 2560x1440; looking for the new main display
  0 fps |    0.0 Mbps | encode   0.0 ms | IDR 0 | drops 0 | sent 3 | client presented none (q=0 drop=0)
  0 fps |    0.0 Mbps | encode   0.0 ms | IDR 0 | drops 0 | sent 3 | client presented none (q=0 drop=0)
stream resumed after 2200 ms: main display (ID 8), 2560x1440
 30 fps |    2.0 Mbps | encode  12.0 ms | IDR 1 | drops 2 | sent 4 | client presented none (q=0 drop=0)
`
		if m.log.String() != want {
			t.Errorf("log:\n%s\nwant:\n%s", m.log.String(), want)
		}
	})
}
