//go:build freeair_001e || freeair_001f

package discovery

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFullRecords(t *testing.T) {
	identity := FullRecordIdentity{GroupID: "3138c59b-9446-4860-a219-fbfba8df13d4", PublicKey: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	services, err := FullRecords("Living Room", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000, identity)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"deviceid": "A1:B2:C3:D4:E5:F6", "pi": testPairingID, "psi": testSystemPairingID,
		"model": "FreeAir1,1", "features": "0x7F8AD0,0x38BCB46", "flags": "0x244",
		"srcvers": "377.25.06", "protovers": "1.1", "acl": "0", "gcgl": "0", "rsf": "0x3",
		"gid": identity.GroupID, "pk": identity.PublicKey, "fv": "1.0",
		"fex": "0Ip/AEbLiwM",
		"act": "2", "at": "4", "igl": "0", "manufacturer": "FreeAir", "serialNumber": "A1B2C3D4E5F6",
	}
	if len(want) != 20 || !reflect.DeepEqual(services[0].TXT, want) {
		t.Fatalf("unexpected TXT map: %#v", services[0].TXT)
	}
	decoded, err := base64.RawStdEncoding.DecodeString(services[0].TXT["fex"])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := decoded, []byte{0xD0, 0x8A, 0x7F, 0, 0x46, 0xCB, 0x8B, 0x03}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fex bytes = %x, want %x", got, want)
	}
}

func TestFullRecordIdentityRejectsMalformedStoredValues(t *testing.T) {
	for _, tc := range []struct{ file, value string }{
		{groupIDFile, "not-a-uuid\n"},
		{discoveryPublicKeyFile, "not-a-public-key\n"},
	} {
		root := t.TempDir()
		dir := filepath.Join(root, "FreeAir")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadFullRecordIdentity(root); err == nil {
			t.Errorf("accepted malformed stored %s", tc.file)
		}
	}
}

func TestFullRecordIdentityPersistenceAndValidation(t *testing.T) {
	root := t.TempDir()
	first, err := loadFullRecordIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadFullRecordIdentity(root)
	if err != nil || first != second {
		t.Fatalf("identity did not persist: %#v %#v %v", first, second, err)
	}
	if !validDiscoveryPublicKey(first.PublicKey) {
		t.Fatal("generated public key invalid")
	}
	if _, err := FullRecords("PC", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000, FullRecordIdentity{GroupID: testPairingID, PublicKey: first.PublicKey}); err == nil {
		t.Fatal("accepted group ID colliding with pi")
	}
	if _, err := FullRecords("PC", "a1b2c3d4e5f6", testPairingID, testSystemPairingID, 7000, FullRecordIdentity{GroupID: first.GroupID, PublicKey: "invalid"}); err == nil {
		t.Fatal("accepted malformed public key")
	}
}
