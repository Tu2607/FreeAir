package discovery

import (
	"strings"
	"testing"
)

func TestRecords(t *testing.T) {
	services, err := Records("Living Room", "a1b2c3d4e5f6", 7000)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 2 {
		t.Fatalf("got %d services, want 2", len(services))
	}
	wantTypes := []string{"_airplay._tcp", "_raop._tcp"}
	wantInstances := []string{"Living Room", "A1B2C3D4E5F6@Living Room"}
	for i, service := range services {
		if service.Type != wantTypes[i] || service.Instance != wantInstances[i] || service.Port != 7000 {
			t.Errorf("service %d = %#v", i, service)
		}
		if strings.HasSuffix(service.Type, ".") {
			t.Errorf("type has trailing dot: %q", service.Type)
		}
		if i == 0 && (service.TXT["deviceid"] != "A1:B2:C3:D4:E5:F6" || service.TXT["features"] != "0x80,0x0") {
			t.Errorf("unexpected TXT identity/features: %#v", service.TXT)
		}
		if i == 1 && (service.TXT["ft"] != "0x80" || service.TXT["am"] == "" || service.TXT["vs"] == "") {
			t.Errorf("unexpected RAOP TXT: %#v", service.TXT)
		}
	}
	services[0].TXT["deviceid"] = "changed"
	if services[1].TXT["ft"] != "0x80" {
		t.Fatal("service TXT maps share mutable state")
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
		{strings.Repeat("a", 64), "A1B2C3D4E5F6", 7000},
		{strings.Repeat("a", 51), "A1B2C3D4E5F6", 7000},
		{"valid", "not-an-id", 7000},
		{"valid", "A1B2C3D4E5F6", 0},
	}
	for _, tc := range cases {
		if _, err := Records(tc.name, tc.id, tc.port); err == nil {
			t.Errorf("Records(%q, %q, %d) unexpectedly succeeded", tc.name, tc.id, tc.port)
		}
	}
}
