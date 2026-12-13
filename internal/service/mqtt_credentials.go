package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
)

var (
	ErrInvalidMqttPassword = errors.New("mqtt_password must be 24-128 characters of [A-Za-z0-9_-]")
	// ErrMqttCredentialConflict means the UID already has a different
	// broker password; only the owner can reset it (by unlinking).
	ErrMqttCredentialConflict = errors.New("device already has mqtt credentials")
	ErrMqttUnavailable        = dynsec.ErrUnavailable
)

// The firmware generates the secret from its hardware RNG; this only rejects
// values too weak or long to be one.
var mqttPasswordPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{24,128}$`)

func validateMqttPassword(password string) error {
	if !mqttPasswordPattern.MatchString(password) {
		return ErrInvalidMqttPassword
	}
	return nil
}

// A fast hash is enough: the secret is high-entropy random, never a
// human-chosen password, and the broker keeps its own salted PBKDF2 hash.
func hashMqttPassword(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

// setMqttCredentials registers (or rotates) a controller's broker password.
// Callers must have proven they may do so (owner presenting the claim
// token). The database goes first: it refuses a UID whose credential belongs
// to a sensor, before anything is changed on the broker.
func setMqttCredentials(ctx context.Context, q db.Querier, creds dynsec.CredentialManager, deviceUID, password string) error {
	_, err := q.UpsertMqttDeviceCredential(ctx, db.UpsertMqttDeviceCredentialParams{
		DeviceUid:    deviceUID,
		PasswordHash: hashMqttPassword(password),
		Kind:         deviceKindController,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrDeviceUIDConflict
	}
	if err != nil {
		return err
	}
	return creds.SetDeviceCredentials(ctx, deviceUID, password)
}

// revokeMqttCredentials removes a device's broker account, so it can no
// longer connect with the password it had under its previous owner. The
// database row goes first and the broker last: called inside a transaction,
// a broker failure rolls the row back, and a commit failure after the
// broker accepted leaves the device locked out (re-pairing fixes it), never
// logged in without an owner.
func revokeMqttCredentials(ctx context.Context, q db.Querier, creds dynsec.CredentialManager, deviceUID string) error {
	if err := q.DeleteMqttDeviceCredential(ctx, deviceUID); err != nil {
		return err
	}
	return creds.DeleteDeviceCredentials(ctx, deviceUID)
}

// bootstrapMqttCredentials is trust-on-first-use for devices that have no
// authenticated channel to the API (sensors): the first password wins. The
// same password again is accepted (and re-pushed to the broker, which heals a
// lost broker state); a different one is refused. It is also how a sensor
// proves who it is on later registrations: nothing about an existing sensor
// may change before this returns nil.
func bootstrapMqttCredentials(ctx context.Context, q db.Querier, creds dynsec.CredentialManager, deviceUID, password string) error {
	hash := hashMqttPassword(password)
	_, err := q.CreateMqttDeviceCredentialIfAbsent(ctx, db.CreateMqttDeviceCredentialIfAbsentParams{
		DeviceUid:    deviceUID,
		PasswordHash: hash,
		Kind:         deviceKindSensor,
	})
	if errors.Is(err, sql.ErrNoRows) {
		existing, getErr := q.GetMqttDeviceCredential(ctx, deviceUID)
		if getErr != nil {
			return getErr
		}
		if existing.Kind != deviceKindSensor {
			return ErrDeviceUIDConflict
		}
		if subtle.ConstantTimeCompare([]byte(existing.PasswordHash), []byte(hash)) != 1 {
			return ErrMqttCredentialConflict
		}
	} else if err != nil {
		return err
	}
	return creds.SetDeviceCredentials(ctx, deviceUID, password)
}
