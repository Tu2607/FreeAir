package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"

	"freeair/internal/credstore"
	"freeair/internal/transport"
	"freeair/internal/viewer"
)

// store is this PC's saved state and what can be done with it.
type store interface {
	SettingsPath() string
	Paired() (bool, error)
	Forget() error
	Pair(context.Context, netip.AddrPort, transport.Prompt) error
	// View uses the address, buffer, fullscreen and Shown options. The calling
	// thread must be locked.
	View(context.Context, context.CancelCauseFunc, viewer.Options) error
}

// errIdentity means that this PC's own key could not be loaded or created.
var errIdentity = errors.New("open this PC's identity")

type credentials struct{ *credstore.Store }

func openCredentials() (store, error) {
	s, err := credstore.Open(credstore.Client)
	if err != nil {
		return nil, err
	}
	return credentials{s}, nil
}

func (c credentials) SettingsPath() string {
	return filepath.Join(c.Dir(), string(credstore.Client)+"-settings.json")
}

func (c credentials) Paired() (bool, error) {
	_, err := c.Pins().Load()
	if errors.Is(err, transport.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (c credentials) Forget() error {
	_, err := c.Store.Forget()
	return err
}

func (c credentials) Pair(ctx context.Context, addr netip.AddrPort, prompt transport.Prompt) error {
	device, err := c.device()
	if err != nil {
		return err
	}
	return device.PairClient(ctx, addr, prompt)
}

func (c credentials) View(ctx context.Context, cancel context.CancelCauseFunc, o viewer.Options) error {
	device, err := c.device()
	if err != nil {
		return err
	}
	// The same values as the defaults of the command-line client.
	o.IntegerScale, o.TitleStats, o.FPS, o.BitrateMbps, o.Log = true, true, 60, 100, io.Discard
	return viewer.Run(ctx, cancel, device, o)
}

func (c credentials) device() (*transport.Device, error) {
	name, _ := os.Hostname() // transport names the device if this is empty
	device, err := c.OpenDevice(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errIdentity, err)
	}
	return device, nil
}

// rendererFiles must be beside the program. The FFmpeg names end in a version.
var rendererFiles = []string{"win_renderer.dll", "avcodec-*.dll", "avutil-*.dll", "swresample-*.dll"}

// missingFile returns the first renderer file that is not in dir, or "".
func missingFile(dir string) string {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "" // loading the renderer will give the reason
	}
	for _, pattern := range rendererFiles {
		found := false
		for _, f := range files {
			if match, _ := filepath.Match(pattern, f.Name()); match {
				found = true
			}
		}
		if !found {
			return pattern
		}
	}
	return ""
}

func missingBesideProgram() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return missingFile(filepath.Dir(exe))
}
