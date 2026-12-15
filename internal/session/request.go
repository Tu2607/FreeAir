// Package session handles AirPlay connections on the receiver's TCP endpoint.
package session

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
)

const (
	maxHeaderBytes = 8 << 10
	maxHeaderLines = 64
	maxBodyBytes   = 64 << 10
	// ReaderSize is the per-connection buffer size. It also bounds one header line.
	ReaderSize = 4 << 10
)

// Request is one RTSP/1.0 or HTTP/1.x style request.
type Request struct {
	Method, Path, Proto string
	Header              textproto.MIMEHeader
	Body                []byte
}

var errTooLarge = errors.New("request exceeds size limit")

// ReadRequest reads one request from a connection's reader, created with
// bufio.NewReaderSize(conn, ReaderSize). Oversized input is rejected before
// it is buffered or allocated. Bytes after the request stay in r.
func ReadRequest(r *bufio.Reader) (*Request, error) {
	budget := maxHeaderBytes
	readLine := func() (string, error) {
		line, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return "", errTooLarge
		}
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return "", err
		}
		if budget -= len(line); budget < 0 {
			return "", errTooLarge
		}
		return string(bytes.TrimRight(line, "\r\n")), nil
	}
	line, err := readLine()
	if err != nil {
		return nil, err
	}
	parts := strings.Split(line, " ")
	if len(parts) != 3 || !validToken(parts[0]) || !strings.HasPrefix(parts[1], "/") || !validProto(parts[2]) {
		return nil, errors.New("malformed request line")
	}
	req := &Request{Method: parts[0], Path: parts[1], Proto: parts[2], Header: textproto.MIMEHeader{}}
	for lines := 0; ; lines++ {
		line, err := readLine()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if line == "" {
			break
		}
		if lines == maxHeaderLines {
			return nil, errTooLarge
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || !validToken(name) {
			return nil, errors.New("malformed header")
		}
		req.Header.Add(textproto.CanonicalMIMEHeaderKey(name), strings.TrimSpace(value))
	}
	if req.Header.Get("Transfer-Encoding") != "" {
		return nil, errors.New("unsupported Transfer-Encoding")
	}
	if lengths := req.Header.Values("Content-Length"); len(lengths) > 0 {
		n, err := strconv.Atoi(lengths[0])
		if len(lengths) != 1 || err != nil || n < 0 {
			return nil, errors.New("invalid Content-Length")
		}
		if n > maxBodyBytes {
			return nil, errTooLarge
		}
		req.Body = make([]byte, n)
		if _, err := io.ReadFull(r, req.Body); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func validToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`()<>@,;:\"/[]?={}`, c) >= 0 {
			return false
		}
	}
	return true
}

func validProto(p string) bool {
	return p == "RTSP/1.0" || p == "HTTP/1.1" || p == "HTTP/1.0"
}

// WriteResponse writes a response, echoing a valid CSeq. contentType is
// ignored when body is empty.
func WriteResponse(w io.Writer, req *Request, code int, reason, contentType string, body []byte) error {
	proto := "RTSP/1.0"
	if req != nil {
		proto = req.Proto
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %d %s\r\n", proto, code, reason)
	if req != nil {
		if cseq := req.Header.Get("CSeq"); validCSeq(cseq) {
			fmt.Fprintf(&b, "CSeq: %s\r\n", cseq)
		}
	}
	if len(body) > 0 {
		fmt.Fprintf(&b, "Content-Type: %s\r\n", contentType)
	}
	fmt.Fprintf(&b, "Server: FreeAir\r\nContent-Length: %d\r\n\r\n", len(body))
	_, err := w.Write(append([]byte(b.String()), body...))
	return err
}

func validCSeq(s string) bool {
	if s == "" || len(s) > 10 {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 32)
	return err == nil
}
