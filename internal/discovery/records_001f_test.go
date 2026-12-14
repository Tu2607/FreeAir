//go:build freeair_001f

package discovery

import (
	"reflect"
	"testing"
)

func TestThirteenRecords(t *testing.T) {
	identity := FullRecordIdentity{GroupID: "3138c59b-9446-4860-a219-fbfba8df13d4", PublicKey: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	e, err := FullRecords("Living Room", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000, identity)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ThirteenRecords("Living Room", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000, identity)
	if err != nil {
		t.Fatal(err)
	}
	wantRemoved := []string{"act", "at", "igl", "fex", "fv", "manufacturer", "serialNumber"}
	for _, key := range wantRemoved {
		if _, ok := f[0].TXT[key]; ok {
			t.Errorf("001F retained removed key %q", key)
		}
		delete(e[0].TXT, key)
	}
	if len(f[0].TXT) != 13 || !reflect.DeepEqual(f[0].TXT, e[0].TXT) {
		t.Fatalf("001F differs from 001E by more than the seven keys: %#v", f[0].TXT)
	}
}
