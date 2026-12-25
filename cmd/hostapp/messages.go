package main

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"syscall"

	"freeair/internal/capture"
	"freeair/internal/hosting"
	"freeair/internal/pairing"
	"freeair/internal/standin"
	"freeair/internal/transport"
	"github.com/quic-go/quic-go"
)

var errNoAddress = errors.New("This Mac has no address on a private network. Connect it to your network first.")

// storageError means that FreeAir's folder cannot be used.
type storageError struct{ err error }

func (e *storageError) Error() string { return e.err.Error() }
func (e *storageError) Unwrap() error { return e.err }

// message tells the user how hosting or a session ended and what to do. The
// command-line host has its own wording, because it can name its options.
func message(err error) string {
	var storage *storageError
	var identity *hosting.IdentityError
	var stillThere *hosting.DisplayConnectedError
	var closed *quic.ApplicationError
	var idle *quic.IdleTimeoutError
	var network net.Error
	switch {
	case err == nil:
		return "The PC disconnected."
	case errors.As(err, &storage):
		return "FreeAir cannot use its folder in Application Support: " + cause(err)
	case errors.Is(err, hosting.ErrNotPaired):
		return "No PC is paired yet. Choose Pair here and on the PC."
	case errors.Is(err, capture.ErrNoPermission):
		return "FreeAir is not allowed to record the screen. Open System Settings > Privacy & Security > " +
			"Screen & System Audio Recording, turn on FreeAir, then reopen it."
	case errors.As(err, &identity):
		return "FreeAir could not use its key in the Keychain, so nothing was changed. " +
			"Try again and allow the access when macOS asks. Cause: " + cause(err)
	case errors.Is(err, capture.ErrAboveLimit):
		return "The display is larger than 2560 × 1440 pixels. Choose a lower resolution in System Settings > Displays."
	case errors.Is(err, capture.ErrNoMainDisplay):
		return "No display was found. Connect a monitor, then try again."
	case errors.Is(err, hosting.ErrLocked):
		return "The display was disconnected while this Mac was locked. Unlock it, then connect again from the PC."
	case errors.Is(err, hosting.ErrNoReplacement), errors.Is(err, capture.ErrDisplayLost):
		return "The display was disconnected and no other one took over. Check the monitor, then connect again from the PC."
	case errors.As(err, &stillThere):
		return "macOS stopped recording the display. Connect again from the PC."
	case errors.Is(err, syscall.EADDRINUSE):
		return "Another program on this Mac already uses this port. Choose another port here and on the PC."
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return "This Mac no longer has this address. Choose another one from the list."
	case errors.Is(err, transport.ErrCleanupPending):
		return "The session ended, but macOS is still stopping the recording. The PC can connect again in a moment."
	case errors.Is(err, transport.ErrUntrustedPeer):
		return "The PC is no longer paired. Choose Stop, then pair again."
	case errors.Is(err, transport.ErrKeyReplacement):
		return "Another device is already paired, so nothing was changed. Choose Pair again to forget it first."
	case errors.Is(err, transport.ErrApprovalRejected):
		return "The device was not approved. Nothing was saved."
	case errors.As(err, &closed) && closed.Remote && closed.ErrorCode == 2:
		return "The PC could not show the picture. FreeAir on the PC says why."
	case errors.As(err, &closed) && closed.Remote:
		return "The PC disconnected."
	case errors.As(err, &idle):
		return "Lost contact with the PC. Connect again from the PC."
	case errors.As(err, &network) && network.Timeout():
		return "The session took too long to answer and ended. Connect again from the PC."
	}
	return "Something went wrong. Cause: " + cause(err)
}

func pairMessage(err error) string {
	switch {
	case err == nil:
		return "Paired on this Mac. Approve on the PC too, then choose Start."
	case errors.Is(err, context.Canceled):
		return "Pairing was cancelled. Nothing was saved."
	case errors.Is(err, context.DeadlineExceeded):
		return "Pairing timed out after 60 seconds. Nothing was saved."
	}
	return message(err)
}

func standInMessage(target standin.Kind, err error) string {
	switch {
	case err == nil:
		return "The stand-in display is set to " + standInName(target) +
			". Keep the monitor connected and restart this Mac before you switch HDMI."
	case errors.Is(err, standin.ErrCancelled):
		return "The password prompt was cancelled. Nothing was changed."
	case errors.Is(err, standin.ErrUnknown):
		return "FreeAir does not know the saved values, so it changed nothing."
	case errors.Is(err, standin.ErrHalf):
		return "Only half of the change was saved. Choose Undo to go back."
	}
	return "The stand-in display could not be changed. Cause: " + cause(err)
}

var (
	command = regexp.MustCompile(`(^|\W)--?[a-z]|freeair-|/usr/bin/`)
	prefix  = regexp.MustCompile(`^(capture|credstore|transport): `)
)

// cause cleans the text of an error. Some errors give advice for the command
// line after a semicolon, which would not help here.
func cause(err error) string {
	parts := strings.Split(pairing.Printable(err.Error()), "; ")
	text := ""
	for _, part := range parts {
		if command.MatchString(part) {
			break
		}
		if text != "" {
			text += "; "
		}
		text += part
	}
	if text == "" {
		return "unknown."
	}
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return strings.TrimSuffix(prefix.ReplaceAllString(text, ""), ".") + "."
}
