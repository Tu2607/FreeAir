package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"freeair/internal/transport"
)

const hostFlag = "--host=192.168.1.10:9000"

func TestDefaults(t *testing.T) {
	o, err := parseOptions([]string{hostFlag}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := options{addr: o.addr, bufferFrames: 1, integerScale: true, titleStats: true, fps: 60, bitrate: 100}
	if o != want || o.addr.String() != "192.168.1.10:9000" {
		t.Fatalf("got %+v", o)
	}
}

func TestFlagValidation(t *testing.T) {
	valid := [][]string{
		{"--forget"},
		{"--forget", "--verbose"},
		{hostFlag, "--pair"},
		{hostFlag, "--pair", "--verbose"},
		{hostFlag, "--verbose"},
		{"--host=[fd00::1]:9000"},
		{hostFlag, "--buffer-frames=0", "--fps=1", "--bitrate=1"},
		{hostFlag, "--buffer-frames=2", "--fps=60", "--bitrate=200"},
		{hostFlag, "--fullscreen", "--integer-scale=false", "--title-stats=false"},
	}
	for _, args := range valid {
		if _, err := parseOptions(args, io.Discard); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}

	invalid := [][]string{
		{},
		{"--pair"},
		{"--forget", "--pair"},
		{"--forget", hostFlag},
		{"--forget", "--host="},
		{hostFlag, "extra"},
		{"--host=192.168.1.10"},
		{"--host=example.local:9000"},
		{"--host=8.8.8.8:9000"},
		{"--host=127.0.0.1:9000"},
		{"--host=192.168.1.10:0"},
		{hostFlag, "--buffer-frames=-1"},
		{hostFlag, "--buffer-frames=3"},
		{hostFlag, "--fps=0"},
		{hostFlag, "--fps=61"},
		{hostFlag, "--bitrate=0"},
		{hostFlag, "--bitrate=201"},
		{hostFlag, "--unknown"},
	}
	// Streaming flags are rejected in other modes even at their defaults.
	for _, f := range []string{"--buffer-frames=1", "--fullscreen=false",
		"--integer-scale=true", "--title-stats=true", "--fps=60", "--bitrate=100"} {
		invalid = append(invalid, []string{hostFlag, "--pair", f}, []string{"--forget", f})
	}
	for _, args := range invalid {
		if _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
}

func TestExplain(t *testing.T) {
	dial := errors.New("dial failed")
	for _, test := range []struct {
		err  error
		hint string
	}{
		{dial, "dial failed"},
		{transport.ErrHostBusy, "try again in about 10 seconds"},
		{transport.ErrUntrustedPeer, "--forget"},
	} {
		if err := explain(test.err); !errors.Is(err, test.err) || !strings.Contains(err.Error(), test.hint) {
			t.Errorf("%v: got %v", test.err, err)
		}
	}
	if err := explain(nil); err != nil {
		t.Error(err)
	}
}
