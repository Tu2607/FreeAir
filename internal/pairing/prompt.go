// Package pairing asks the local user to approve a device during enrollment.
package pairing

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"freeair/internal/transport"
)

const (
	maxName   = 64   // characters of the candidate's name that are shown
	maxAnswer = 1024 // bytes read while looking for the end of the answer
)

// Prompt returns the terminal approval prompt. Only y or yes approves. Any
// other answer, end of input or cancellation rejects. Anything typed on a
// terminal before the candidate is shown is discarded. If ctx ends first, one
// goroutine keeps waiting for a line from in.
func Prompt(in io.Reader, out io.Writer, verbose bool) transport.Prompt {
	return func(ctx context.Context, c transport.Candidate) (bool, error) {
		if _, err := io.WriteString(out, describe(c, verbose)); err != nil {
			return false, err
		}
		if f, ok := in.(*os.File); ok {
			if err := discardTyped(f.Fd()); err != nil {
				return false, fmt.Errorf("discard earlier input: %w", err)
			}
		}
		type line struct {
			text string
			err  error
		}
		answer := make(chan line, 1)
		go func() {
			text, err := bufio.NewReader(io.LimitReader(in, maxAnswer)).ReadString('\n')
			answer <- line{text, err}
		}()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case l := <-answer:
			if errors.Is(l.err, io.EOF) {
				return false, nil
			}
			if l.err != nil {
				return false, fmt.Errorf("read approval: %w", l.err)
			}
			text := strings.ToLower(strings.TrimSpace(l.text))
			return text == "y" || text == "yes", nil
		}
	}
}

// Printable keeps text that may come from an unauthenticated peer, such as a
// QUIC close reason, from controlling the terminal.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
}

// quoteName shortens and quotes a name that the peer chose, which keeps control
// characters and fake lines out of the prompt.
func quoteName(s string) string {
	name, more := []rune(s), ""
	if len(name) > maxName {
		name, more = name[:maxName], "..."
	}
	return strconv.Quote(string(name)) + more
}

// Details describes a candidate for the approval dialog of a desktop app. local
// and peer say which device each fingerprint belongs to, such as "This Mac".
func Details(c transport.Candidate, local, peer string) string {
	name := "not given"
	if c.Name != "" {
		name = quoteName(c.Name) + " (chosen by the device, not verified)"
	}
	return fmt.Sprintf("Name: %s\nAddress: %v\n\n%s:\n%s\n\n%s:\n%s\n\n"+
		"Both screens show these two fingerprints. Choose Yes only if they match.",
		name, c.Address, local, c.LocalFingerprint, peer, c.Fingerprint)
}

func describe(c transport.Candidate, verbose bool) string {
	var b strings.Builder
	b.WriteString("\nDevice asking to pair:\n")
	if c.Name != "" {
		fmt.Fprintf(&b, "  Name:    %s (chosen by the device, not verified)\n", quoteName(c.Name))
	}
	fmt.Fprintf(&b, "  Address: %v\n", c.Address)
	if verbose {
		fmt.Fprintf(&b, "Local fingerprint (SHA-256 SPKI): %s\n", c.LocalFingerprint)
		fmt.Fprintf(&b, "Peer fingerprint  (SHA-256 SPKI): %s\n", c.Fingerprint)
	} else {
		b.WriteString("Run both devices with --verbose to compare full fingerprints before approving.\n")
	}
	b.WriteString("Approve this device? [y/N]: ")
	return b.String()
}
