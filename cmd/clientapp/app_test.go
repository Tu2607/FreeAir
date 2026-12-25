package main

import (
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
	"time"

	"freeair/internal/settings"
	"freeair/internal/transport"
	"freeair/internal/viewer"
)

var valid = form{address: "192.168.1.50", port: "50000", buffer: 1, bitrate: 100, fullscreen: true}

// fakeUI records what the launcher shows.
type fakeUI struct {
	mu     sync.Mutex
	events []string
	asked  []string
	answer func(ctx context.Context) bool // nil answers No
	idle   chan struct{}                  // receives when the fields unlock
	quit   chan struct{}
}

func (u *fakeUI) add(event string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.events = append(u.events, event)
}

func (u *fakeUI) log() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.events)
}

func (u *fakeUI) status() string {
	events := u.log()
	for i := len(events) - 1; i >= 0; i-- {
		if text, ok := strings.CutPrefix(events[i], "status "); ok {
			return text
		}
	}
	return ""
}

func (u *fakeUI) SetStatus(text string) { u.add("status " + text) }
func (u *fakeUI) Hide()                 { u.add("hide") }
func (u *fakeUI) Quit()                 { u.add("quit"); u.quit <- struct{}{} }
func (u *fakeUI) Show()                 { u.add("show"); u.idle <- struct{}{} }
func (u *fakeUI) SetBusy(busy bool) {
	if busy {
		u.add("busy")
	} else {
		u.add("idle")
	}
}

func (u *fakeUI) Ask(ctx context.Context, title, text string) bool {
	u.mu.Lock()
	u.asked = append(u.asked, title+"\n"+text)
	u.mu.Unlock()
	return u.answer != nil && u.answer(ctx)
}

// fakeStore pairs and streams as its functions say.
type fakeStore struct {
	path    string
	paired  bool
	broken  error // reading the pairing fails
	forgets int
	pair    func(context.Context, transport.Prompt) error
	view    func(context.Context, viewer.Options) error
	options viewer.Options
	dialed  []netip.AddrPort
}

func (s *fakeStore) SettingsPath() string  { return s.path }
func (s *fakeStore) Paired() (bool, error) { return s.paired, s.broken }
func (s *fakeStore) Forget() error         { s.forgets++; s.paired = false; return nil }
func (s *fakeStore) Pair(ctx context.Context, addr netip.AddrPort, prompt transport.Prompt) error {
	s.dialed = append(s.dialed, addr)
	return s.pair(ctx, prompt)
}
func (s *fakeStore) View(ctx context.Context, _ context.CancelCauseFunc, o viewer.Options) error {
	s.dialed, s.options = append(s.dialed, o.Addr), o
	return s.view(ctx, o)
}

func newApp(t *testing.T) (*app, *fakeUI, *fakeStore) {
	u := &fakeUI{idle: make(chan struct{}, 10), quit: make(chan struct{}, 10)}
	s := &fakeStore{path: filepath.Join(t.TempDir(), "settings.json"), paired: true}
	a := &app{ui: u, openStore: func() (store, error) { return s, nil }, missingFile: func() string { return "" }}
	a.load()
	return a, u, s
}

func wait(t *testing.T, signal chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing happened for 10 s")
	}
}

func expect(t *testing.T, u *fakeUI, want ...string) {
	t.Helper()
	if got := u.log(); !slices.Equal(got, want) {
		t.Fatalf("events:\n%q\nwant:\n%q", got, want)
	}
}

// untilCancelled waits like a session, then returns nil for a user's quit.
func untilCancelled(ctx context.Context) error {
	<-ctx.Done()
	if err := context.Cause(ctx); err != viewer.ErrUserQuit {
		return err
	}
	return nil
}

func TestFirstStart(t *testing.T) {
	a, u, s := newApp(t)
	f, status := a.load()
	if want := (form{address: "", port: "50000", buffer: 1, bitrate: 100, fullscreen: true}); f != want || status != "Ready." {
		t.Errorf("got %+v, %q", f, status)
	}
	expect(t, u)
	if len(s.dialed) != 0 {
		t.Error("starting the app connected")
	}
	if _, err := os.Stat(s.path); err == nil {
		t.Error("starting the app saved settings")
	}

	a.openStore = func() (store, error) { return nil, errors.New("credstore: unsafe storage directory") }
	if f, status := a.load(); f != newForm(settings.Defaults()) || !strings.Contains(status, "older program") {
		t.Errorf("refused folder: %+v, %q", f, status)
	}
}

func TestInvalidFields(t *testing.T) {
	a, u, s := newApp(t)
	for _, f := range []form{
		{address: "", port: "50000"}, {address: "8.8.8.8", port: "50000"}, {address: "192.168.1.50:50000", port: "50000"},
		{address: "192.168.1.50", port: "80"}, {address: "192.168.1.50", port: "65536"}, {address: "192.168.1.50", port: "abc"},
	} {
		before := len(u.log())
		a.connect(f)
		a.pair(f)
		events := u.log()[before:]
		if len(events) != 2 || events[0] != events[1] || !strings.HasPrefix(events[0], "status ") {
			t.Errorf("%+v: %q", f, events)
		}
	}
	if len(s.dialed) != 0 {
		t.Error("connected with invalid fields")
	}
}

func TestSession(t *testing.T) {
	a, u, s := newApp(t)
	s.view = func(ctx context.Context, o viewer.Options) error {
		o.Shown()
		a.connect(valid) // ignored while a session runs
		a.pair(valid)
		a.stop()
		return untilCancelled(ctx)
	}
	f := form{address: "192.168.1.50", port: "5000", buffer: 2, bitrate: 25, fullscreen: false}
	a.connect(f)
	wait(t, u.idle)
	expect(t, u, "busy", "status Connecting to 192.168.1.50:5000…", "hide", "status Stopping…", "status Disconnected.", "idle", "show")
	if s.options.BufferFrames != 2 || s.options.BitrateMbps != 25 || s.options.Fullscreen || !slices.Equal(s.dialed, []netip.AddrPort{netip.MustParseAddrPort("192.168.1.50:5000")}) {
		t.Errorf("options %+v, dialed %v", s.options, s.dialed)
	}
	if got, _ := a.load(); got != f {
		t.Errorf("remembered %+v, want %+v", got, f)
	}

	// The next session starts in the same way.
	s.view = func(context.Context, viewer.Options) error { return transport.ErrHostBusy }
	a.connect(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "busy") {
		t.Error(u.status())
	}
}

func TestCancelWhileConnecting(t *testing.T) {
	a, u, s := newApp(t)
	s.view = func(ctx context.Context, _ viewer.Options) error {
		a.stop()
		a.stop()
		return untilCancelled(ctx)
	}
	a.connect(valid)
	wait(t, u.idle)
	if u.status() != "Cancelled." || slices.Contains(u.log(), "hide") {
		t.Fatalf("%q", u.log())
	}
	a.stop() // nothing runs
	if u.status() != "Cancelled." {
		t.Fatal(u.status())
	}
}

func TestConnectNeedsPairingAndFiles(t *testing.T) {
	a, u, s := newApp(t)
	a.missingFile = func() string { return "win_renderer.dll" }
	a.connect(valid)
	wait(t, u.idle)
	if !strings.HasPrefix(u.status(), "win_renderer.dll is missing") {
		t.Error(u.status())
	}
	a.missingFile = func() string { return "" }
	s.paired = false
	a.connect(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "not paired with a Mac yet") {
		t.Error(u.status())
	}
	s.broken = errors.New("credstore: unusable peer pin")
	a.connect(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "cannot read its saved pairing") {
		t.Error(u.status())
	}
	a.openStore = func() (store, error) { return nil, errors.New("credstore: unsafe storage directory") }
	a.connect(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "cannot use its folder") {
		t.Error(u.status())
	}
	if len(s.dialed) != 0 {
		t.Error("connected anyway")
	}
}

var candidate = transport.Candidate{Name: "Desk Mac", Address: &net.UDPAddr{IP: net.IPv4(192, 168, 1, 50), Port: 50000},
	LocalFingerprint: "local-fingerprint", Fingerprint: "peer-fingerprint"}

// approve pairs as the transport does.
func approve(ctx context.Context, prompt transport.Prompt) error {
	yes, err := prompt(ctx, candidate)
	if err != nil || yes {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return transport.ErrApprovalRejected
}

func TestPair(t *testing.T) {
	a, u, s := newApp(t)
	s.paired, s.pair = false, approve
	a.pair(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "not approved") || s.forgets != 0 {
		t.Errorf("answer No: %q, %d forgets", u.status(), s.forgets)
	}
	if len(u.asked) != 1 {
		t.Fatalf("asked %q", u.asked)
	}
	for _, want := range []string{"Desk Mac", "not verified", "192.168.1.50:50000", "This PC:\nlocal-fingerprint", "The Mac:\npeer-fingerprint"} {
		if !strings.Contains(u.asked[0], want) {
			t.Errorf("%q is missing from %q", want, u.asked[0])
		}
	}

	u.answer = func(context.Context) bool { return true }
	a.pair(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "on the Mac too") || !strings.Contains(u.status(), "Connect") {
		t.Error(u.status())
	}
	if got := settings.Load(s.path); got.Address != "192.168.1.50" {
		t.Errorf("saved %+v", got)
	}
}

func TestPairAsksBeforeForgetting(t *testing.T) {
	a, u, s := newApp(t)
	s.pair = func(context.Context, transport.Prompt) error { return transport.ErrApprovalRejected }
	a.pair(valid)
	wait(t, u.idle)
	if s.forgets != 0 || len(s.dialed) != 0 || !s.paired || u.status() != "Nothing was changed." {
		t.Fatalf("answer No: %d forgets, dialed %v, %q", s.forgets, s.dialed, u.status())
	}
	if !strings.Contains(u.asked[0], "right away") {
		t.Error(u.asked[0])
	}
	u.answer = func(context.Context) bool {
		if s.forgets != 0 {
			t.Error("forgot before the answer")
		}
		return true
	}
	a.pair(valid)
	wait(t, u.idle)
	if s.forgets != 1 || len(s.dialed) != 1 || !strings.Contains(u.status(), "not paired now") {
		t.Fatalf("answer Yes: %d forgets, dialed %v, %q", s.forgets, s.dialed, u.status())
	}
}

func TestCancelPairing(t *testing.T) {
	a, u, s := newApp(t)
	s.paired, s.pair = false, approve
	u.answer = func(ctx context.Context) bool {
		a.stop()
		<-ctx.Done() // closes the dialog
		return false
	}
	a.pair(valid)
	wait(t, u.idle)
	if !strings.Contains(u.status(), "cancelled") {
		t.Fatal(u.status())
	}
}

func TestClose(t *testing.T) {
	a, u, s := newApp(t)
	a.close(form{address: "10.0.0.2", port: "bad", buffer: 0, bitrate: 50})
	wait(t, u.quit)
	want := settings.Settings{Address: "10.0.0.2", Port: 50000, BufferFrames: 0, BitrateMbps: 50}
	if got := settings.Load(s.path); got != want {
		t.Errorf("saved %+v, want %+v", got, want)
	}

	a, u, s = newApp(t)
	running, end := make(chan struct{}, 1), make(chan struct{})
	s.view = func(ctx context.Context, _ viewer.Options) error {
		running <- struct{}{}
		<-ctx.Done()
		<-end // teardown takes a moment
		return nil
	}
	a.connect(valid)
	wait(t, running)
	a.close(valid)
	if slices.Contains(u.log(), "quit") {
		t.Fatal("quit before the session ended")
	}
	close(end)
	wait(t, u.quit)
	if events := u.log(); events[len(events)-1] != "quit" || slices.Contains(events, "show") {
		t.Errorf("%q", events)
	}

	// A second close does not wait for a stuck session.
	a, u, s = newApp(t)
	stuck := make(chan struct{})
	defer close(stuck)
	s.view = func(context.Context, viewer.Options) error {
		running <- struct{}{}
		<-stuck
		return nil
	}
	a.connect(valid)
	wait(t, running)
	a.close(valid)
	a.close(valid)
	wait(t, u.quit)
}

func TestFailedSaveDoesNotStop(t *testing.T) {
	a, u, s := newApp(t)
	s.path = filepath.Join(t.TempDir(), "missing", "settings.json")
	s.view = func(ctx context.Context, o viewer.Options) error { o.Shown(); a.stop(); return untilCancelled(ctx) }
	a.connect(valid)
	wait(t, u.idle)
	if u.status() != "Disconnected." {
		t.Fatal(u.status())
	}
	a.close(valid)
	wait(t, u.quit)
}

func TestMissingFile(t *testing.T) {
	dir := t.TempDir()
	for _, step := range []struct{ missing, create string }{
		{"win_renderer.dll", "win_renderer.dll"},
		{"avcodec-*.dll", "avcodec-62.dll"},
		{"avutil-*.dll", "avutil-60.dll"},
		{"swresample-*.dll", "swresample-6.dll"},
	} {
		if got := missingFile(dir); got != step.missing {
			t.Fatalf("got %q, want %q", got, step.missing)
		}
		if err := os.WriteFile(filepath.Join(dir, step.create), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := missingFile(dir); got != "" {
		t.Fatalf("complete folder: %q", got)
	}
}

// The real store keeps its files in a temporary directory here. It never opens
// this PC's identity.
func TestCredentials(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, dir)
	}
	s, err := openCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if name := filepath.Base(s.SettingsPath()); name != "client-settings.json" {
		t.Error(name)
	}
	if err := settings.Save(s.SettingsPath(), settings.Defaults()); err != nil {
		t.Error(err)
	}
	if paired, err := s.Paired(); paired || err != nil {
		t.Fatal(paired, err)
	}
	if err := s.(credentials).Pins().CompareAndSwap(nil, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if paired, err := s.Paired(); !paired || err != nil {
		t.Fatal(paired, err)
	}
	if err := s.Forget(); err != nil {
		t.Fatal(err)
	}
	if paired, err := s.Paired(); paired || err != nil {
		t.Fatal(paired, err)
	}
}
