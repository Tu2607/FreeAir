package discovery

import (
	"reflect"
	"strings"
	"testing"
)

const testPairingID = "e9376070-832c-4c66-8c46-21d6bc581fc7"

const testSystemPairingID = "a8dd965c-482d-4f61-8243-de247b421c50"

func TestRecords(t *testing.T) {
	services, err := Records("Living Room", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000)
	if err != nil {
		t.Fatal(err)
	}
	want := []Service{{Instance: "Living Room", Type: "_airplay._tcp", Port: 7000, TXT: map[string]string{
		"deviceid": "A1:B2:C3:D4:E5:F6", "features": expectedAirPlayFeatures, "model": "FreeAir1,1", "srcvers": "1.0", "pi": testPairingID, "psi": testSystemPairingID,
	}}}
	if !reflect.DeepEqual(services, want) {
		t.Fatalf("unexpected service records: %#v", services)
	}
	const other = "872479cf-17d2-450e-b88e-6427806a0229"
	changed, err := Records("Living Room", "a1b2c3d4e5f6", other, testSystemPairingID, 7000)
	if err != nil {
		t.Fatal(err)
	}
	want[0].TXT["pi"] = other
	if !reflect.DeepEqual(changed, want) {
		t.Fatal("changing the pairing ID must only change AirPlay pi")
	}
}

func TestRecordsSystemPairingID(t *testing.T) {
	for _, psi := range []string{"", "invalid", strings.ToUpper(testSystemPairingID), testPairingID} {
		if _, err := Records("Receiver", "02AABBCCDDEE", testPairingID, psi, 7000); err == nil {
			t.Errorf("accepted invalid or duplicate system pairing ID %q", psi)
		}
	}
	const alternate = "3138c59b-9446-4860-a219-fbfba8df13d4"
	for _, psi := range []string{testSystemPairingID, alternate} {
		services, err := Records("Receiver", "02AABBCCDDEE", testPairingID, psi, 7000)
		if err != nil {
			t.Fatal(err)
		}
		if len(services) != 1 || services[0].TXT["psi"] != psi {
			t.Fatal("missing system pairing ID")
		}
		delete(services[0].TXT, "psi")
		baseline := []Service{{Instance: "Receiver", Type: "_airplay._tcp", Port: 7000, TXT: map[string]string{
			"deviceid": "02:AA:BB:CC:DD:EE", "features": expectedAirPlayFeatures, "model": "FreeAir1,1", "srcvers": "1.0", "pi": testPairingID,
		}}}
		if !reflect.DeepEqual(services, baseline) {
			t.Fatal("changing psi must preserve all other AirPlay fields")
		}
	}
}

func TestRecordsRequirePairingID(t *testing.T) {
	for _, id := range []string{"", "invalid", strings.ToUpper(testPairingID)} {
		if _, err := Records("Receiver", "02AABBCCDDEE", id, testSystemPairingID, 7000); err == nil {
			t.Errorf("accepted invalid pi %q", id)
		}
	}
}

func TestRecordsAcceptsUTF8NameThrough63Bytes(t *testing.T) {
	for _, name := range []string{strings.Repeat("a", 63), strings.Repeat("界", 21)} {
		services, err := Records(name, "02AABBCCDDEE", testPairingID, testSystemPairingID, 7000)
		if err != nil {
			t.Errorf("63-byte name %q rejected: %v", name, err)
			continue
		}
		if len(services) != 1 || services[0].Instance != name {
			t.Errorf("unexpected services for 63-byte name: %#v", services)
		}
	}
	for _, name := range []string{strings.Repeat("a", 64), strings.Repeat("界", 21) + "a"} {
		if _, err := Records(name, "02AABBCCDDEE", testPairingID, testSystemPairingID, 7000); err == nil {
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
		if _, err := Records(tc.name, tc.id, testPairingID, testSystemPairingID, tc.port); err == nil {
			t.Errorf("Records(%q, %q, %d) unexpectedly succeeded", tc.name, tc.id, tc.port)
		}
	}
}
