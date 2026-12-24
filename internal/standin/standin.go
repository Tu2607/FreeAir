// Package standin manages the optional macOS stand-in display setting.
package standin

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

const domain = "/Library/Preferences/com.apple.windowserver.displays"
const wide, high = "DefaultVFBWide", "DefaultVFBHigh"

// Only plist integers are represented by bare decimal numbers.
type settings struct{ width, height string }

var defaults = settings{"absent", "absent"}
var qhd = settings{"2560", "1440"}

func (s settings) String() string {
	switch s {
	case defaults:
		return "macOS default (both keys absent)"
	case qhd:
		return "2560 × 1440"
	}
	return fmt.Sprintf("%s=%s, %s=%s", wide, s.width, high, s.height)
}

type system struct {
	root    bool
	read    func() (settings, error)
	display func() (name, resolution, active string)
	execute func(string, ...string) error
}

// Run handles one standalone host command. sudo controls its own terminal prompt.
func Run(action string, in io.Reader, out io.Writer) error {
	return (system{os.Geteuid() == 0, readSettings, currentDisplay, func(path string, args ...string) error {
		cmd := exec.Command(path, args...)
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}}).run(action, in, out)
}

func (sys system) run(action string, in io.Reader, out io.Writer) error {
	if sys.root {
		return errors.New("run freeair-host normally, without sudo or root privileges")
	}
	before, err := sys.read()
	if action == "status" {
		saved := before.String()
		if err != nil {
			saved = "unknown"
		}
		name, resolution, active := sys.display()
		fmt.Fprintf(out, "Stand-in display configuration\n\nSaved resolution:    %s\nCurrent display:     %s\nCurrent resolution:  %s\nScope:               System-wide\nStand-in active:     %s\n", saved, name, resolution, active)
		return err
	}
	if err != nil {
		return err
	}
	var target settings
	switch action {
	case "1440p":
		target = qhd
	case "reset":
		target = defaults
	default:
		return errors.New("expected status, 1440p or reset")
	}
	if before != defaults && before != qhd {
		return fmt.Errorf("refusing to change unrecognized settings: %s", before)
	}
	if before == target {
		fmt.Fprintf(out, "Saved resolution is already %s.\n", before)
		return nil
	}

	if _, err := fmt.Fprintf(out, "Change saved resolution from %s to %s?\nThis undocumented setting affects every user and may stop working after a macOS update.\nContinue? [y/N] ", before, target); err != nil {
		return err
	}
	answer, err := bufio.NewReader(in).ReadSlice('\n')
	if err != nil {
		return errors.New("confirmation required, nothing changed")
	}
	switch strings.ToLower(strings.TrimSpace(string(answer))) {
	case "yes", "y":
	default:
		return errors.New("cancelled, nothing changed")
	}
	if err := sys.verify(before); err != nil {
		return err
	}
	if err := sys.apply(target, wide); err != nil {
		return err
	}
	partial := settings{target.width, before.height}
	recovery := func(err error) error {
		return fmt.Errorf("%w\nCheck freeair-host --stand-in-resolution status. Only if it shows %s, restore the previous width with:\n%s", err, partial, strings.Join(command(before, wide), " "))
	}
	if err := sys.verify(partial); err != nil {
		return recovery(err)
	}
	if err := sys.apply(target, high); err != nil {
		// Only undo our own known partial change. Another writer may have intervened.
		if check := sys.verify(partial); check != nil {
			return recovery(errors.Join(err, check))
		}
		undo := sys.apply(before, wide)
		if check := sys.verify(before); check != nil {
			return recovery(fmt.Errorf("rollback failed: %w", errors.Join(err, undo, check)))
		}
		return fmt.Errorf("%w (previous settings restored)", err)
	}
	if err := sys.verify(target); err != nil {
		return recovery(err)
	}
	fmt.Fprintf(out, "Saved resolution: %s. Restart the Mac to apply the change.\n", target)
	return nil
}

func (sys system) verify(want settings) error {
	got, err := sys.read()
	if err != nil {
		return fmt.Errorf("saved settings unknown: %w", err)
	}
	if got != want {
		return fmt.Errorf("expected %s, found %s", want, got)
	}
	return nil
}

func command(target settings, key string) []string {
	if target == defaults {
		return []string{"/usr/bin/sudo", "/usr/bin/defaults", "delete", domain, key}
	}
	value := qhd.width
	if key == high {
		value = qhd.height
	}
	return []string{"/usr/bin/sudo", "/usr/bin/defaults", "write", domain, key, "-int", value}
}

func (sys system) apply(target settings, key string) error {
	args := command(target, key)
	if err := sys.execute(args[0], args[1:]...); err != nil {
		return fmt.Errorf("changing %s: %w", key, err)
	}
	return nil
}
