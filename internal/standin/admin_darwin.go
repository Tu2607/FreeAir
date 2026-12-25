//go:build cgo

package standin

import (
	"errors"
	"os/exec"
	"strings"
)

// runAsAdmin is the only code in FreeAir that may ask for administrator rights.
// Only Change calls it, with one of its two constant commands. It returns
// ErrCancelled if the user closes the password prompt.
func runAsAdmin(command string) error {
	output, err := adminCommand(command).CombinedOutput()
	return adminResult(string(output), err)
}

// adminCommand lets macOS ask for the password and run command as root. FreeAir
// never sees the password, and macOS asks again for every change. Quotes and
// backslashes in command are not supported.
func adminCommand(command string) *exec.Cmd {
	cmd := exec.Command("/usr/bin/osascript", "-e", `do shell script "`+command+
		`" with prompt "FreeAir wants to change the stand-in display setting." with administrator privileges`)
	cmd.Env = []string{} // the root shell would receive FreeAir's environment
	return cmd
}

// adminResult reads the error that osascript prints. Its text depends on the
// language, but its number does not.
func adminResult(output string, err error) error {
	if err == nil {
		return nil
	}
	output = strings.TrimSpace(output)
	if strings.HasSuffix(output, "(-128)") {
		return ErrCancelled
	}
	if _, reason, ok := strings.Cut(output, "execution error: "); ok {
		return errors.New(reason)
	}
	return err
}
