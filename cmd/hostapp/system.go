package main

import (
	"cmp"
	"context"
	"io"
	"net"
	"net/netip"
	"slices"

	"freeair/internal/capture"
	"freeair/internal/credstore"
	"freeair/internal/hosting"
	"freeair/internal/settings"
	"freeair/internal/standin"
)

// realSystem connects the app to this Mac.
func realSystem(stayActive func() func()) system {
	return system{
		openStore: func() (*credstore.Store, error) { return credstore.Open(credstore.Host) },
		openHost: func(ctx context.Context, store *credstore.Store, resized func(width, height int)) (host, error) {
			h, err := hosting.Open(ctx, store, hosting.Options{
				Capture: capture.Options{FPS: 60, BitrateMbps: 100}, // as the command line does by default
				Log:     io.Discard, Resized: resized,
			})
			if err != nil {
				return nil, err // not a nil *Host inside the interface
			}
			return h, nil
		},
		openDevice: func(store *credstore.Store) (device, error) {
			d, err := hosting.OpenDevice(store)
			if err != nil {
				return nil, err
			}
			return d, nil
		},
		addresses: func() []string {
			all, err := net.InterfaceAddrs()
			if err != nil {
				return nil
			}
			return privateAddresses(all)
		},
		readStandIn:   standin.Read,
		changeStandIn: standin.Change,
		stayActive:    stayActive,
	}
}

// privateAddresses keeps the addresses that the host may listen on, IPv4 first.
func privateAddresses(all []net.Addr) []string {
	var found []netip.Addr
	for _, a := range all {
		network, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if ip, ok := netip.AddrFromSlice(network.IP); ok && settings.Private(ip.Unmap()) {
			found = append(found, ip.Unmap())
		}
	}
	slices.SortStableFunc(found, func(a, b netip.Addr) int { return cmp.Compare(a.BitLen(), b.BitLen()) })
	list := make([]string, len(found))
	for i, ip := range found {
		list[i] = ip.String()
	}
	return list
}
