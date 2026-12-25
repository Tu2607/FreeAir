package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"

	"freeair/internal/pairing"
	"freeair/internal/transport"
	"freeair/internal/viewer"
	"github.com/quic-go/quic-go"
)

// noProtocol is the TLS alert from a peer that is in the other mode: pairing
// while this PC connects, or streaming while it pairs.
const noProtocol = 0x100 + 120

// command matches flags and program names, which belong to the command line.
var command = regexp.MustCompile(`(^|[^\pL\pN])--?\pL|freeair-(host|client)`)

// maxDetails is the number of characters shown of an unexpected error.
const maxDetails = 200

// failure adds the cause of an unexpected error to a sentence. Part of it can
// come from the other device.
func failure(sentence string, err error) string {
	cause := strings.Join(strings.Fields(pairing.Printable(err.Error())), " ")
	if cause == "" || command.MatchString(cause) {
		return sentence
	}
	if text := []rune(cause); len(text) > maxDetails {
		cause = string(text[:maxDetails]) + "…"
	}
	return sentence + " Details: " + cause
}

func storageMessage(err error) string {
	return failure("FreeAir cannot use its folder for settings and pairing. If the FreeAir folder in %AppData% "+
		"belongs to an older program, move or delete it.", err)
}

func missingFileMessage(name string) string {
	return fmt.Sprintf("%s is missing from the folder of FreeAir. Extract the whole zip file and start FreeAir from there.", name)
}

// sessionMessage says why a session ended and what to do about it. shown means
// that the stream window had already appeared.
func sessionMessage(err error, shown bool) string {
	var fatal *transport.FatalError
	var closed *quic.ApplicationError
	switch {
	case errors.Is(err, errIdentity):
		return identityMessage(err)
	case errors.As(err, &fatal):
		return failure("The picture could not be shown.", err)
	case errors.Is(err, transport.ErrHostBusy):
		return "The Mac is busy with another session. It may still be ending the last one. Try again in about 10 seconds."
	case errors.Is(err, transport.ErrUntrustedPeer):
		return "This PC and the Mac are not paired with each other any more. Choose Pair on the Mac, then here."
	case wrongMode(err):
		return "The Mac is in pairing mode. Wait until pairing has ended there, choose Start on the Mac and connect again."
	case errors.As(err, &closed) && closed.Remote, errors.Is(err, viewer.ErrEnded):
		return "The Mac ended the session. If this was not expected, FreeAir on the Mac shows the reason."
	case noContact(err) && shown:
		return "Lost contact with the Mac. Check the network, then connect again."
	case noContact(err):
		return "Cannot reach the Mac. Check that the address and port are the same as in FreeAir on the Mac, and that Start was chosen there."
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "The Mac answered but did not send a picture in time. Check FreeAir on the Mac, then connect again."
	}
	return failure("The session failed.", err)
}

// pairMessage says why pairing failed and what to do about it.
func pairMessage(err error) string {
	switch {
	case errors.Is(err, errIdentity):
		return identityMessage(err)
	case errors.Is(err, transport.ErrApprovalRejected):
		return "The Mac was not approved. Nothing was saved."
	case errors.Is(err, transport.ErrKeyReplacement):
		return "This PC is already paired with another Mac. Choose Pair again to forget that Mac first."
	case errors.Is(err, context.Canceled), errors.Is(err, viewer.ErrUserQuit):
		return "Pairing was cancelled. Nothing was saved."
	case errors.Is(err, context.DeadlineExceeded):
		return "Pairing timed out after 60 seconds. Nothing was saved."
	case wrongMode(err):
		return "The Mac is not in pairing mode. Choose Stop and then Pair on the Mac, then Pair here. Nothing was saved."
	case noContact(err):
		return "Cannot reach the Mac. Choose Pair on the Mac first, and check that the address and port are the same there. Nothing was saved."
	}
	return failure("Pairing failed. Nothing was saved.", err)
}

func identityMessage(err error) string {
	return failure("FreeAir cannot use the key that identifies this PC.", err)
}

func wrongMode(err error) bool {
	var refused *quic.TransportError
	return errors.As(err, &refused) && refused.Remote && refused.ErrorCode == noProtocol
}

// noContact covers a silent peer and errors of the local network. A closed port
// is silent too, because the socket is not connected to the Mac's address.
// quic-go reports a failed send as an internal error of its own.
func noContact(err error) bool {
	var internal *quic.TransportError
	if errors.As(err, &internal) && !internal.Remote && internal.ErrorCode == quic.InternalError {
		return true
	}
	var idle *quic.IdleTimeoutError
	var handshake *quic.HandshakeTimeoutError
	var reset *quic.StatelessResetError // the Mac forgot the connection
	var network *net.OpError
	return errors.As(err, &idle) || errors.As(err, &handshake) || errors.As(err, &reset) || errors.As(err, &network)
}
