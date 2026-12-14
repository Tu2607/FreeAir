//go:build freeair_001f

package discovery

// ThirteenRecords constructs the 001F profile by removing the seven specified
// keys from the verified 001E profile.
func ThirteenRecords(name, id, pi, psi string, port uint16, identity FullRecordIdentity) ([]Service, error) {
	services, err := FullRecords(name, id, pi, psi, port, identity)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"act", "at", "igl", "fex", "fv", "manufacturer", "serialNumber"} {
		delete(services[0].TXT, key)
	}
	return services, nil
}
