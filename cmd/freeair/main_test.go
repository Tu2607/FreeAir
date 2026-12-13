package main

import (
	"errors"
	"flag"
	"io"
	"testing"
)

func TestOptions(t *testing.T) {
	host := func() (string, error) { return "Gaming-PC", nil }
	o, e := parse(nil, io.Discard, host)
	if e != nil || o.name != "Gaming-PC" || o.port != 7000 || o.index != 0 {
		t.Fatal(o, e)
	}
	noHost := func() (string, error) { return "", errors.New("name unavailable") }
	o, e = parse([]string{"--name", "Living Room TV", "--interface", "7", "--port", "7500", "--verbose"}, io.Discard, noHost)
	if e != nil || o.name != "Living Room TV" || o.index != 7 || o.port != 7500 || !o.verbose {
		t.Fatal(o, e)
	}
	for _, args := range [][]string{{"--name", " "}, {"--port", "65536"}, {"--port", "0"}, {"--interface", "0"}, {"--interface", "-5"}, {"PC"}} {
		if _, e := parse(args, io.Discard, host); e == nil {
			t.Error(args)
		}
	}
	if _, e := parse(nil, io.Discard, noHost); e == nil {
		t.Error("missing hostname accepted")
	}
	if o, e := parse([]string{"--list-interfaces"}, io.Discard, noHost); e != nil || !o.list {
		t.Fatal(o, e)
	}
	if _, e := parse([]string{"--help"}, io.Discard, noHost); !errors.Is(e, flag.ErrHelp) {
		t.Error(e)
	}
}

func TestPublicFlag(t *testing.T) {
	host := func() (string, error) { return "Tu-PC", nil }
	for _, args := range [][]string{{"--allow-public"}, {"--allow-public", "--interface", "0"}, {"--interface", "-1", "--allow-public"}} {
		if _, err := parse(args, io.Discard, host); err == nil {
			t.Error(args)
		}
	}
	o, err := parse([]string{"--interface", "5", "--allow-public", "--verbose"}, io.Discard, host)
	if err != nil || !o.allowPublic || o.index != 5 || !o.verbose || o.name != "Tu-PC" {
		t.Fatal(o, err)
	}
}
