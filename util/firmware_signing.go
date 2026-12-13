package util

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// LoadFirmwareSigningKey reads an ECDSA P-256 private key in PEM (SEC1
// "EC PRIVATE KEY" from `openssl ecparam -genkey`, or PKCS#8).
func LoadFirmwareSigningKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path comes from operator configuration, not from a request
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("firmware signing key: no PEM block found")
	}

	var key *ecdsa.PrivateKey
	switch block.Type {
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var parsed any
		parsed, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		if err == nil {
			var ok bool
			if key, ok = parsed.(*ecdsa.PrivateKey); !ok {
				err = errors.New("firmware signing key: not an ECDSA key")
			}
		}
	default:
		err = fmt.Errorf("firmware signing key: unsupported PEM type %q", block.Type)
	}
	if err != nil {
		return nil, err
	}
	if key.Curve != elliptic.P256() {
		return nil, errors.New("firmware signing key: must be P-256 (prime256v1)")
	}
	return key, nil
}

// LoadFirmwareVerifyKey reads an ECDSA P-256 public key in PEM
// ("PUBLIC KEY", as written by `openssl ec -pubout`). It is all the API
// needs: the API checks signatures, it never produces them.
func LoadFirmwareVerifyKey(path string) (*ecdsa.PublicKey, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path comes from operator configuration, not from a request
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("firmware verify key: no PEM block found")
	}
	if block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("firmware verify key: expected a PUBLIC KEY, got %q (never give the API the private key)", block.Type)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("firmware verify key: not an ECDSA key")
	}
	if key.Curve != elliptic.P256() {
		return nil, errors.New("firmware verify key: must be P-256 (prime256v1)")
	}
	return key, nil
}

// ErrInvalidFirmwareSignature means the signature doesn't match the
// release (version, hash and size) under the configured public key.
var ErrInvalidFirmwareSignature = errors.New("firmware signature is not valid for this release")

// firmwareManifestDigest is what gets signed: not just the image, but the
// version and size too. Signing only the image would let anyone who can
// tamper with the manifest present an old, legitimately signed image under
// a new version number (a downgrade). The controller rebuilds this exact
// string, so the format is a contract with the firmware.
func firmwareManifestDigest(version, sha256Hex string, size int64) []byte {
	message := fmt.Sprintf("ground-guard-firmware-v1\n%s\n%s\n%d\n", version, strings.ToLower(sha256Hex), size)
	sum := sha256.Sum256([]byte(message))
	return sum[:]
}

// SignFirmwareManifest returns the base64 DER signature the controller
// verifies with mbedtls. Used by the offline signing tool, never by the API.
func SignFirmwareManifest(key *ecdsa.PrivateKey, version, sha256Hex string, size int64) (string, error) {
	sig, err := ecdsa.SignASN1(rand.Reader, key, firmwareManifestDigest(version, sha256Hex, size))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyFirmwareManifest checks a release signature.
func VerifyFirmwareManifest(key *ecdsa.PublicKey, version, sha256Hex string, size int64, signatureB64 string) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signatureB64))
	if err != nil || len(sig) == 0 {
		return ErrInvalidFirmwareSignature
	}
	if !ecdsa.VerifyASN1(key, firmwareManifestDigest(version, sha256Hex, size), sig) {
		return ErrInvalidFirmwareSignature
	}
	return nil
}
