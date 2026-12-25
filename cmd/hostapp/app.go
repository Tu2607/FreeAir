// Command hostapp is the Mac app: a small window that hosts the screen for one
// paired PC. This file and the messages hold every decision; the window only
// shows them.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"freeair/internal/credstore"
	"freeair/internal/pairing"
	"freeair/internal/settings"
	"freeair/internal/standin"
	"freeair/internal/transport"
)

// quitLimit bounds the wait for macOS to stop the capture.
const quitLimit = 5 * time.Second

// ui is the window. Any goroutine may call it, and only Ask waits.
type ui interface {
	Show(view)
	Addresses(list []string, selected string)
	Port(text string)
	// Ask returns true only if the user clicks the yes button. The end of ctx
	// closes the question.
	Ask(ctx context.Context, q question) bool
	// Quit answers a request to quit.
	Quit(ok bool)
}

// view is everything the window shows besides the address and the port.
type view struct {
	Action   string // title of the main button
	ActionOn bool
	Idle     bool // the fields and the other buttons can be used
	Status   string

	StandIn     standin.Kind // selected choice; only Default and QHD are in the list
	StandInOn   bool
	StandInNote string
	Undo        bool // offer to undo a half change
}

type question struct{ Title, Text, Yes, No string }

// host and device are the parts of hosting.Host and transport.Device in use.
type host interface {
	Serve(ctx context.Context, addr netip.AddrPort, report func(transport.Buffers, error)) error
}

type device interface {
	PairHost(ctx context.Context, addr netip.AddrPort, prompt transport.Prompt) error
}

// system holds the operations that tests replace.
type system struct {
	openStore     func() (*credstore.Store, error)
	openHost      func(ctx context.Context, store *credstore.Store, resized func(width, height int)) (host, error)
	openDevice    func(*credstore.Store) (device, error)
	addresses     func() []string
	readStandIn   func() (standin.State, error)
	changeStandIn func(standin.Kind) (standin.State, error)
	stayActive    func() (release func()) // keeps macOS from slowing the app down
}

type state int

const (
	stopped state = iota
	starting
	waiting
	connected
	stopping
	pairingPC
	changing // the stand-in display
)

// app runs one action at a time: hosting, pairing or a stand-in change. The
// window's events call its methods, each on a goroutine of its own.
type app struct {
	ui  ui
	sys system

	mu       sync.Mutex
	state    state
	note     string // how the last action or session ended
	picture  string // what a connected PC receives
	saved    settings.Settings
	path     string // of the settings; empty if the folder cannot be used
	cancel   context.CancelFunc
	done     chan struct{} // closed when the current action has ended
	prompted bool          // macOS may be asking for the password
	quitting bool

	standIn    standin.State
	standInErr error
	previous   standin.Kind // last complete setting, which an undo restores
}

func newApp(u ui, sys system) *app {
	return &app{ui: u, sys: sys, saved: settings.Defaults(), previous: standin.Default}
}

// launch fills the window. It neither listens nor connects.
func (a *app) launch() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if store, err := a.sys.openStore(); err != nil {
		a.note = message(&storageError{err})
	} else {
		a.path = filepath.Join(store.Dir(), string(credstore.Host)+"-settings.json")
		a.saved = settings.Load(a.path)
	}
	a.ui.Port(strconv.Itoa(a.saved.Port))
	a.refreshLocked("")
}

// refresh runs when the window becomes active, because the network or the
// stand-in setting may have changed meanwhile.
func (a *app) refresh(address string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == stopped {
		a.refreshLocked(address)
	}
}

func (a *app) refreshLocked(address string) {
	list := a.sys.addresses()
	if !slices.Contains(list, address) {
		address = a.saved.Address
	}
	if !slices.Contains(list, address) {
		address = ""
		if len(list) > 0 {
			address = list[0]
		}
	}
	a.ui.Addresses(list, address)
	a.setStandInLocked(a.sys.readStandIn())
	a.showLocked()
}

func (a *app) setStandInLocked(s standin.State, err error) {
	a.standIn, a.standInErr = s, err
	if err == nil && (s.Kind == standin.Default || s.Kind == standin.QHD) {
		a.previous = s.Kind
	}
}

// act is the main button. It starts the host or ends whatever is running.
func (a *app) act(address, port string) {
	a.mu.Lock()
	idle := a.state == stopped
	a.mu.Unlock()
	if idle {
		a.start(address, port)
	} else {
		a.stop()
	}
}

func (a *app) start(address, port string) {
	addr, ctx, ok := a.beginAt(starting, address, port)
	if !ok {
		return
	}
	err := a.host(ctx, addr)
	if ctx.Err() != nil {
		a.finish("")
		return
	}
	a.finish(message(err))
}

func (a *app) host(ctx context.Context, addr netip.AddrPort) error {
	store, err := a.sys.openStore()
	if err != nil {
		return &storageError{err}
	}
	h, err := a.sys.openHost(ctx, store, a.connected)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	defer a.sys.stayActive()()
	listening := false
	return h.Serve(ctx, addr, func(_ transport.Buffers, err error) {
		if !listening { // the first report is about the listener
			listening = true
			a.wait("")
			return
		}
		a.wait(message(err))
	})
}

func (a *app) wait(note string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == stopping {
		return
	}
	a.state, a.note = waiting, note
	a.showLocked()
}

// connected runs when a session is ready and again after a display change.
func (a *app) connected(width, height int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == stopping {
		return
	}
	a.state, a.note, a.picture = connected, "", pictureName(width, height)
	a.showLocked()
}

func (a *app) pair(address, port string) {
	addr, ctx, ok := a.beginAt(pairingPC, address, port)
	if !ok {
		return
	}
	a.finish(a.enroll(ctx, addr))
}

// enroll returns how the pairing ended, for the status line.
func (a *app) enroll(ctx context.Context, addr netip.AddrPort) string {
	store, err := a.sys.openStore()
	if err != nil {
		return message(&storageError{err})
	}
	// Load the key first. If the user denies access, the old pairing is still there.
	d, err := a.sys.openDevice(store)
	if err != nil {
		return message(err)
	}
	if _, err := store.Pins().Load(); err == nil {
		if !a.ui.Ask(ctx, question{
			Title: "Forget the paired PC?",
			Text: "This Mac is already paired. To pair again, FreeAir must forget that PC first. " +
				"The old pairing is removed right away, even if the new one is not completed.",
			Yes: "Forget", No: "Cancel",
		}) {
			return "The existing pairing was kept."
		}
		if _, err := store.Forget(); err != nil {
			return message(err)
		}
	} else if !errors.Is(err, transport.ErrNotFound) {
		return message(err)
	}
	if ctx.Err() != nil {
		return pairMessage(ctx.Err())
	}
	defer a.sys.stayActive()()
	return pairMessage(d.PairHost(ctx, addr, func(ctx context.Context, c transport.Candidate) (bool, error) {
		return a.ui.Ask(ctx, question{
			Title: "Pair with this device?",
			Text:  pairing.Details(c, "This Mac", "The PC"),
			Yes:   "Yes", No: "No",
		}), nil
	}))
}

// changeStandIn runs when the user picks another stand-in display.
func (a *app) changeStandIn(target standin.Kind) {
	a.mu.Lock()
	known := a.standInErr == nil && (a.standIn.Kind == standin.Default || a.standIn.Kind == standin.QHD)
	if !known || a.standIn.Kind == target {
		a.showLocked() // puts the list back to the saved choice
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	a.setStandIn(target, "Set the stand-in display to "+standInName(target)+"?", "")
}

// undoStandIn runs when the user chooses to undo a half change.
func (a *app) undoStandIn() {
	a.mu.Lock()
	target, half := a.previous, a.standInErr == nil && a.standIn.Kind == standin.Half
	values := a.standIn.Values
	a.mu.Unlock()
	if half {
		a.setStandIn(target, "Undo the half change?",
			"The saved values are "+values+". FreeAir will set the stand-in display to "+standInName(target)+".\n\n")
	}
}

// setStandIn is the only way to the code that asks for administrator rights. It
// asks the user first, every time.
func (a *app) setStandIn(target standin.Kind, title, text string) {
	ctx, ok := a.begin(changing)
	if !ok {
		return
	}
	yes := a.ui.Ask(ctx, question{
		Title: title,
		Text: text + "macOS uses the stand-in display when no monitor is connected. The setting is undocumented, " +
			"affects every user of this Mac and may stop working after a macOS update.\n\n" +
			"macOS will ask for an administrator password. FreeAir does not see it.",
		Yes: "Change", No: "Cancel",
	})
	a.mu.Lock()
	yes = yes && ctx.Err() == nil
	a.prompted = yes // from here on, quitting could interrupt the change halfway
	a.showLocked()
	a.mu.Unlock()
	if !yes {
		a.finish("The stand-in display was not changed.")
		return
	}

	s, err := a.sys.changeStandIn(target)
	var readErr error
	if err != nil {
		s, readErr = a.sys.readStandIn() // show what is saved now
	}
	a.mu.Lock()
	a.prompted = false
	a.setStandInLocked(s, readErr)
	a.mu.Unlock()
	a.finish(standInMessage(target, err))
}

// beginAt starts an action that listens on the network.
func (a *app) beginAt(s state, address, port string) (netip.AddrPort, context.Context, bool) {
	addr, err := endpoint(address, port)
	if err != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.state == stopped {
			a.note = err.Error()
			a.showLocked()
		}
		return addr, nil, false
	}
	ctx, ok := a.begin(s)
	if ok {
		a.mu.Lock()
		a.saveLocked(address, port)
		a.mu.Unlock()
	}
	return addr, ctx, ok
}

func endpoint(address, port string) (netip.AddrPort, error) {
	if address == "" {
		return netip.AddrPort{}, errNoAddress
	}
	ip, err := settings.ParseAddress(address)
	if err != nil {
		return netip.AddrPort{}, err
	}
	p, err := settings.ParsePort(port)
	return netip.AddrPortFrom(ip, p), err
}

// begin starts an action unless one is running. The caller must finish it.
func (a *app) begin(s state) (context.Context, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state != stopped || a.quitting {
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.state, a.note, a.cancel, a.done = s, "", cancel, make(chan struct{})
	a.showLocked()
	return ctx, true
}

func (a *app) finish(note string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancel()
	close(a.done)
	a.state, a.note = stopped, note
	a.showLocked()
}

func (a *app) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
}

func (a *app) stopLocked() {
	if a.state != stopped && a.state != stopping && !a.prompted {
		a.state, a.note = stopping, ""
		a.cancel()
		a.showLocked()
	}
}

// quit runs when the user closes the window or quits the app.
func (a *app) quit(address, port string) {
	a.mu.Lock()
	switch {
	case a.quitting:
		a.mu.Unlock() // an earlier request will be answered
		return
	case a.prompted:
		a.note = "Answer the password prompt first, then quit."
		a.showLocked()
		a.mu.Unlock()
		a.ui.Quit(false)
		return
	}
	a.quitting = true
	streaming := a.state == connected
	a.mu.Unlock()

	if streaming && !a.ui.Ask(context.Background(), question{
		Title: "Quit FreeAir?",
		Text:  "A PC is connected. Quitting ends the stream.",
		Yes:   "Quit", No: "Cancel",
	}) {
		a.mu.Lock()
		a.quitting = false
		a.mu.Unlock()
		a.ui.Quit(false)
		return
	}

	a.mu.Lock()
	a.saveLocked(address, port)
	running, done := a.state != stopped, a.done
	a.stopLocked()
	a.mu.Unlock()
	if running {
		select {
		case <-done:
		case <-time.After(quitLimit): // the exit ends whatever is stuck
		}
	}
	a.ui.Quit(true)
}

// saveLocked remembers the fields that are valid. Failing to save them must not
// stop the user.
func (a *app) saveLocked(address, port string) {
	if _, err := settings.ParseAddress(address); err == nil {
		a.saved.Address = address
	}
	if p, err := settings.ParsePort(port); err == nil {
		a.saved.Port = int(p)
	}
	if a.path != "" {
		_ = settings.Save(a.path, a.saved)
	}
}

func (a *app) showLocked() {
	idle := a.state == stopped
	v := view{Action: "Stop", ActionOn: a.state != stopping && !a.prompted, Idle: idle, Status: a.statusLocked()}
	switch a.state {
	case stopped:
		v.Action = "Start"
	case pairingPC, changing:
		v.Action = "Cancel"
	}
	switch {
	case a.standInErr != nil:
		v.StandInNote = "The saved setting could not be read."
	case a.standIn.Kind == standin.Unknown:
		v.StandInNote = "FreeAir does not know the saved values and will not change them: " + a.standIn.Values
	case a.standIn.Kind == standin.Half:
		v.StandInNote, v.Undo = "Half changed: "+a.standIn.Values, true
	default:
		v.StandIn, v.StandInOn = a.standIn.Kind, idle
	}
	a.ui.Show(v)
}

func (a *app) statusLocked() string {
	var text string
	switch a.state {
	case stopped:
		if a.note != "" {
			return a.note
		}
		return "Stopped."
	case starting:
		text = "Starting…"
	case waiting:
		text = "Waiting for the PC to connect."
	case connected:
		text = "PC connected, " + a.picture + "."
	case stopping:
		text = "Stopping…"
	case pairingPC:
		text = "Pairing. Choose Pair on the PC within 60 seconds."
	case changing:
		text = "Changing the stand-in display…"
	}
	if a.note != "" {
		return a.note + " " + text
	}
	return text
}

func pictureName(width, height int) string {
	switch [2]int{width, height} {
	case [2]int{2560, 1440}:
		return "1440p"
	case [2]int{1920, 1080}:
		return "1080p"
	}
	return fmt.Sprintf("%d × %d", width, height)
}

func standInName(k standin.Kind) string {
	if k == standin.QHD {
		return "1440p"
	}
	return "the macOS default"
}
