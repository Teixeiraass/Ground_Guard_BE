package util

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeKey(t *testing.T, curve elliptic.Curve) (string, *ecdsa.PrivateKey) {
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600))
	return path, key
}

func writePublicKey(t *testing.T, key *ecdsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(key)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "key.pub.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644))
	return path
}

const testImageHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// The signed string is a contract with the controller firmware, which
// rebuilds it byte for byte. This vector was computed on the firmware side.
func TestFirmwareManifestDigestMatchesTheFirmware(t *testing.T) {
	digest := firmwareManifestDigest("1.0.1", testImageHash, 1234)
	require.Equal(t, "28d362f2cdbd4003c057f54e1377ed8a69e42a3b5611ca73e3d89a912dc62028", hex.EncodeToString(digest))

	// The hash is signed in lowercase whatever case it arrives in.
	require.Equal(t, digest, firmwareManifestDigest("1.0.1", strings.ToUpper(testImageHash), 1234))
}

func TestFirmwareManifestSignatureRoundTrip(t *testing.T) {
	path, original := writeKey(t, elliptic.P256())
	signingKey, err := LoadFirmwareSigningKey(path)
	require.NoError(t, err)
	verifyKey, err := LoadFirmwareVerifyKey(writePublicKey(t, &original.PublicKey))
	require.NoError(t, err)

	signature, err := SignFirmwareManifest(signingKey, "1.2.0", testImageHash, 4096)
	require.NoError(t, err)
	require.NoError(t, VerifyFirmwareManifest(verifyKey, "1.2.0", testImageHash, 4096, signature))
}

// What the signature must bind: an old signed image can't be republished
// under another version, with another size, or with another image.
func TestFirmwareManifestSignatureBindsVersionHashAndSize(t *testing.T) {
	_, key := writeKey(t, elliptic.P256())
	signature, err := SignFirmwareManifest(key, "1.2.0", testImageHash, 4096)
	require.NoError(t, err)
	pub := &key.PublicKey

	otherHash := strings.Repeat("b", 64)
	require.ErrorIs(t, VerifyFirmwareManifest(pub, "1.3.0", testImageHash, 4096, signature), ErrInvalidFirmwareSignature)
	require.ErrorIs(t, VerifyFirmwareManifest(pub, "1.2.0", otherHash, 4096, signature), ErrInvalidFirmwareSignature)
	require.ErrorIs(t, VerifyFirmwareManifest(pub, "1.2.0", testImageHash, 4097, signature), ErrInvalidFirmwareSignature)
}

func TestFirmwareManifestRejectsForeignKeyAndGarbage(t *testing.T) {
	_, key := writeKey(t, elliptic.P256())
	_, other := writeKey(t, elliptic.P256())
	signature, err := SignFirmwareManifest(other, "1.2.0", testImageHash, 4096)
	require.NoError(t, err)

	require.ErrorIs(t, VerifyFirmwareManifest(&key.PublicKey, "1.2.0", testImageHash, 4096, signature), ErrInvalidFirmwareSignature)
	for _, bad := range []string{"", "not base64 !!", "AAAA"} {
		require.ErrorIs(t, VerifyFirmwareManifest(&key.PublicKey, "1.2.0", testImageHash, 4096, bad), ErrInvalidFirmwareSignature)
	}
}

// The API must never be handed the private key by mistake.
func TestLoadFirmwareVerifyKeyRefusesAPrivateKey(t *testing.T) {
	privatePath, key := writeKey(t, elliptic.P256())
	_, err := LoadFirmwareVerifyKey(privatePath)
	require.Error(t, err)

	_, err = LoadFirmwareVerifyKey(writePublicKey(t, &key.PublicKey))
	require.NoError(t, err)

	_, wrongCurve := writeKey(t, elliptic.P384())
	_, err = LoadFirmwareVerifyKey(writePublicKey(t, &wrongCurve.PublicKey))
	require.Error(t, err)
}

func TestLoadFirmwareSigningKeyRejectsWrongCurveAndGarbage(t *testing.T) {
	path, _ := writeKey(t, elliptic.P384())
	_, err := LoadFirmwareSigningKey(path)
	require.Error(t, err)

	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	require.NoError(t, os.WriteFile(garbage, []byte("not a key"), 0o600))
	_, err = LoadFirmwareSigningKey(garbage)
	require.Error(t, err)

	_, err = LoadFirmwareSigningKey(filepath.Join(t.TempDir(), "missing.pem"))
	require.Error(t, err)
}
