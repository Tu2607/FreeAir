//go:build freeair_001f

package main

import "freeair/internal/discovery"

func buildRecords(name, id, pi, psi string, port uint16) ([]discovery.Service, error) {
	identity, err := discovery.LoadFullRecordIdentity()
	if err != nil {
		return nil, err
	}
	return discovery.ThirteenRecords(name, id, pi, psi, port, identity)
}
