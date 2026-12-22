package credstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"freeair/internal/transport"
)

// dpapiStore keeps the DPAPI-encrypted private key and the certificate in one
// file, so the two cannot diverge.
type dpapiStore struct{ path string }

type identityFile struct {
	ProtectedKey []byte `json:"protected_key"`
	Certificate  []byte `json:"certificate"`
}

func newIdentityStore(dir string, role Role) (transport.IdentityStore, error) {
	return &dpapiStore{path: filepath.Join(dir, string(role)+"-identity.json")}, nil
}

func (s *dpapiStore) Load() (transport.IdentityRecord, error) {
	data, err := readFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return transport.IdentityRecord{}, transport.ErrNotFound
	}
	var file identityFile
	if err == nil {
		err = json.Unmarshal(data, &file)
	}
	var key []byte
	if err == nil {
		key, err = unprotect(file.ProtectedKey)
	}
	if err != nil {
		return transport.IdentityRecord{}, fmt.Errorf("credstore: unusable identity %s: %w", s.path, err)
	}
	return transport.IdentityRecord{PrivateKey: key, CertificateDER: file.Certificate}, nil
}

func (s *dpapiStore) Save(record transport.IdentityRecord) error {
	key, err := protect(record.PrivateKey)
	if err != nil {
		return err
	}
	data, err := json.Marshal(identityFile{ProtectedKey: key, Certificate: record.CertificateDER})
	if err != nil {
		return err
	}
	return writeFile(s.path, data)
}

// protect encrypts data so that only the current Windows user can read it.
func protect(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("credstore: empty private key")
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(data), nil, entropy(), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("credstore: encrypt private key: %w", err)
	}
	return takeBlob(out), nil
}

func unprotect(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("missing private key")
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(data), nil, entropy(), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("decrypt private key: %w", err)
	}
	return takeBlob(out), nil
}

func entropy() *windows.DataBlob { return blob([]byte("freeair-identity-v1")) }

func blob(data []byte) *windows.DataBlob {
	return &windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
}

// takeBlob copies a buffer allocated by DPAPI, then clears and frees it.
func takeBlob(b windows.DataBlob) []byte {
	data := unsafe.Slice(b.Data, b.Size)
	out := append([]byte(nil), data...)
	clear(data)
	windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data)))
	return out
}
