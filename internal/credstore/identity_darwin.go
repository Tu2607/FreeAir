package credstore

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>

// Only the deprecated SecKeychain API can name a file-based keychain.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

static OSStatus openKeychain(const char *path, SecKeychainRef *keychain) {
	OSStatus status = SecKeychainOpen(path, keychain);
	if (status != errSecSuccess) return status;
	// SecKeychainOpen succeeds even if the file is missing.
	SecKeychainStatus state;
	status = SecKeychainGetStatus(*keychain, &state);
	if (status != errSecSuccess) CFRelease(*keychain);
	return status;
}

static OSStatus allowPrompts(Boolean allowed) {
	return SecKeychainSetUserInteractionAllowed(allowed);
}

#pragma clang diagnostic pop

static CFMutableDictionaryRef newItem(const char *service) {
	CFMutableDictionaryRef item = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef name = CFStringCreateWithCString(NULL, service, kCFStringEncodingUTF8);
	CFDictionarySetValue(item, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(item, kSecAttrService, name);
	CFDictionarySetValue(item, kSecAttrAccount, CFSTR("ed25519-identity-key"));
	CFRelease(name);
	return item;
}

static void searchOnly(CFMutableDictionaryRef query, SecKeychainRef keychain) {
	CFArrayRef list = CFArrayCreate(NULL, (const void **)&keychain, 1, &kCFTypeArrayCallBacks);
	CFDictionarySetValue(query, kSecMatchSearchList, list);
	CFRelease(list);
}

static OSStatus loadItem(const char *path, const char *service, CFDataRef *data) {
	SecKeychainRef keychain;
	OSStatus status = openKeychain(path, &keychain);
	if (status != errSecSuccess) return status;
	CFMutableDictionaryRef query = newItem(service);
	searchOnly(query, keychain);
	CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
	status = SecItemCopyMatching(query, (CFTypeRef *)data);
	CFRelease(query);
	CFRelease(keychain);
	return status;
}

static OSStatus saveItem(const char *path, const char *service, const void *bytes, CFIndex length, Boolean update) {
	SecKeychainRef keychain;
	OSStatus status = openKeychain(path, &keychain);
	if (status != errSecSuccess) return status;
	CFMutableDataRef data = CFDataCreateMutable(NULL, length);
	CFDataAppendBytes(data, bytes, length);
	CFMutableDictionaryRef item = newItem(service);
	if (update) {
		searchOnly(item, keychain);
		CFMutableDictionaryRef change = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
		CFDictionarySetValue(change, kSecValueData, data);
		status = SecItemUpdate(item, change);
		CFRelease(change);
	} else {
		CFDictionarySetValue(item, kSecUseKeychain, keychain);
		CFDictionarySetValue(item, kSecValueData, data);
		status = SecItemAdd(item, NULL);
	}
	memset_s(CFDataGetMutableBytePtr(data), length, 0, length);
	CFRelease(item);
	CFRelease(data);
	CFRelease(keychain);
	return status;
}

static Boolean statusMessage(OSStatus status, char *buffer, CFIndex size) {
	CFStringRef message = SecCopyErrorMessageString(status, NULL);
	if (message == NULL) return false;
	Boolean ok = CFStringGetCString(message, buffer, size, kCFStringEncodingUTF8);
	CFRelease(message);
	return ok;
}
*/
import "C"

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"freeair/internal/transport"
)

// keychainStore keeps the private key followed by the certificate in one
// generic password item, so the two cannot diverge.
type keychainStore struct {
	path    string // keychain file
	service string
	exists  bool // set once Load finds the item
}

func newIdentityStore(_ string, role Role) (transport.IdentityStore, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("credstore: find login keychain: %w", err)
	}
	return newKeychainStore(filepath.Join(home, "Library", "Keychains", "login.keychain-db"), role), nil
}

func newKeychainStore(path string, role Role) *keychainStore {
	return &keychainStore{path: path, service: "com.freeair." + string(role)}
}

func (s *keychainStore) Load() (transport.IdentityRecord, error) {
	path, service := C.CString(s.path), C.CString(s.service)
	defer C.free(unsafe.Pointer(path))
	defer C.free(unsafe.Pointer(service))
	var ref C.CFDataRef
	status := C.loadItem(path, service, &ref)
	if status == C.errSecItemNotFound {
		return transport.IdentityRecord{}, transport.ErrNotFound
	}
	if status != C.errSecSuccess {
		return transport.IdentityRecord{}, s.failure("read", status)
	}
	s.exists = true
	if ref == 0 {
		return transport.IdentityRecord{}, s.failure("read", C.errSecDecode)
	}
	defer C.CFRelease(C.CFTypeRef(ref))
	data := C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(ref)), C.int(C.CFDataGetLength(ref)))
	if len(data) <= ed25519.PrivateKeySize {
		return transport.IdentityRecord{}, s.failure("read", C.errSecDecode)
	}
	return transport.IdentityRecord{
		PrivateKey:     data[:ed25519.PrivateKeySize:ed25519.PrivateKeySize],
		CertificateDER: data[ed25519.PrivateKeySize:],
	}, nil
}

// Save updates the item that Load found and otherwise adds one. Adding fails if
// an item exists, so an identity that could not be read is never replaced.
func (s *keychainStore) Save(record transport.IdentityRecord) error {
	if len(record.PrivateKey) != ed25519.PrivateKeySize || len(record.CertificateDER) == 0 {
		return errors.New("credstore: incomplete identity")
	}
	data := make([]byte, 0, len(record.PrivateKey)+len(record.CertificateDER))
	data = append(append(data, record.PrivateKey...), record.CertificateDER...)
	defer clear(data)
	return s.save(data)
}

func (s *keychainStore) save(data []byte) error {
	path, service := C.CString(s.path), C.CString(s.service)
	defer C.free(unsafe.Pointer(path))
	defer C.free(unsafe.Pointer(service))
	var update C.Boolean
	if s.exists {
		update = 1
	}
	status := C.saveItem(path, service, unsafe.Pointer(&data[0]), C.CFIndex(len(data)), update)
	if status != C.errSecSuccess {
		return s.failure("save", status)
	}
	s.exists = true
	return nil
}

func (s *keychainStore) failure(action string, status C.OSStatus) error {
	message := "unknown error"
	var buffer [256]C.char
	if C.statusMessage(status, &buffer[0], C.CFIndex(len(buffer))) != 0 {
		message = C.GoString(&buffer[0])
	}
	return fmt.Errorf("credstore: %s Keychain item %s in %s: %s (OSStatus %d)", action, s.service, s.path, message, int(status))
}

// allowKeychainPrompts applies to the whole process. Tests turn prompts off so
// that they fail instead of showing a dialog.
func allowKeychainPrompts(allowed bool) error {
	var flag C.Boolean
	if allowed {
		flag = 1
	}
	if status := C.allowPrompts(flag); status != C.errSecSuccess {
		return fmt.Errorf("credstore: set Keychain prompts: OSStatus %d", int(status))
	}
	return nil
}
