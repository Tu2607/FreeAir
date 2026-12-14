//go:build !freeair_001e && !freeair_001f

package main

import "freeair/internal/discovery"

func buildRecords(name, id, pi, psi string, port uint16) ([]discovery.Service, error) {
	return discovery.Records(name, id, pi, psi, port)
}
