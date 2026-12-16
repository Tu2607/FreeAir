package transport

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	identityLifetime    = 365 * 24 * time.Hour
	identityRenewBefore = 30 * 24 * time.Hour
)

// ErrNotFound means the store has no value yet. Other load errors are fatal;
// callers must not replace inaccessible or corrupt identity and trust data.
var ErrNotFound = errors.New("transport: record not found")

// IdentityRecord is the local Ed25519 key and its self-signed certificate.
// Platform stores should protect PrivateKey with Keychain or current-user DPAPI.
type IdentityRecord struct {
	PrivateKey     ed25519.PrivateKey
	CertificateDER []byte
}

// IdentityStore persists the local identity. Save must not report success
// until the complete record is durable.
type IdentityStore interface {
	Load() (IdentityRecord, error)
	Save(IdentityRecord) error
}

type identity struct {
	private     ed25519.PrivateKey
	certificate tls.Certificate
}

func loadOrCreateIdentity(store IdentityStore, name string, now time.Time) (identity, error) {
	if store == nil {
		return identity{}, errors.New("transport: identity store is required")
	}
	record, err := store.Load()
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		created, e := createIdentity(name, now)
		if e != nil {
			return identity{}, e
		}
		if e = store.Save(identityRecord(created)); e != nil {
			return identity{}, fmt.Errorf("save local identity: %w", e)
		}
		return created, nil
	default:
		return identity{}, fmt.Errorf("load local identity: %w", err)
	}
	loaded, err := parseIdentity(record)
	if err != nil {
		return identity{}, fmt.Errorf("invalid local identity: %w", err)
	}
	if now.Before(loaded.certificate.Leaf.NotBefore) {
		return identity{}, errors.New("local certificate is not yet valid")
	}
	if loaded.certificate.Leaf.NotAfter.Sub(now) > identityRenewBefore {
		return loaded, nil
	}
	// Renewal preserves the private key and therefore the device identity.
	renewed, err := issueIdentity(loaded.private, name, now)
	if err != nil {
		return identity{}, err
	}
	if err = store.Save(identityRecord(renewed)); err != nil {
		return identity{}, fmt.Errorf("renew local identity: %w", err)
	}
	return renewed, nil
}

func createIdentity(name string, now time.Time) (identity, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return identity{}, fmt.Errorf("create device key: %w", err)
	}
	return issueIdentity(key, name, now)
}

func issueIdentity(key ed25519.PrivateKey, name string, now time.Time) (identity, error) {
	if len(key) != ed25519.PrivateKeySize {
		return identity{}, errors.New("transport: invalid Ed25519 private key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return identity{}, fmt.Errorf("create certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	if name == "" {
		name = "FreeAir device"
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(identityLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return identity{}, fmt.Errorf("create device certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return identity{}, err
	}
	return identity{private: append(ed25519.PrivateKey(nil), key...), certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: append(ed25519.PrivateKey(nil), key...), Leaf: cert}}, nil
}

func identityRecord(id identity) IdentityRecord {
	return IdentityRecord{PrivateKey: append(ed25519.PrivateKey(nil), id.private...), CertificateDER: append([]byte(nil), id.certificate.Certificate[0]...)}
}

func parseIdentity(record IdentityRecord) (identity, error) {
	if len(record.PrivateKey) != ed25519.PrivateKeySize {
		return identity{}, errors.New("invalid Ed25519 private key length")
	}
	derived := ed25519.NewKeyFromSeed(record.PrivateKey.Seed())
	if !bytes.Equal(derived.Public().(ed25519.PublicKey), record.PrivateKey[ed25519.SeedSize:]) {
		return identity{}, errors.New("private key public half does not match seed")
	}
	if len(record.CertificateDER) == 0 {
		return identity{}, errors.New("missing device certificate")
	}
	cert, err := x509.ParseCertificate(record.CertificateDER)
	if err != nil {
		return identity{}, err
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok || !pub.Equal(record.PrivateKey.Public()) {
		return identity{}, errors.New("certificate does not match private key")
	}
	if cert.SignatureAlgorithm != x509.PureEd25519 || cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		return identity{}, errors.New("certificate self-signature is invalid")
	}
	if cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 || !hasExtendedUsage(cert, x509.ExtKeyUsageClientAuth) || !hasExtendedUsage(cert, x509.ExtKeyUsageServerAuth) {
		return identity{}, errors.New("certificate is missing FreeAir TLS roles")
	}
	key := append(ed25519.PrivateKey(nil), record.PrivateKey...)
	der := append([]byte(nil), record.CertificateDER...)
	return identity{private: key, certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}}, nil
}

func hasExtendedUsage(cert *x509.Certificate, want x509.ExtKeyUsage) bool {
	for _, usage := range cert.ExtKeyUsage {
		if usage == want || usage == x509.ExtKeyUsageAny {
			return true
		}
	}
	return false
}
