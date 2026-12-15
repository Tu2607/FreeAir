package session

import (
	"bytes"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

// Header values that are safe and useful to print. Other headers are listed by name only.
var shownHeaders = []string{"Content-Type", "Content-Length", "Cseq", "User-Agent", "X-Apple-Hkp", "X-Apple-Supportedpinlengths", "X-Apple-Protocolversion", "Connection"}

func describe(at time.Time, from net.Addr, req *Request, code int, encrypted bool) string {
	var b strings.Builder
	channel := ""
	if encrypted {
		channel = " (encrypted)"
	}
	fmt.Fprintf(&b, "%s request from %s%s: %s %s %s -> %d\n", at.Format(time.TimeOnly), from, channel, req.Method, req.Path, req.Proto, code)
	names := make([]string, 0, len(req.Header))
	for name := range req.Header {
		names = append(names, name)
	}
	slices.Sort(names)
	fmt.Fprintf(&b, "  headers: %s\n", strings.Join(names, ", "))
	for _, name := range shownHeaders {
		if v := req.Header.Get(name); v != "" {
			if len(v) > 80 {
				v = v[:80] + "..."
			}
			fmt.Fprintf(&b, "  %s: %s\n", name, v)
		}
	}
	fmt.Fprintf(&b, "  body: %d bytes, %s\n", len(req.Body), bodyShape(req.Body))
	return b.String()
}

// bodyShape names the body format. For TLV8 it lists item types and lengths,
// plus the value of one-byte items.
func bodyShape(body []byte) string {
	if len(body) == 0 {
		return "empty"
	}
	if bytes.HasPrefix(body, []byte("bplist00")) {
		return "binary plist"
	}
	var items []string
	for i := 0; i < len(body); {
		if len(body)-i < 2 || len(body)-i-2 < int(body[i+1]) {
			return "not TLV8"
		}
		if body[i+1] == 1 {
			// One-byte items are Method, State, Error or Flags codes, not secrets.
			items = append(items, fmt.Sprintf("type %d = 0x%02x", body[i], body[i+2]))
		} else {
			items = append(items, fmt.Sprintf("type %d (%d bytes)", body[i], body[i+1]))
		}
		i += 2 + int(body[i+1])
	}
	return "TLV8 items: " + strings.Join(items, ", ")
}
