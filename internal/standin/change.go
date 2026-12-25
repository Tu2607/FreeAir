package standin

import (
	"errors"
	"fmt"
	"os"
)

// Kind says what the saved setting amounts to.
type Kind int

const (
	Unknown Kind = iota // values that FreeAir did not write, or an unreadable file
	Default             // macOS chooses the size
	QHD                 // 2560 × 1440
	Half                // one of the two keys, left by an interrupted change
)

// State is the saved setting. Values shows it as text.
type State struct {
	Kind   Kind
	Values string
}

// The app changes the setting with one of these two commands. Neither contains
// anything but constants. Both also finish or undo a half change. A key that is
// already absent makes its delete fail, so only the saved values decide whether
// a change worked.
const (
	setQHD = "/usr/bin/defaults write " + domain + " " + wide + " -int 2560 && " +
		"/usr/bin/defaults write " + domain + " " + high + " -int 1440"
	setDefault = "/usr/bin/defaults delete " + domain + " " + wide + "; " +
		"/usr/bin/defaults delete " + domain + " " + high
)

var (
	// ErrCancelled means that the user closed the password prompt and nothing
	// changed.
	ErrCancelled = errors.New("the password prompt was cancelled, nothing changed")
	// ErrUnknown means that the setting has values that FreeAir does not
	// recognize. It never overwrites them.
	ErrUnknown = errors.New("the saved values are not known to FreeAir")
	// ErrHalf means that only one of the two values changed.
	ErrHalf = errors.New("the setting is half changed")
)

// Read returns the saved setting. It needs no extra rights.
func Read() (State, error) { return read(readSettings) }

// Change saves Default or QHD and returns the setting as it is afterwards. macOS
// asks for an administrator password. Call it only after the user confirmed
// this change. It also undoes a half change.
func Change(target Kind) (State, error) {
	if os.Geteuid() == 0 {
		return State{}, errors.New("FreeAir must not run as administrator")
	}
	return change(target, readSettings, runAsAdmin)
}

func read(settings func() (settings, error)) (State, error) {
	s, err := settings()
	if err != nil {
		return State{}, err
	}
	return s.state(), nil
}

func (s settings) state() State {
	kind := Unknown
	switch {
	case s == defaults:
		kind = Default
	case s == qhd:
		kind = QHD
	case (s.width == defaults.width || s.width == qhd.width) && (s.height == defaults.height || s.height == qhd.height):
		kind = Half
	}
	return State{kind, fmt.Sprintf("%s=%s, %s=%s", wide, s.width, high, s.height)}
}

func change(target Kind, saved func() (settings, error), admin func(command string) error) (State, error) {
	var command string
	switch target {
	case QHD:
		command = setQHD
	case Default:
		command = setDefault
	default:
		return State{}, errors.New("the stand-in display can only be 1440p or the macOS default")
	}
	before, err := read(saved)
	switch {
	case err != nil:
		return before, err
	case before.Kind == Unknown:
		return before, ErrUnknown
	case before.Kind == target:
		return before, nil
	}

	failure := admin(command)
	after, err := read(saved)
	switch {
	case err != nil:
		return after, fmt.Errorf("the change could not be checked: %w", errors.Join(err, failure))
	case after.Kind == target:
		return after, nil
	case after == before && failure != nil:
		return after, failure
	case after == before:
		return after, errors.New("macOS did not save the change")
	case after.Kind == Half:
		return after, errors.Join(ErrHalf, failure)
	}
	return after, errors.Join(fmt.Errorf("the saved values are now %s", after.Values), failure)
}
