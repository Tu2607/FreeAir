package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"freeair/internal/discovery"
	"freeair/internal/session"
)

type options struct {
	name                       string
	port, index                int
	list, verbose, allowPublic bool
	forgetSenders              bool
}

func parse(args []string, output io.Writer, hostname func() (string, error)) (options, error) {
	var o options
	f := flag.NewFlagSet("FreeAir", flag.ContinueOnError)
	f.SetOutput(output)
	f.Usage = func() {
		fmt.Fprintln(output, "FreeAir — Windows AirPlay receiver in development (no mirroring yet)\nUsage: FreeAir.exe [options]")
		f.PrintDefaults()
	}
	f.StringVar(&o.name, "name", "", "Receiver name (defaults to this PC's name)")
	f.IntVar(&o.port, "port", 7000, "TCP port (1–65535)")
	f.IntVar(&o.index, "interface", 0, "Network adapter index (automatic selection is Private only)")
	f.BoolVar(&o.allowPublic, "allow-public", false, "Permit a Public profile on a trusted LAN (requires --interface)")
	f.BoolVar(&o.list, "list-interfaces", false, "Show adapters and eligibility, then exit")
	f.BoolVar(&o.verbose, "verbose", false, "Show registration details and startup time")
	f.BoolVar(&o.forgetSenders, "forget-senders", false, "Remove all paired Macs, then exit")
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if f.NArg() != 0 {
		return o, errors.New("unexpected argument; see --help")
	}
	if o.port < 1 || o.port > 65535 {
		return o, errors.New("--port must be 1–65535")
	}
	var named, indexed bool
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "name":
			named = true
		case "interface":
			indexed = true
		}
	})
	if indexed && o.index <= 0 {
		return o, errors.New("--interface requires a positive index; see --list-interfaces")
	}
	if o.allowPublic && !indexed {
		return o, errors.New("--allow-public requires --interface <index>")
	}
	if o.list || o.forgetSenders {
		return o, nil
	}
	if !named {
		var err error
		o.name, err = hostname()
		if err != nil {
			return o, fmt.Errorf("cannot read PC name; supply --name: %w", err)
		}
	}
	if strings.TrimSpace(o.name) == "" {
		return o, errors.New("supply a nonblank --name")
	}
	return o, nil
}

func run() error {
	start := time.Now()
	o, err := parse(os.Args[1:], os.Stdout, os.Hostname)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("locate user configuration directory: %w", err)
	}
	trustPath := filepath.Join(config, "FreeAir", "paired-senders")
	if o.forgetSenders {
		if err := os.Remove(trustPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Println("Removed all paired Macs. Each Mac will need a new code.")
		return nil
	}
	all, err := discovery.Adapters()
	if err != nil {
		return err
	}
	if o.list {
		for _, a := range all {
			status := a.Excluded
			if status == "" {
				status = a.Profile + " " + a.IP.String()
				if a.Profile == discovery.Public {
					status += fmt.Sprintf(" (requires --interface %d --allow-public)", a.Index)
				}
			}
			fmt.Printf("%d\t%s\t%s\n", a.Index, a.Name, status)
		}
		return nil
	}
	a, err := discovery.Select(all, o.index, o.allowPublic)
	if err != nil {
		return err
	}
	identity, err := discovery.LoadIdentity()
	if err != nil {
		return fmt.Errorf("discovery identity: %w", err)
	}
	records, err := discovery.Records(o.name, identity, uint16(o.port))
	if err != nil {
		return err
	}
	trust, err := session.OpenTrustStore(trustPath)
	if err != nil {
		return err
	}
	server := &session.Server{Out: os.Stdout, Key: identity.ReceiverKey, PairingID: identity.PairingID, Trust: trust}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	fmt.Printf("FreeAir | Discovery and pairing (no mirroring yet)\nReceiver: %s\n%s network: %s (%d)\nTCP: %s:%d\n", o.name, a.Profile, a.Name, a.Index, a.IP, o.port)
	if a.Profile == discovery.Public {
		fmt.Println("Public profile: local peers can discover this PC and its receiver ID.")
	}
	return discovery.Run(ctx, a, records, discovery.Adapters, discovery.Register, server.Serve, func() {
		if o.verbose {
			fmt.Printf("Registered _airplay._tcp via Windows mDNS (UDP 5353) in %s\n", time.Since(start).Round(time.Millisecond))
		}
		fmt.Println("Advertised. Select this PC in Screen Mirroring on your Mac. A first-time Mac asks for the code shown here. Mirroring is not available yet.\nPress Ctrl+C to stop.")
	})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "FreeAir:", err)
		os.Exit(1)
	}
}
