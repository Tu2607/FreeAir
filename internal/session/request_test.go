package session

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func reader(s string) *bufio.Reader {
	return bufio.NewReaderSize(strings.NewReader(s), ReaderSize)
}

func TestReadRequestPipelined(t *testing.T) {
	r := reader("POST /pair-verify RTSP/1.0\r\nCSeq: 3\r\nContent-Length: 4\r\nX-Apple-HKP: 3\r\n\r\nabcdGET /info RTSP/1.0\r\nCSeq: 4\r\n\r\n")
	req, err := ReadRequest(r)
	if err != nil || req.Method != "POST" || req.Path != "/pair-verify" || req.Proto != "RTSP/1.0" || string(req.Body) != "abcd" || req.Header.Get("X-Apple-Hkp") != "3" {
		t.Fatal(req, err)
	}
	req, err = ReadRequest(r)
	if err != nil || req.Method != "GET" || req.Path != "/info" || req.Body != nil || req.Header.Get("CSeq") != "4" {
		t.Fatal(req, err)
	}
	if _, err := ReadRequest(r); err != io.EOF {
		t.Fatal(err)
	}
}

func TestReadRequestRejects(t *testing.T) {
	long := strings.Repeat("a", ReaderSize)
	many := strings.Repeat("X-A: 1\r\n", maxHeaderLines+1)
	big := strings.Repeat("X-Long: "+strings.Repeat("b", 1000)+"\r\n", 9)
	for name, in := range map[string]string{
		"bad line":        "GET /info\r\n\r\n",
		"bad proto":       "GET /info SPDY/3\r\n\r\n",
		"relative path":   "GET info RTSP/1.0\r\n\r\n",
		"bad method":      "G(T /info RTSP/1.0\r\n\r\n",
		"long line":       "GET /" + long + " RTSP/1.0\r\n\r\n",
		"many headers":    "GET /info RTSP/1.0\r\n" + many + "\r\n",
		"header budget":   "GET /info RTSP/1.0\r\n" + big + "\r\n",
		"bad header":      "GET /info RTSP/1.0\r\nNoColon\r\n\r\n",
		"negative length": "POST /x RTSP/1.0\r\nContent-Length: -1\r\n\r\n",
		"two lengths":     "POST /x RTSP/1.0\r\nContent-Length: 1\r\nContent-Length: 1\r\n\r\na",
		"huge body":       "POST /x RTSP/1.0\r\nContent-Length: 65537\r\n\r\n",
		"chunked":         "POST /x RTSP/1.0\r\nTransfer-Encoding: chunked\r\n\r\n",
		"short body":      "POST /x RTSP/1.0\r\nContent-Length: 5\r\n\r\nab",
		"truncated":       "GET /info RTSP/1.0\r\nCSeq: 1\r\n",
	} {
		if req, err := ReadRequest(reader(in)); err == nil {
			t.Errorf("%s: accepted %+v", name, req)
		}
	}
	if _, err := ReadRequest(reader("POST /x RTSP/1.0\r\nContent-Length: 65537\r\n\r\n")); !errors.Is(err, errTooLarge) {
		t.Error(err)
	}
}

func TestWriteResponse(t *testing.T) {
	req, _ := ReadRequest(reader("GET /info HTTP/1.1\r\nCSeq: 12\r\n\r\n"))
	var b bytes.Buffer
	WriteResponse(&b, req, 200, "OK", "application/octet-stream", []byte{1, 2})
	if b.String() != "HTTP/1.1 200 OK\r\nCSeq: 12\r\nContent-Type: application/octet-stream\r\nServer: FreeAir\r\nContent-Length: 2\r\n\r\n\x01\x02" {
		t.Errorf("%q", b.String())
	}
	req.Header.Set("CSeq", "1\r\nX-Injected: 1")
	b.Reset()
	WriteResponse(&b, req, 501, "Not Implemented", "", nil)
	if strings.Contains(b.String(), "Injected") || strings.Contains(b.String(), "Content-Type") {
		t.Errorf("%q", b.String())
	}
}

func TestBodyShape(t *testing.T) {
	for in, want := range map[string]string{"": "empty", "bplist00xyz": "binary plist", "\x06\x05ab": "not TLV8", "\x06": "not TLV8", "\x06\x00": "TLV8 items: type 6 (0 bytes)", "\x06\x01\x02": "TLV8 items: type 6 = 0x02"} {
		if got := bodyShape([]byte(in)); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

func FuzzReadRequest(f *testing.F) {
	f.Add([]byte("POST /pair-verify RTSP/1.0\r\nCSeq: 3\r\nContent-Length: 2\r\n\r\nab"))
	f.Add([]byte("GET /info RTSP/1.0\r\n\r\n"))
	f.Fuzz(func(t *testing.T, in []byte) {
		r := bufio.NewReaderSize(bytes.NewReader(in), ReaderSize)
		for range 4 {
			req, err := ReadRequest(r)
			if err != nil {
				return
			}
			if len(req.Body) > maxBodyBytes {
				t.Fatal("body over limit")
			}
			describe(time.Time{}, &net.TCPAddr{}, req, 501, false)
			bodyShape(req.Body)
		}
	})
}
