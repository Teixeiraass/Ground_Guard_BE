package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
)

// Every device (controller or sensor) is identified by its hardware UID:
// the 12 hexadecimal characters of its MAC address. The UID is also the
// device's broker username and client id, so nothing else is ever accepted:
// a free-form value here could name the API's own broker account.
var deviceUIDPattern = regexp.MustCompile(`^[0-9A-F]{12}$`)

var (
	ErrInvalidDeviceUID = errors.New("device_uid must contain exactly 12 hexadecimal characters")
	// ErrDeviceUIDConflict means the UID is already registered as the other
	// kind of device. Sensors and controllers share one UID space, so the
	// credential of one can never be replaced through the other's flow.
	ErrDeviceUIDConflict = errors.New("device_uid is already registered as another kind of device")
)

// Kinds of device that own a broker credential.
const (
	deviceKindController = "controller"
	deviceKindSensor     = "sensor"
)

func normalizeDeviceUID(uid string) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(uid))
	if !deviceUIDPattern.MatchString(normalized) {
		return "", ErrInvalidDeviceUID
	}
	return normalized, nil
}

// ensureUIDNotController fails when a controller already uses the UID.
func ensureUIDNotController(ctx context.Context, store db.Store, uid string) error {
	_, err := store.GetControllerDeviceByUID(ctx, uid)
	if err == nil {
		return ErrDeviceUIDConflict
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// ensureUIDNotSensor fails when a sensor already uses the UID.
func ensureUIDNotSensor(ctx context.Context, store db.Store, uid string) error {
	_, err := store.GetDeviceByUID(ctx, uid)
	if err == nil {
		return ErrDeviceUIDConflict
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// Controller claim: proof of possession.
//
// The controller generates a secret (the claim token) and registers its
// SHA-256 with the API on every connection. The token itself only leaves
// the controller over BLE, during pairing, to the app of whoever is
// standing next to it. Claiming a controller requires presenting the token,
// so knowing a UID (it is the MAC address, visible to anyone nearby) is no
// longer enough to take a controller.
var (
	ErrInvalidClaimToken = errors.New("claim_token must be 24-128 characters of [A-Za-z0-9_-]")
	ErrInvalidClaimHash  = errors.New("claim_hash must be the lowercase hex SHA-256 of the claim token")
	// ErrControllerClaimNotReady: the controller hasn't registered its
	// claim hash yet (it does so right after joining Wi-Fi). Worth retrying.
	ErrControllerClaimNotReady = errors.New("controller has not registered its claim proof yet")
	// ErrControllerClaimRejected: the token doesn't match this controller.
	ErrControllerClaimRejected = errors.New("claim token does not match this controller")
	// ErrControllerClaimHashConflict: a different hash is already on file.
	// Only the owner can clear it (by restarting pairing from the app).
	ErrControllerClaimHashConflict = errors.New("controller already registered a different claim proof")
)

var (
	claimTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{24,128}$`)
	claimHashPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func hashClaimToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// verifyClaimToken checks the token against the controller's stored hash.
func verifyClaimToken(controller db.ControllerDevice, token string) error {
	if !claimTokenPattern.MatchString(token) {
		return ErrInvalidClaimToken
	}
	if !controller.ClaimHash.Valid || controller.ClaimHash.String == "" {
		return ErrControllerClaimNotReady
	}
	if subtle.ConstantTimeCompare([]byte(controller.ClaimHash.String), []byte(hashClaimToken(token))) != 1 {
		return ErrControllerClaimRejected
	}
	return nil
}
