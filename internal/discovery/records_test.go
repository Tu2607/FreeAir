package discovery

import (
	"reflect"
	"strings"
	"testing"
)

const testPairingID = "e9376070-832c-4c66-8c46-21d6bc581fc7"

const testSystemPairingID = "a8dd965c-482d-4f61-8243-de247b421c50"

func testIdentity() Identity {
	return Identity{
		DeviceID: "02AABBCCDDEE", PairingID: testPairingID, SystemPairingID: testSystemPairingID,
		GroupID:   "3138c59b-9446-4860-a219-fbfba8df13d4",
		PublicKey: strings.Repeat("0123456789abcdef", 4),
	}
}

func TestRecords(t *testing.T) {
	identity := testIdentity()
	identity.DeviceID = "a1b2c3d4e5f6"
	services, err := Records("Living Room", identity, 7000)
	if err != nil {
		t.Fatal(err)
	}
	want := []Service{{Instance: "Living Room", Type: "_airplay._tcp", Port: 7000, TXT: map[string]string{
		"deviceid": "A1:B2:C3:D4:E5:F6", "pi": testPairingID, "psi": testSystemPairingID,
		"model": "FreeAir1,1", "features": "0x7F8AD0,0x38BCB46", "flags": "0x244",
		"srcvers": "377.25.06", "protovers": "1.1", "acl": "0", "gcgl": "0", "rsf": "0x3",
		"gid": identity.GroupID, "pk": identity.PublicKey,
	}}}
	if !reflect.DeepEqual(services, want) {
		t.Fatalf("unexpected records: %#v", services)
	}
	for _, key := range []string{"pi", "psi"} {
		changed := identity
		const alternate = "872479cf-17d2-450e-b88e-6427806a0229"
		if key == "pi" {
			changed.PairingID = alternate
		} else {
			changed.SystemPairingID = alternate
		}
		got, err := Records("Living Room", changed, 7000)
		if err != nil {
			t.Fatal(err)
		}
		want[0].TXT[key] = alternate
		if !reflect.DeepEqual(got, want) {
			t.Errorf("changing %s must preserve other fields", key)
		}
		want[0].TXT[key] = services[0].TXT[key]
	}
}

func TestRecordsRejectInvalidIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Identity)
	}{
		{"missing pi", func(i *Identity) { i.PairingID = "" }},
		{"invalid pi", func(i *Identity) { i.PairingID = "invalid" }},
		{"uppercase pi", func(i *Identity) { i.PairingID = strings.ToUpper(i.PairingID) }},
		{"missing psi", func(i *Identity) { i.SystemPairingID = "" }},
		{"invalid psi", func(i *Identity) { i.SystemPairingID = "invalid" }},
		{"uppercase psi", func(i *Identity) { i.SystemPairingID = strings.ToUpper(i.SystemPairingID) }},
		{"pi equals psi", func(i *Identity) { i.SystemPairingID = i.PairingID }},
		{"invalid group", func(i *Identity) { i.GroupID = "invalid" }},
		{"group equals pi", func(i *Identity) { i.GroupID = i.PairingID }},
		{"group equals psi", func(i *Identity) { i.GroupID = i.SystemPairingID }},
		{"invalid key", func(i *Identity) { i.PublicKey = "invalid" }},
		{"uppercase key", func(i *Identity) { i.PublicKey = strings.ToUpper(i.PublicKey) }},
	} {
		identity := testIdentity()
		tc.change(&identity)
		if _, err := Records("Receiver", identity, 7000); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}

func TestRecordsAcceptsUTF8NameThrough63Bytes(t *testing.T) {
	for _, name := range []string{strings.Repeat("a", 63), strings.Repeat("界", 21)} {
		services, err := Records(name, testIdentity(), 7000)
		if err != nil {
			t.Errorf("63-byte name %q rejected: %v", name, err)
			continue
		}
		if len(services) != 1 || services[0].Instance != name {
			t.Errorf("unexpected services for 63-byte name: %#v", services)
		}
	}
	for _, name := range []string{strings.Repeat("a", 64), strings.Repeat("界", 21) + "a"} {
		if _, err := Records(name, testIdentity(), 7000); err == nil {
			t.Errorf("accepted %d-byte name", len(name))
		}
	}
}

func TestRecordsRejectsInvalidNamesAndInputs(t *testing.T) {
	cases := []struct {
		name string
		id   string
		port uint16
	}{
		{"", "A1B2C3D4E5F6", 7000},
		{"a.b", "A1B2C3D4E5F6", 7000},
		{"a\\b", "A1B2C3D4E5F6", 7000},
		{"a\nb", "A1B2C3D4E5F6", 7000},
		{" padded ", "A1B2C3D4E5F6", 7000},
		{"valid", "not-an-id", 7000},
		{"valid", "A1B2C3D4E5F6", 0},
	}
	for _, tc := range cases {
		identity := testIdentity()
		identity.DeviceID = tc.id
		if _, err := Records(tc.name, identity, tc.port); err == nil {
			t.Errorf("Records(%q, %q, %d) unexpectedly succeeded", tc.name, tc.id, tc.port)
		}
	}
}
