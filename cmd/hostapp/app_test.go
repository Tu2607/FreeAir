package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"freeair/internal/capture"
	"freeair/internal/credstore"
	"freeair/internal/hosting"
	"freeair/internal/pairing"
	"freeair/internal/settings"
	"freeair/internal/standin"
	"freeair/internal/transport"
)

const address = "192.168.1.50"

// fakeUI remembers what the window shows and answers questions with ask.
type fakeUI struct {
	mu        sync.Mutex
	view      view
	addresses []string
	selected  string
	port      string
	questions []question
	quits     []bool
	ask       func(context.Context, question) bool
}

func (u *fakeUI) Show(v view) { u.mu.Lock(); u.view = v; u.mu.Unlock() }
func (u *fakeUI) Addresses(list []string, selected string) {
	u.mu.Lock()
	u.addresses, u.selected = list, selected
	u.mu.Unlock()
}
func (u *fakeUI) Port(text string) { u.mu.Lock(); u.port = text; u.mu.Unlock() }
func (u *fakeUI) Quit(ok bool)     { u.mu.Lock(); u.quits = append(u.quits, ok); u.mu.Unlock() }

// shown returns a copy of what the window shows.
func (u *fakeUI) shown() (v view, questions []question, quits []bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.view, slices.Clone(u.questions), slices.Clone(u.quits)
}

func (u *fakeUI) Ask(ctx context.Context, q question) bool {
	u.mu.Lock()
	u.questions = append(u.questions, q)
	u.mu.Unlock()
	return u.ask(ctx, q)
}

func yes(context.Context, question) bool { return true }
func no(context.Context, question) bool  { return false }

// open is a question that nobody answers.
func open(ctx context.Context, _ question) bool { <-ctx.Done(); return false }

// fakeHost serves until its context ends, and then for as long as stuck.
type fakeHost struct {
	report func(transport.Buffers, error)
	addr   netip.AddrPort
	err    error // ends Serve at once
	stuck  time.Duration
}

func (h *fakeHost) Serve(ctx context.Context, addr netip.AddrPort, report func(transport.Buffers, error)) error {
	h.addr, h.report = addr, report
	if h.err != nil {
		return h.err
	}
	report(transport.Buffers{}, nil)
	<-ctx.Done()
	time.Sleep(h.stuck)
	return ctx.Err()
}

type fakeDevice func(context.Context, netip.AddrPort, transport.Prompt) error

func (d fakeDevice) PairHost(ctx context.Context, addr netip.AddrPort, prompt transport.Prompt) error {
	return d(ctx, addr, prompt)
}

type fixture struct {
	*app
	t       *testing.T
	ui      *fakeUI
	host    *fakeHost
	store   *credstore.Store
	resized func(width, height int)
	active  int // stayActive calls that were not released
	opened  int
	saved   standin.State // the stand-in setting
}

var qhd, macOS = standin.State{Kind: standin.QHD, Values: "both"}, standin.State{Kind: standin.Default, Values: "none"}

// run calls test in a synctest bubble, with the storage folder in a temporary
// directory. Until a test replaces it, reaching the stand-in change is an error.
func run(t *testing.T, test func(f *fixture)) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, dir)
	}
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{t: t, ui: &fakeUI{ask: no}, host: new(fakeHost), store: store, saved: macOS}
		f.app = newApp(f.ui, system{
			openStore: func() (*credstore.Store, error) { return credstore.Open(credstore.Host) },
			openHost: func(_ context.Context, _ *credstore.Store, resized func(int, int)) (host, error) {
				f.opened++
				f.resized = resized
				return f.host, nil
			},
			openDevice: func(*credstore.Store) (device, error) {
				return fakeDevice(func(context.Context, netip.AddrPort, transport.Prompt) error { return nil }), nil
			},
			addresses:   func() []string { return []string{"10.0.0.7", address} },
			readStandIn: func() (standin.State, error) { return f.saved, nil },
			changeStandIn: func(standin.Kind) (standin.State, error) {
				t.Error("reached the code that asks for administrator rights")
				return f.saved, nil
			},
			stayActive: func() func() { f.active++; return func() { f.active-- } },
		})
		f.launch()
		test(f)
		if f.active != 0 {
			t.Errorf("%d activities still held", f.active)
		}
	})
}

func (f *fixture) view() view            { v, _, _ := f.ui.shown(); return v }
func (f *fixture) questions() []question { _, q, _ := f.ui.shown(); return q }
func (f *fixture) quits() []bool         { _, _, q := f.ui.shown(); return q }

// status waits until nothing moves and checks the status line.
func (f *fixture) status(want string) {
	f.t.Helper()
	synctest.Wait()
	if got := f.view().Status; !strings.Contains(got, want) {
		f.t.Errorf("status %q, want %q", got, want)
	}
}

func (f *fixture) controls(action string, on, idle bool) {
	f.t.Helper()
	v := f.view()
	if v.Action != action || v.ActionOn != on || v.Idle != idle || v.StandInOn != idle {
		f.t.Errorf("controls %+v, want %q %v, others %v", v, action, on, idle)
	}
}

func (f *fixture) paired() bool {
	f.t.Helper()
	_, err := f.store.Pins().Load()
	if err != nil && !errors.Is(err, transport.ErrNotFound) {
		f.t.Fatal(err)
	}
	return err == nil
}

func (f *fixture) addPairing() {
	f.t.Helper()
	if err := f.store.Pins().CompareAndSwap(nil, make([]byte, 32)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) settings() settings.Settings {
	return settings.Load(filepath.Join(f.store.Dir(), "host-settings.json"))
}

func TestLaunchOnlyShowsTheWindow(t *testing.T) {
	run(t, func(f *fixture) {
		f.status("Stopped.")
		f.controls("Start", true, true)
		if f.ui.port != "50000" || f.ui.selected != "10.0.0.7" || !slices.Equal(f.ui.addresses, []string{"10.0.0.7", address}) {
			t.Errorf("port %q, address %q of %q", f.ui.port, f.ui.selected, f.ui.addresses)
		}
		if f.opened != 0 || len(f.questions()) != 0 {
			t.Errorf("%d hosts opened, questions %+v", f.opened, f.questions())
		}

		// The next start of the app uses the saved choices.
		if err := settings.Save(f.path, settings.Settings{Address: address, Port: 5000}); err != nil {
			t.Fatal(err)
		}
		f.launch()
		if f.ui.port != "5000" || f.ui.selected != address {
			t.Errorf("port %q, address %q", f.ui.port, f.ui.selected)
		}
	})
}

func TestAddressSelection(t *testing.T) {
	run(t, func(f *fixture) {
		f.app.saved.Address = address
		for _, tt := range []struct {
			list         []string
			current, now string
		}{
			{[]string{"10.0.0.7", address}, "", address},            // the saved one
			{[]string{"10.0.0.7", address}, "10.0.0.7", "10.0.0.7"}, // the user's choice
			{[]string{"10.0.0.7", "10.0.0.8"}, address, "10.0.0.7"}, // both are gone
			{[]string{"10.0.0.7", address}, "192.168.9.9", address}, // the choice is gone
			{nil, address, ""},
		} {
			f.sys.addresses = func() []string { return tt.list }
			f.refresh(tt.current)
			if f.ui.selected != tt.now || !slices.Equal(f.ui.addresses, tt.list) {
				t.Errorf("%q with %q selected: %q, want %q", tt.list, tt.current, f.ui.selected, tt.now)
			}
		}
	})
}

func TestHosting(t *testing.T) {
	run(t, func(f *fixture) {
		go f.act(address, "5000")
		f.status("Waiting for the PC to connect.")
		f.controls("Stop", true, false)
		if f.host.addr != netip.MustParseAddrPort(address+":5000") || f.active != 1 {
			t.Errorf("listening on %v, %d activities", f.host.addr, f.active)
		}
		if got := f.settings(); got.Address != address || got.Port != 5000 {
			t.Errorf("saved %+v", got)
		}

		// Listing addresses or reading settings has no place in a stream.
		f.sys.addresses = func() []string { t.Error("addresses read while hosting"); return nil }
		f.refresh(address)

		f.resized(2560, 1440)
		f.status("PC connected, 1440p.")
		f.resized(1920, 1080)
		f.status("PC connected, 1080p.")
		f.resized(1728, 1080)
		f.status("PC connected, 1728 × 1080.")
		f.host.report(transport.Buffers{}, hosting.ErrLocked)
		f.status("Unlock it, then connect again from the PC. Waiting for the PC to connect.")
		f.resized(2560, 1440)
		f.status("PC connected, 1440p.")
		f.host.report(transport.Buffers{}, nil)
		f.status("The PC disconnected. Waiting for the PC to connect.")

		go f.act(address, "5000")
		f.status("Stopped.")
		f.controls("Start", true, true)
	})
}

func TestStopShowsProgress(t *testing.T) {
	run(t, func(f *fixture) {
		f.host.stuck = 3 * time.Second
		go f.start(address, "5000")
		synctest.Wait()
		f.stop()
		f.status("Stopping…")
		f.controls("Stop", false, false)
		f.host.report(transport.Buffers{}, context.Canceled) // late reports change nothing
		f.resized(2560, 1440)
		f.stop()
		f.status("Stopping…")
		time.Sleep(3 * time.Second)
		f.status("Stopped.")
	})
}

func TestStopDuringStartup(t *testing.T) {
	run(t, func(f *fixture) {
		f.sys.openHost = func(ctx context.Context, _ *credstore.Store, _ func(int, int)) (host, error) {
			<-ctx.Done()
			time.Sleep(time.Second) // macOS still shows a Keychain dialog
			return f.host, nil
		}
		go f.start(address, "50000")
		f.status("Starting…")
		f.controls("Stop", true, false)
		f.stop()
		f.status("Stopping…")
		time.Sleep(time.Second)
		f.status("Stopped.")
		if f.host.report != nil {
			t.Error("listened after Stop")
		}
	})
}

func TestStartProblems(t *testing.T) {
	for name, tt := range map[string]struct {
		address, port string
		open, serve   error
		want          string
	}{
		"no address":   {"", "50000", nil, nil, "no address on a private network"},
		"port text":    {address, "abc", nil, nil, "number from 1024 to 65535"},
		"low port":     {address, "80", nil, nil, "number from 1024 to 65535"},
		"high port":    {address, "65536", nil, nil, "number from 1024 to 65535"},
		"not paired":   {address, "50000", hosting.ErrNotPaired, nil, "No PC is paired yet"},
		"permission":   {address, "50000", capture.ErrNoPermission, nil, "Screen & System Audio Recording"},
		"Keychain":     {address, "50000", &hosting.IdentityError{Err: errors.New("denied")}, nil, "Keychain"},
		"cannot serve": {address, "50000", nil, errors.New("odd"), "Something went wrong. Cause: odd."},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, func(f *fixture) {
				f.host.err = tt.serve
				if tt.open != nil {
					f.sys.openHost = func(context.Context, *credstore.Store, func(int, int)) (host, error) { return nil, tt.open }
				}
				f.start(tt.address, tt.port)
				f.status(tt.want)
				f.controls("Start", true, true)
			})
		})
	}
}

func TestUnusableFolder(t *testing.T) {
	run(t, func(f *fixture) {
		f.sys.openStore = func() (*credstore.Store, error) {
			return nil, errors.New("credstore: unsafe storage directory: open to others")
		}
		f.path = ""
		f.launch()
		f.status("cannot use its folder")
		for _, action := range []func(string, string){f.start, f.pair} {
			action(address, "50000")
			f.status("cannot use its folder in Application Support: unsafe storage directory: open to others.")
		}
		f.quit(address, "50000")
		if !slices.Equal(f.quits(), []bool{true}) {
			t.Errorf("quit answers %v", f.quits())
		}
	})
}

func TestFailedSaveDoesNotStopTheUser(t *testing.T) {
	run(t, func(f *fixture) {
		f.path = filepath.Join(f.store.Dir(), "missing", "settings.json")
		go f.start(address, "50000")
		f.status("Waiting")
		f.stop()
		synctest.Wait()
	})
}

func TestPairing(t *testing.T) {
	candidate := transport.Candidate{Name: "Desk PC", Address: &net.UDPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 51000},
		LocalFingerprint: "local", Fingerprint: "peer"}
	for name, tt := range map[string]struct {
		ask    func(context.Context, question) bool
		result error // of PairHost, if the prompt does not decide it
		want   string
	}{
		"approved":  {yes, nil, "Approve on the PC too, then choose Start."},
		"refused":   {no, nil, "not approved. Nothing was saved."},
		"timed out": {open, nil, "timed out after 60 seconds. Nothing was saved."},
		"replaced":  {yes, transport.ErrKeyReplacement, "Another device is already paired"},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, func(f *fixture) {
				f.ui.ask = tt.ask
				f.sys.openDevice = func(*credstore.Store) (device, error) {
					return fakeDevice(func(ctx context.Context, addr netip.AddrPort, prompt transport.Prompt) error {
						f.controls("Cancel", true, false)
						if addr.String() != address+":50000" || f.active != 1 {
							t.Errorf("pairing on %v with %d activities", addr, f.active)
						}
						if tt.result != nil {
							return tt.result
						}
						ctx, cancel := context.WithTimeout(ctx, time.Minute)
						defer cancel()
						ok, err := prompt(ctx, candidate)
						if err := errors.Join(err, ctx.Err()); err != nil {
							return err
						}
						if !ok {
							return transport.ErrApprovalRejected
						}
						return nil
					}), nil
				}
				f.pair(address, "50000")
				f.status(tt.want)
				f.controls("Start", true, true)
				if tt.result == nil {
					want := question{"Pair with this device?", pairing.Details(candidate, "This Mac", "The PC"), "Yes", "No"}
					if len(f.questions()) != 1 || f.questions()[0] != want {
						t.Errorf("asked %+v", f.questions())
					}
				}
				if got := f.settings(); got.Address != address {
					t.Errorf("saved %+v", got)
				}
			})
		})
	}
}

func TestExistingPairing(t *testing.T) {
	for name, tt := range map[string]struct {
		ask    func(context.Context, question) bool
		device error
		kept   bool
		want   string
	}{
		"kept":            {no, nil, true, "The existing pairing was kept."},
		"forgotten":       {yes, nil, false, "Paired on this Mac."},
		"Keychain denied": {yes, &hosting.IdentityError{Err: errors.New("denied")}, true, "Keychain"},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, func(f *fixture) {
				f.addPairing()
				f.ui.ask = tt.ask
				paired := false
				f.sys.openDevice = func(*credstore.Store) (device, error) {
					if tt.device != nil {
						return nil, tt.device
					}
					return fakeDevice(func(context.Context, netip.AddrPort, transport.Prompt) error {
						paired = true
						if f.paired() {
							t.Error("pairing started with the old pairing in place")
						}
						return nil
					}), nil
				}
				f.pair(address, "50000")
				f.status(tt.want)
				if f.paired() != tt.kept || paired == tt.kept {
					t.Errorf("old pairing kept: %v, pairing started: %v", f.paired(), paired)
				}
				if tt.device == nil && (len(f.questions()) != 1 || !strings.Contains(f.questions()[0].Text, "removed right away")) {
					t.Errorf("asked %+v", f.questions())
				}
			})
		})
	}
}

func TestCancelPairing(t *testing.T) {
	run(t, func(f *fixture) {
		f.sys.openDevice = func(*credstore.Store) (device, error) {
			return fakeDevice(func(ctx context.Context, _ netip.AddrPort, _ transport.Prompt) error {
				<-ctx.Done()
				return ctx.Err()
			}), nil
		}
		go f.pair(address, "50000")
		f.status("Pairing. Choose Pair on the PC within 60 seconds.")
		f.act(address, "50000")
		f.status("Pairing was cancelled. Nothing was saved.")

		// Cancelling the question about the old pairing keeps it.
		f.addPairing()
		f.ui.ask = open
		go f.pair(address, "50000")
		synctest.Wait()
		f.stop()
		f.status("The existing pairing was kept.")
		if !f.paired() {
			t.Error("the pairing is gone")
		}
	})
}

func TestOneActionAtATime(t *testing.T) {
	run(t, func(f *fixture) {
		go f.start(address, "50000")
		synctest.Wait()
		f.start(address, "50001")
		f.pair(address, "50001")
		f.changeStandIn(standin.QHD)
		f.status("Waiting")
		if f.opened != 1 || len(f.questions()) != 0 || f.settings().Port != 50000 {
			t.Errorf("%d hosts, questions %+v, port %d", f.opened, f.questions(), f.settings().Port)
		}
		f.stop()
		synctest.Wait()
	})
}

func TestChangeStandIn(t *testing.T) {
	half := standin.State{Kind: standin.Half, Values: "one of two"}
	for name, tt := range map[string]struct {
		ask    func(context.Context, question) bool
		after  standin.State
		err    error
		called bool
		want   string
	}{
		"changed":           {yes, qhd, nil, true, "set to 1440p. Keep the monitor connected and restart this Mac before you switch HDMI."},
		"not confirmed":     {no, macOS, nil, false, "was not changed"},
		"prompt closed":     {yes, macOS, standin.ErrCancelled, true, "Nothing was changed."},
		"half changed":      {yes, half, errors.Join(standin.ErrHalf, errors.New("denied")), true, "Choose Undo"},
		"changed by others": {yes, standin.State{Values: "odd"}, standin.ErrUnknown, true, "changed nothing"},
		"failed":            {yes, macOS, errors.New("denied"), true, "could not be changed. Cause: denied."},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, func(f *fixture) {
				f.ui.ask = tt.ask
				called := false
				f.sys.changeStandIn = func(target standin.Kind) (standin.State, error) {
					called = true
					if target != standin.QHD {
						t.Errorf("target %v", target)
					}
					f.controls("Cancel", false, false)
					f.saved = tt.after
					return tt.after, tt.err
				}
				f.changeStandIn(standin.QHD)
				f.status(tt.want)
				if called != tt.called {
					t.Errorf("change called: %v, want %v", called, tt.called)
				}
				if len(f.questions()) != 1 {
					t.Fatalf("asked %+v", f.questions())
				}
				for _, want := range []string{"undocumented", "every user", "macOS update", "administrator password"} {
					if !strings.Contains(f.questions()[0].Text, want) {
						t.Errorf("%q is missing from %q", want, f.questions()[0].Text)
					}
				}
				v := f.view()
				if v.Undo != (tt.after == half) || tt.after.Kind != standin.Unknown && tt.after != half && v.StandIn != tt.after.Kind {
					t.Errorf("view %+v", v)
				}
			})
		})
	}
}

func TestUndoStandIn(t *testing.T) {
	half := standin.State{Kind: standin.Half, Values: "one of two"}
	for _, before := range []standin.State{qhd, macOS} { // what a half change started from
		run(t, func(f *fixture) {
			f.saved = before
			f.refresh("")
			f.saved = half
			f.refresh("")
			if v := f.view(); !v.Undo || v.StandInOn || v.StandIn != standin.Unknown || !strings.Contains(v.StandInNote, half.Values) {
				t.Errorf("view %+v", v)
			}
			f.changeStandIn(standin.QHD) // the list is off
			f.undoStandIn()              // not confirmed
			f.status("was not changed")

			f.ui.ask = yes
			f.sys.changeStandIn = func(target standin.Kind) (standin.State, error) {
				if target != before.Kind {
					t.Errorf("undo sets %v, want %v", target, before.Kind)
				}
				f.saved = before
				return before, nil
			}
			f.undoStandIn()
			f.status("is set to")
			if v := f.view(); v.Undo || v.StandIn != before.Kind || len(f.questions()) != 2 || !strings.Contains(f.questions()[1].Text, half.Values) {
				t.Errorf("view %+v, questions %+v", v, f.questions())
			}
		})
	}
}

func TestUnknownStandInIsLeftAlone(t *testing.T) {
	run(t, func(f *fixture) {
		f.ui.ask = yes
		check := func(note string) {
			t.Helper()
			f.refresh("")
			f.changeStandIn(standin.QHD)
			f.undoStandIn()
			if v := f.view(); v.StandInOn || v.Undo || !strings.Contains(v.StandInNote, note) || len(f.questions()) != 0 {
				t.Errorf("view %+v, questions %+v", v, f.questions())
			}
		}
		f.saved = standin.State{Kind: standin.Unknown, Values: "DefaultVFBWide=1920"}
		check("DefaultVFBWide=1920")
		f.sys.readStandIn = func() (standin.State, error) { return standin.State{}, os.ErrPermission }
		check("could not be read")
	})
}

func TestQuit(t *testing.T) {
	quits := func(f *fixture, want ...bool) {
		t.Helper()
		synctest.Wait()
		if !slices.Equal(f.quits(), want) {
			t.Errorf("quit answers %v, want %v", f.quits(), want)
		}
	}
	t.Run("stopped", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.quit(address, "5000")
			quits(f, true)
			if got := f.settings(); got.Address != address || got.Port != 5000 {
				t.Errorf("saved %+v", got)
			}
			f.start(address, "5000") // too late
			if f.opened != 0 {
				t.Error("started while quitting")
			}
		})
	})
	t.Run("keeps valid fields", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.quit(address, "nonsense")
			if got := f.settings(); got.Address != address || got.Port != 50000 {
				t.Errorf("saved %+v", got)
			}
		})
	})
	t.Run("waiting for a PC", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.host.stuck = time.Second
			go f.start(address, "5000")
			synctest.Wait()
			go f.quit(address, "5000")
			quits(f)
			time.Sleep(time.Second)
			quits(f, true)
			if len(f.questions()) != 0 {
				t.Errorf("asked %+v", f.questions())
			}
		})
	})
	t.Run("PC connected", func(t *testing.T) {
		run(t, func(f *fixture) {
			go f.start(address, "5000")
			synctest.Wait()
			f.resized(2560, 1440)
			f.quit(address, "5000")
			quits(f, false)
			f.status("PC connected")
			f.ui.ask = yes
			f.quit(address, "5000")
			quits(f, false, true)
			f.status("Stopped.")
		})
	})
	t.Run("stuck host", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.host.stuck = time.Hour
			go f.start(address, "5000")
			synctest.Wait()
			began := time.Now()
			go f.quit(address, "5000")
			synctest.Wait()
			f.quit(address, "5000") // a second request gets no answer of its own
			time.Sleep(quitLimit)
			quits(f, true)
			if took := time.Since(began); took != quitLimit {
				t.Errorf("took %v", took)
			}
			time.Sleep(time.Hour)
			synctest.Wait()
		})
	})
	t.Run("pairing question", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.addPairing()
			f.ui.ask = open
			go f.pair(address, "5000")
			synctest.Wait()
			f.quit(address, "5000")
			quits(f, true)
			if !f.paired() {
				t.Error("the pairing is gone")
			}
		})
	})
	t.Run("password prompt", func(t *testing.T) {
		run(t, func(f *fixture) {
			f.ui.ask = yes
			f.sys.changeStandIn = func(standin.Kind) (standin.State, error) {
				f.stop()
				f.quit(address, "5000")
				f.status("Answer the password prompt first, then quit.")
				return qhd, nil
			}
			f.changeStandIn(standin.QHD)
			quits(f, false)
			f.quit(address, "5000")
			quits(f, false, true)
		})
	})
}

func TestPrivateAddresses(t *testing.T) {
	var all []net.Addr
	for _, s := range []string{"127.0.0.1/8", "fd00::5/64", "169.254.3.4/16", "192.168.1.50/24", "fe80::1/64", "8.8.8.8/24",
		"10.0.0.7/8", "::1/128", "2001:db8::1/64", "172.16.0.9/12", "100.64.0.1/10"} {
		ip, network, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, &net.IPNet{IP: ip, Mask: network.Mask}) // 16-byte form, as Go may return
	}
	all = append(all, &net.UnixAddr{Name: "x"})
	if got, want := privateAddresses(all), []string{"192.168.1.50", "10.0.0.7", "172.16.0.9", "fd00::5"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// The real list follows the same rule.
	for _, s := range realSystem(nil).addresses() {
		if _, err := settings.ParseAddress(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
}

func TestSettingsHoldNoSecrets(t *testing.T) {
	run(t, func(f *fixture) {
		f.quit(address, "5000")
		data, err := os.ReadFile(f.path)
		if err != nil || !bytes.Contains(data, []byte(address)) || bytes.Count(data, []byte(":")) != 5 {
			t.Errorf("settings file %s, %v", data, err)
		}
	})
}
