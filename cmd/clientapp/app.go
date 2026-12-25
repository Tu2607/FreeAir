package main

import (
	"context"
	"fmt"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"

	"freeair/internal/pairing"
	"freeair/internal/settings"
	"freeair/internal/transport"
	"freeair/internal/viewer"
)

// ui is the launcher window. Its methods can be called from any goroutine and
// only Ask waits.
type ui interface {
	SetBusy(busy bool) // locks the fields and turns Cancel on
	SetStatus(text string)
	Hide()
	Show() // brings a hidden launcher back to the front
	// Ask shows a question whose default is No. Closing the dialog and the end of
	// ctx also mean No.
	Ask(ctx context.Context, title, text string) bool
	Quit()
}

// form is what the launcher's fields contain.
type form struct {
	address    string
	port       string
	buffer     int
	bitrate    int // one of settings.Bitrates
	fullscreen bool
}

func newForm(s settings.Settings) form {
	return form{s.Address, fmt.Sprint(s.Port), s.BufferFrames, s.BitrateMbps, s.Fullscreen}
}

// parse checks the fields. The error is a sentence for the user.
func (f form) parse() (netip.AddrPort, error) {
	addr, err := settings.ParseAddress(f.address)
	if err != nil {
		return netip.AddrPort{}, err
	}
	port, err := settings.ParsePort(f.port)
	return netip.AddrPortFrom(addr, port), err
}

// merge puts the usable fields into s.
func (f form) merge(s settings.Settings) settings.Settings {
	if addr, err := settings.ParseAddress(f.address); err == nil {
		s.Address = addr.String()
	}
	if port, err := settings.ParsePort(f.port); err == nil {
		s.Port = int(port)
	}
	s.BufferFrames, s.BitrateMbps, s.Fullscreen = f.buffer, f.bitrate, f.fullscreen
	return s
}

// app makes the launcher's decisions. The window calls connect, pair, stop and
// close, which return at once.
type app struct {
	ui          ui
	openStore   func() (store, error)
	missingFile func() string // the first missing renderer file, or ""

	mu      sync.Mutex
	saved   settings.Settings
	cancel  context.CancelCauseFunc // stops the current work; nil while idle
	closing bool
}

// load returns the contents of the fields and the status line for a new launcher.
func (a *app) load() (form, string) {
	a.saved = settings.Defaults()
	s, err := a.openStore()
	if err != nil {
		return newForm(a.saved), storageMessage(err)
	}
	a.saved = settings.Load(s.SettingsPath())
	return newForm(a.saved), "Ready."
}

func (a *app) connect(f form) {
	addr, err := f.parse()
	if err != nil {
		a.ui.SetStatus(err.Error())
		return
	}
	a.start(f, fmt.Sprintf("Connecting to %s…", addr), func(ctx context.Context, cancel context.CancelCauseFunc, s store) string {
		if name := a.missingFile(); name != "" {
			return missingFileMessage(name)
		}
		paired, err := s.Paired()
		if err != nil {
			return failure("FreeAir cannot read its saved pairing.", err)
		}
		if !paired {
			return "This PC is not paired with a Mac yet. Choose Pair on the Mac, then here."
		}
		var shown atomic.Bool
		err = s.View(ctx, cancel, viewer.Options{
			Addr: addr, BufferFrames: f.buffer, BitrateMbps: f.bitrate, Fullscreen: f.fullscreen,
			Shown: func() {
				shown.Store(true)
				a.ui.Hide()
			},
		})
		switch {
		case err != nil:
			return sessionMessage(err, shown.Load())
		case shown.Load():
			return "Disconnected."
		}
		return "Cancelled."
	})
}

func (a *app) pair(f form) {
	addr, err := f.parse()
	if err != nil {
		a.ui.SetStatus(err.Error())
		return
	}
	a.start(f, "Pairing…", func(ctx context.Context, _ context.CancelCauseFunc, s store) string {
		paired, err := s.Paired()
		if err != nil {
			return failure("FreeAir cannot read its saved pairing.", err)
		}
		if paired {
			if !a.ui.Ask(ctx, "Forget the paired Mac?", "This PC is already paired with a Mac.\n\n"+
				"Pairing again removes the old pairing right away, even if the new pairing is not completed. Forget the old pairing?") {
				return "Nothing was changed."
			}
			if err := s.Forget(); err != nil {
				return failure("The old pairing could not be removed.", err)
			}
		}
		a.ui.SetStatus(fmt.Sprintf("Pairing with the Mac at %s. Pairing must be open there too. It closes after 60 seconds.", addr))
		err = s.Pair(ctx, addr, func(ctx context.Context, c transport.Candidate) (bool, error) {
			return a.ui.Ask(ctx, "Pair with this Mac?", pairing.Details(c, "This PC", "The Mac")), nil
		})
		if err == nil {
			return "Paired on this PC. Approve this PC on the Mac too. Then choose Start on the Mac and Connect here."
		}
		message := pairMessage(err)
		if paired {
			message += " The old pairing was removed, so this PC is not paired now."
		}
		return message
	})
}

// start saves the fields and runs work, unless something is already running.
// work returns the next status line.
func (a *app) start(f form, status string, work func(context.Context, context.CancelCauseFunc, store) string) {
	ctx, cancel := context.WithCancelCause(context.Background())
	a.mu.Lock()
	if a.cancel != nil || a.closing {
		a.mu.Unlock()
		cancel(nil)
		return
	}
	a.cancel = cancel
	a.saved = f.merge(a.saved)
	saved := a.saved
	a.mu.Unlock()

	a.ui.SetBusy(true)
	a.ui.SetStatus(status)
	go func() {
		defer cancel(nil)
		// A session makes this the thread of its window. The thread exits with
		// this goroutine, so nothing of the session is left on it.
		runtime.LockOSThread()
		var result string
		if s, err := a.openStore(); err != nil {
			result = storageMessage(err)
		} else {
			_ = settings.Save(s.SettingsPath(), saved) // not worth stopping for
			result = work(ctx, cancel, s)
		}

		a.mu.Lock()
		a.cancel = nil
		closing := a.closing
		a.mu.Unlock()
		if closing {
			a.ui.Quit()
			return
		}
		a.ui.SetStatus(result)
		a.ui.SetBusy(false)
		a.ui.Show()
	}()
}

// stop cancels the current work. Its result appears once it has ended.
func (a *app) stop() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		a.ui.SetStatus("Stopping…")
		cancel(viewer.ErrUserQuit)
	}
}

// close saves the fields and quits once the current work has ended. Closing a
// second time does not wait, in case that work is stuck.
func (a *app) close(f form) {
	a.mu.Lock()
	again, cancel := a.closing, a.cancel
	a.closing = true
	a.saved = f.merge(a.saved)
	saved := a.saved
	a.mu.Unlock()
	if s, err := a.openStore(); err == nil {
		_ = settings.Save(s.SettingsPath(), saved)
	}
	if cancel == nil || again {
		a.ui.Quit()
		return
	}
	a.ui.SetStatus("Closing…")
	cancel(viewer.ErrUserQuit)
}
