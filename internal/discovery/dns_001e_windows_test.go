//go:build windows && amd64 && freeair_001e

package discovery

import "testing"

func TestDNSInstanceFullRecordProfile(t *testing.T) {
	services, err := FullRecords("Receiver", "02AABBCCDDEE", testPairingID, testSystemPairingID, 7000, FullRecordIdentity{
		GroupID:   "3138c59b-9446-4860-a219-fbfba8df13d4",
		PublicKey: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := dnsInstance(services[0], "freeair.local", [4]byte{192, 168, 1, 20})
	if err != nil {
		t.Fatal(err)
	}
	defer dnsFree(instance)
	if len(services[0].TXT) != 20 || services[0].TXT["fex"] != "0Ip/AEbLiwM" {
		t.Fatalf("full DNS profile missing expected TXT values: %#v", services[0].TXT)
	}
}
