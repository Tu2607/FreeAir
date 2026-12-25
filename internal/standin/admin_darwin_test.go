//go:build cgo

package standin

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// These tests never start the command that asks for the password.
func TestAdminCommand(t *testing.T) {
	t.Setenv("FREEAIR_MARKER", "visible")
	for _, command := range []string{setQHD, setDefault} {
		if strings.ContainsAny(command, "\"\\\n") {
			t.Errorf("%q would need escaping", command)
		}
		cmd := adminCommand(command)
		want := []string{"/usr/bin/osascript", "-e", `do shell script "` + command +
			`" with prompt "FreeAir wants to change the stand-in display setting." with administrator privileges`}
		if cmd.Path != want[0] || !slices.Equal(cmd.Args, want) {
			t.Errorf("runs %q %q, want %q", cmd.Path, cmd.Args, want)
		}
		if env := cmd.Environ(); len(env) != 0 {
			t.Errorf("passes on the environment %q", env)
		}
	}
}

func TestAdminResult(t *testing.T) {
	// The real osascript prints these errors, without asking for any rights.
	run := func(script string) error {
		output, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput()
		return adminResult(string(output), err)
	}
	if err := run(`do shell script "/usr/bin/true"`); err != nil {
		t.Error(err)
	}
	if err := run("error number -128"); err != ErrCancelled {
		t.Errorf("a cancelled prompt gives %v", err)
	}
	if err := run(`do shell script "echo denied >&2; exit 3"`); err == nil || err.Error() != "denied (3)" {
		t.Errorf("a failed command gives %v", err)
	}
	broken := errors.New("cannot start")
	if err := adminResult("", broken); err != broken {
		t.Errorf("got %v", err)
	}
}
