//go:build windows && amd64 && freeair_001f

package discovery

import "testing"

func TestDNSInstanceThirteenKeyProfile(t *testing.T) {
	services, err := ThirteenRecords("Receiver", "02AABBCCDDEE", testPairingID, testSystemPairingID, 7000, FullRecordIdentity{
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
	if len(services[0].TXT) != 13 || services[0].TXT["pk"] == "" || services[0].TXT["serialNumber"] != "" {
		t.Fatalf("unexpected 001F DNS profile: %#v", services[0].TXT)
	}
}
