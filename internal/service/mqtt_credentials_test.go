package service_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"testing"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	devicePassword = "f3b1c9d27a5e48c0b6d1e2f3a4b5c6d7"
	claimToken     = "kT9xLm2Qw7Zr4Yb8Nc3Vd6Hs1Jf5Gp0A"
	controllerUID  = "246F28F074DC"
	sensorUID      = "AABBCCDDEEFF"
)

type recordingCreds struct {
	calls   []string
	deleted []string
	err     error
}

func (r *recordingCreds) SetDeviceCredentials(_ context.Context, uid, password string) error {
	r.calls = append(r.calls, uid+":"+password)
	return r.err
}

func (r *recordingCreds) DeleteDeviceCredentials(_ context.Context, uid string) error {
	r.deleted = append(r.deleted, uid)
	return r.err
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func claimRequest() dto.ClaimControllerDeviceRequest {
	return dto.ClaimControllerDeviceRequest{MqttPassword: devicePassword, ClaimToken: claimToken}
}

// withClaimProof is a controller that already registered its claim hash.
func withClaimProof(controller db.ControllerDevice) db.ControllerDevice {
	controller.ClaimHash = sql.NullString{String: sha(claimToken), Valid: true}
	return controller
}

func unownedController() db.ControllerDevice {
	return withClaimProof(db.ControllerDevice{ID: 9, Uuid: uuid.New(), ControllerDeviceUid: controllerUID})
}

func newControllerService(store db.Store, creds dynsec.CredentialManager) service.ControllerDeviceService {
	return service.NewControllerDeviceServiceWithCredentials(store, client.NewNoopClient(), creds)
}

// ---- Controller claim: proof of possession ----

// The owner's claim pushes the controller's secret to the broker and keeps
// only a hash of it.
func TestClaimWithValidProofSetsBrokerCredentials(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	controller := unownedController()

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(controller, nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Return(controller, nil)
	store.EXPECT().UpsertMqttDeviceCredential(gomock.Any(), db.UpsertMqttDeviceCredentialParams{
		DeviceUid:    controllerUID,
		PasswordHash: sha(devicePassword),
		Kind:         "controller",
	}).Return(db.MqttDeviceCredential{}, nil)
	store.EXPECT().GetLatestControllerDeviceConfigurationCommand(gomock.Any(), int64(9)).
		Return(db.ControllerDeviceConfigurationCommand{Uuid: uuid.New(), Status: "SENT"}, nil)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), "246f28f074dc", 42, claimRequest())

	require.NoError(t, err)
	require.Equal(t, []string{controllerUID + ":" + devicePassword}, creds.calls)
}

// The attack this closes: knowing the UID (the MAC address) used to be
// enough to take an unowned controller.
func TestClaimWithWrongTokenChangesNothing(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(unownedController(), nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().UpsertMqttDeviceCredential(gomock.Any(), gomock.Any()).Times(0)

	req := claimRequest()
	req.ClaimToken = "an-attacker-guessing-the-token-0"
	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 666, req)

	require.ErrorIs(t, err, service.ErrControllerClaimRejected)
	require.Empty(t, creds.calls)
}

func TestClaimBeforeControllerRegisteredItsProofIsRetryable(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).
		Return(db.ControllerDevice{ID: 9, ControllerDeviceUid: controllerUID}, nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Times(0)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())

	require.ErrorIs(t, err, service.ErrControllerClaimNotReady)
	require.Empty(t, creds.calls)
}

func TestClaimRejectsMalformedSecretsBeforeAnyLookup(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl) // no calls expected
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	sut := newControllerService(store, creds)

	for _, pw := range []string{"", "short", "has spaces and is long enough!!", "ç" + devicePassword} {
		req := claimRequest()
		req.MqttPassword = pw
		_, _, err := sut.ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, req)
		require.ErrorIs(t, err, service.ErrInvalidMqttPassword, pw)
	}
	require.Empty(t, creds.calls)
}

func TestClaimRejectsMalformedClaimToken(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(unownedController(), nil).Times(2)
	sut := newControllerService(store, &recordingCreds{})

	for _, token := range []string{"", "short"} {
		req := claimRequest()
		req.ClaimToken = token
		_, _, err := sut.ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, req)
		require.ErrorIs(t, err, service.ErrInvalidClaimToken)
	}
}

// Someone else's controller: refused even with the right token, before any
// credential change.
func TestClaimOfForeignControllerNeverTouchesCredentials(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}

	foreign := unownedController()
	foreign.UserID = sql.NullInt64{Int64: 7, Valid: true}
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(foreign, nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Times(0)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())

	require.ErrorIs(t, err, service.ErrControllerDeviceConflict)
	require.Empty(t, creds.calls)
}

func TestClaimLostToAConcurrentClaimIsAConflict(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(unownedController(), nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Return(db.ControllerDevice{}, sql.ErrNoRows)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())

	require.ErrorIs(t, err, service.ErrControllerDeviceConflict)
	require.Empty(t, creds.calls)
}

// A UID whose broker account belongs to a sensor can't be taken over
// through the controller flow.
func TestClaimNeverOverwritesASensorCredential(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	controller := unownedController()

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(controller, nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Return(controller, nil)
	// The upsert only replaces a credential of the same kind: no row back.
	store.EXPECT().UpsertMqttDeviceCredential(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, sql.ErrNoRows)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())

	require.ErrorIs(t, err, service.ErrDeviceUIDConflict)
	require.Empty(t, creds.calls, "the broker must not be touched")
}

func TestClaimFailsWhenBrokerIsUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{err: dynsec.ErrUnavailable}
	controller := unownedController()

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(controller, nil)
	store.EXPECT().ClaimControllerDeviceByUID(gomock.Any(), gomock.Any()).Return(controller, nil)
	store.EXPECT().UpsertMqttDeviceCredential(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, nil)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())
	require.ErrorIs(t, err, service.ErrMqttUnavailable)
}

// ---- Controller self-registration: claim hash ----

func controllerRegistration(claimHash string) dto.RegisterControllerDeviceRequest {
	return dto.RegisterControllerDeviceRequest{DeviceUid: controllerUID, FirmwareVersion: "1.0.0", FirmwareBuild: "1", ClaimHash: claimHash}
}

func registeredController(claimHash string) db.ControllerDevice {
	c := db.ControllerDevice{ID: 9, ControllerDeviceUid: controllerUID, FirmwareVersion: "1.0.0", FirmwareBuild: sql.NullString{String: "1", Valid: true}}
	if claimHash != "" {
		c.ClaimHash = sql.NullString{String: claimHash, Valid: true}
	}
	return c
}

func TestRegisterRecordsTheFirstClaimHash(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	hash := sha(claimToken)

	store.EXPECT().GetDeviceByUID(gomock.Any(), controllerUID).Return(db.Device{}, sql.ErrNoRows)
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(registeredController(""), nil)
	store.EXPECT().SetControllerDeviceClaimHashIfAbsent(gomock.Any(), db.SetControllerDeviceClaimHashIfAbsentParams{
		ID: 9, ClaimHash: sql.NullString{String: hash, Valid: true},
	}).Return(registeredController(hash), nil)

	got, err := newControllerService(store, &recordingCreds{}).RegisterControllerDevice(context.Background(), controllerRegistration(hash))
	require.NoError(t, err)
	require.Equal(t, hash, got.ClaimHash.String)
}

func TestRegisterWithTheSameClaimHashIsIdempotent(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	hash := sha(claimToken)

	store.EXPECT().GetDeviceByUID(gomock.Any(), controllerUID).Return(db.Device{}, sql.ErrNoRows)
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(registeredController(hash), nil)
	store.EXPECT().SetControllerDeviceClaimHashIfAbsent(gomock.Any(), gomock.Any()).Times(0)

	_, err := newControllerService(store, &recordingCreds{}).RegisterControllerDevice(context.Background(), controllerRegistration(hash))
	require.NoError(t, err)
}

// Unauthenticated route: a second, different hash is an impostor (or a
// wiped device) and must never replace the one on file.
func TestRegisterNeverReplacesAnExistingClaimHash(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)

	store.EXPECT().GetDeviceByUID(gomock.Any(), controllerUID).Return(db.Device{}, sql.ErrNoRows)
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(registeredController(sha(claimToken)), nil)
	store.EXPECT().SetControllerDeviceClaimHashIfAbsent(gomock.Any(), gomock.Any()).Times(0)

	_, err := newControllerService(store, &recordingCreds{}).RegisterControllerDevice(context.Background(), controllerRegistration(sha("another-token-entirely-0123456789")))
	require.ErrorIs(t, err, service.ErrControllerClaimHashConflict)
}

func TestRegisterRejectsMalformedClaimHash(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl) // no calls expected
	mockdb.ExpectTx(store)

	for _, hash := range []string{"abc", sha(claimToken) + "00", "ZZ" + sha(claimToken)[2:]} {
		_, err := newControllerService(store, &recordingCreds{}).RegisterControllerDevice(context.Background(), controllerRegistration(hash))
		require.ErrorIs(t, err, service.ErrInvalidClaimHash, hash)
	}
}

func TestRegisterControllerRefusesAUIDThatIsASensor(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)

	store.EXPECT().GetDeviceByUID(gomock.Any(), controllerUID).Return(db.Device{DeviceUid: controllerUID}, nil)
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), gomock.Any()).Times(0)

	_, err := newControllerService(store, &recordingCreds{}).RegisterControllerDevice(context.Background(), controllerRegistration(""))
	require.ErrorIs(t, err, service.ErrDeviceUIDConflict)
}

// ---- Pairing restart and unlink ----

func TestOnlyTheOwnerCanRestartPairing(t *testing.T) {
	for name, owner := range map[string]sql.NullInt64{
		"unowned":       {},
		"another owner": {Int64: 7, Valid: true},
	} {
		ctrl := gomock.NewController(t)
		store := mockdb.NewMockStore(ctrl)
		mockdb.ExpectTx(store)
		controller := unownedController()
		controller.UserID = owner
		store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(controller, nil)
		store.EXPECT().ClearControllerDeviceClaimHash(gomock.Any(), gomock.Any()).Times(0)

		_, err := newControllerService(store, &recordingCreds{}).TriggerControllerDevicePairing(context.Background(), controllerUID, 42)
		require.ErrorIs(t, err, service.ErrControllerDeviceConflict, name)
	}
}

func TestOwnerRestartingPairingForgetsTheClaimProof(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	controller := unownedController()
	controller.UserID = sql.NullInt64{Int64: 42, Valid: true}
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(controller, nil)
	store.EXPECT().ClearControllerDeviceClaimHash(gomock.Any(), int64(9)).Return(nil)

	_, err := newControllerService(store, &recordingCreds{}).TriggerControllerDevicePairing(context.Background(), controllerUID, 42)
	require.NoError(t, err)
}

func TestUnlinkingControllerLeavesNothingOfThePreviousOwner(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	controller := db.ControllerDevice{ID: 9, Uuid: uuid.New(), ControllerDeviceUid: controllerUID}
	id := sql.NullInt64{Int64: 9, Valid: true}

	gomock.InOrder(
		store.EXPECT().UnlinkControllerDeviceFromUser(gomock.Any(), gomock.Any()).Return(controller, nil),
		store.EXPECT().ExistsActiveIrrigationForController(gomock.Any(), id).Return(false, nil),
		// Schedules go while the sensors are still attached (the query
		// finds them through the controller).
		store.EXPECT().DeleteIrrigationSchedulesForController(gomock.Any(), id).Return(nil),
		store.EXPECT().DeleteIrrigationPreferencesForController(gomock.Any(), id).Return(nil),
		// The next owner starts with nobody else on the controller.
		store.EXPECT().DeleteControllerInvitesForController(gomock.Any(), id.Int64).Return(nil),
		store.EXPECT().DeleteControllerMembersForController(gomock.Any(), id.Int64).Return(nil),
		store.EXPECT().DetachDevicesFromController(gomock.Any(), id).
			Return([]db.DetachDevicesFromControllerRow{{ID: 1, DeviceUid: sensorUID}}, nil),
	)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), sensorUID).Return(nil)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), controllerUID).Return(nil)

	_, err := newControllerService(store, creds).UnlinkControllerDeviceFromUser(context.Background(), controller.Uuid, 42)

	require.NoError(t, err)
	require.ElementsMatch(t, []string{sensorUID, controllerUID}, creds.deleted)
}

// ---- Sensor registration ----

func sensorRegistration() dto.CreateDeviceRequest {
	return dto.CreateDeviceRequest{DeviceUid: sensorUID, Name: "s", Status: "ATIVO", MqttPassword: devicePassword}
}

func expectNotAController(store *mockdb.MockStore) {
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), sensorUID).Return(db.ControllerDevice{}, sql.ErrNoRows)
}

func expectExistingSensorUpdated(store *mockdb.MockStore) {
	store.EXPECT().GetDeviceByUID(gomock.Any(), sensorUID).Return(db.Device{DeviceUid: sensorUID}, nil)
	store.EXPECT().UpdateDeviceRegistration(gomock.Any(), gomock.Any()).Return(db.Device{DeviceUid: sensorUID}, nil)
}

func expectSensorUntouched(store *mockdb.MockStore) {
	store.EXPECT().GetDeviceByUID(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().CreateDevice(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().UpdateDeviceRegistration(gomock.Any(), gomock.Any()).Times(0)
}

func TestSensorFirstPasswordWins(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	expectNotAController(store)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), db.CreateMqttDeviceCredentialIfAbsentParams{
		DeviceUid: sensorUID, PasswordHash: sha(devicePassword), Kind: "sensor",
	}).Return(db.MqttDeviceCredential{}, nil)
	expectExistingSensorUpdated(store)

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), sensorRegistration())
	require.NoError(t, err)
	require.Equal(t, []string{sensorUID + ":" + devicePassword}, creds.calls)
}

func TestSensorSamePasswordAgainIsReapplied(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	expectNotAController(store)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, sql.ErrNoRows)
	store.EXPECT().GetMqttDeviceCredential(gomock.Any(), sensorUID).
		Return(db.MqttDeviceCredential{PasswordHash: sha(devicePassword), Kind: "sensor"}, nil)
	expectExistingSensorUpdated(store)

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), sensorRegistration())
	require.NoError(t, err)
	require.Len(t, creds.calls, 1)
}

// The status change (INATIVO blocks irrigation) and the device data used to
// be reachable by anyone who knew the UID. Now the wrong password changes
// and reads nothing.
func TestSensorDifferentPasswordChangesNothing(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	expectNotAController(store)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, sql.ErrNoRows)
	store.EXPECT().GetMqttDeviceCredential(gomock.Any(), sensorUID).
		Return(db.MqttDeviceCredential{PasswordHash: sha("someone-else-was-here-first-xx"), Kind: "sensor"}, nil)
	expectSensorUntouched(store)

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), sensorRegistration())
	require.ErrorIs(t, err, service.ErrMqttCredentialConflict)
	require.Empty(t, creds.calls, "a takeover attempt must never reach the broker")
}

func TestSensorWithoutPasswordIsRefused(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl) // no calls expected
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	req := sensorRegistration()
	req.MqttPassword = ""

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), req)
	require.ErrorIs(t, err, service.ErrInvalidMqttPassword)
	require.Empty(t, creds.calls)
}

// The critical one: a free-form UID used to reach the broker with the API's
// admin rights, where "ground-guard-api" named the API's own account.
func TestSensorRegistrationOnlyAcceptsHardwareUIDs(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl) // no calls expected
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}

	for _, uid := range []string{"ground-guard-api", "+", "#", "AABBCCDDEEF", "AABBCCDDEEFFA", "AABBCCDDEEFG", "../AABBCCDDEE", "AABB CCDDEEF"} {
		req := sensorRegistration()
		req.DeviceUid = uid
		_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), req)
		require.ErrorIs(t, err, service.ErrInvalidDeviceUID, uid)
	}
	require.Empty(t, creds.calls)
	require.Empty(t, creds.deleted)
}

func TestSensorRegistrationRefusesAUIDThatIsAController(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), sensorUID).Return(db.ControllerDevice{ControllerDeviceUid: sensorUID}, nil)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), gomock.Any()).Times(0)
	expectSensorUntouched(store)

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), sensorRegistration())
	require.ErrorIs(t, err, service.ErrDeviceUIDConflict)
	require.Empty(t, creds.calls)
}

func TestSensorNeverTakesOverAControllerCredential(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	expectNotAController(store)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, sql.ErrNoRows)
	// Same password hash, but the account belongs to a controller.
	store.EXPECT().GetMqttDeviceCredential(gomock.Any(), sensorUID).
		Return(db.MqttDeviceCredential{PasswordHash: sha(devicePassword), Kind: "controller"}, nil)
	expectSensorUntouched(store)

	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), sensorRegistration())
	require.ErrorIs(t, err, service.ErrDeviceUIDConflict)
	require.Empty(t, creds.calls)
}

func TestSensorUIDIsNormalizedToUppercase(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	expectNotAController(store)
	store.EXPECT().CreateMqttDeviceCredentialIfAbsent(gomock.Any(), gomock.Any()).Return(db.MqttDeviceCredential{}, nil)
	expectExistingSensorUpdated(store)

	req := sensorRegistration()
	req.DeviceUid = " aabbccddeeff "
	_, err := service.NewDeviceService(store, creds).RegisterDevice(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, []string{sensorUID + ":" + devicePassword}, creds.calls)
}

// ---- Sensor unlink ----

func TestUnlinkingSensorRemovesSchedulesAndBrokerAccount(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	id := uuid.New()
	store.EXPECT().UnlinkDeviceFromUserController(gomock.Any(), gomock.Any()).Return(db.Device{ID: 5, Uuid: id, DeviceUid: sensorUID}, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), int64(5)).Return(false, nil)
	store.EXPECT().DeleteIrrigationSchedulesForDevice(gomock.Any(), int64(5)).Return(nil)
	store.EXPECT().DeleteIrrigationPreferenceByDeviceId(gomock.Any(), int64(5)).Return(nil)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), sensorUID).Return(nil)

	_, err := service.NewDeviceService(store, creds).UnlinkDeviceFromControllerDevice(context.Background(), id, 42)
	require.NoError(t, err)
	require.Equal(t, []string{sensorUID}, creds.deleted)
}

func TestUnlinkFailsIfCredentialResetFails(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().UnlinkDeviceFromUserController(gomock.Any(), gomock.Any()).Return(db.Device{ID: 5, DeviceUid: sensorUID}, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), int64(5)).Return(false, nil)
	store.EXPECT().DeleteIrrigationSchedulesForDevice(gomock.Any(), int64(5)).Return(nil)
	store.EXPECT().DeleteIrrigationPreferenceByDeviceId(gomock.Any(), int64(5)).Return(nil)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), gomock.Any()).Return(errors.New("db down"))

	_, err := service.NewDeviceService(store, &recordingCreds{}).UnlinkDeviceFromControllerDevice(context.Background(), uuid.New(), 42)
	require.Error(t, err)
}

// Unlinking revokes the sensor's broker account, after which no STOP can
// reach it: while it is irrigating the unlink is refused and nothing changes.
func TestUnlinkingIrrigatingSensorIsRefused(t *testing.T) {
	for name, device := range map[string]db.Device{
		"active record":          {ID: 5, DeviceUid: sensorUID},
		"device says irrigating": {ID: 5, DeviceUid: sensorUID, IsOnline: true, IsIrrigating: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			store := mockdb.NewMockStore(ctrl)
			mockdb.ExpectTx(store)
			creds := &recordingCreds{}
			store.EXPECT().UnlinkDeviceFromUserController(gomock.Any(), gomock.Any()).Return(device, nil)
			store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), int64(5)).Return(!device.IsIrrigating, nil)
			store.EXPECT().DeleteIrrigationSchedulesForDevice(gomock.Any(), gomock.Any()).Times(0)

			_, err := service.NewDeviceService(store, creds).UnlinkDeviceFromControllerDevice(context.Background(), uuid.New(), 42)
			require.ErrorIs(t, err, service.ErrStopIrrigationFirst)
			require.Empty(t, creds.deleted)
		})
	}
}

func TestUnlinkingControllerWithIrrigatingSensorIsRefused(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{}
	controller := db.ControllerDevice{ID: 9, Uuid: uuid.New(), ControllerDeviceUid: controllerUID}
	id := sql.NullInt64{Int64: 9, Valid: true}

	store.EXPECT().UnlinkControllerDeviceFromUser(gomock.Any(), gomock.Any()).Return(controller, nil)
	store.EXPECT().ExistsActiveIrrigationForController(gomock.Any(), id).Return(true, nil)
	store.EXPECT().DeleteIrrigationSchedulesForController(gomock.Any(), gomock.Any()).Times(0)

	_, err := newControllerService(store, creds).UnlinkControllerDeviceFromUser(context.Background(), controller.Uuid, 42)
	require.ErrorIs(t, err, service.ErrStopIrrigationFirst)
	require.Empty(t, creds.deleted)
}

// ---- Atomicity ----

// The broker being unreachable must fail the unlink (and, in the real
// store, roll the database steps back): a controller that belongs to nobody
// but can still log in is the worst outcome.
func TestUnlinkingControllerFailsAsAWholeWhenTheBrokerIsUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	creds := &recordingCreds{err: dynsec.ErrUnavailable}
	controller := db.ControllerDevice{ID: 9, Uuid: uuid.New(), ControllerDeviceUid: controllerUID}
	id := sql.NullInt64{Int64: 9, Valid: true}

	store.EXPECT().UnlinkControllerDeviceFromUser(gomock.Any(), gomock.Any()).Return(controller, nil)
	store.EXPECT().ExistsActiveIrrigationForController(gomock.Any(), id).Return(false, nil)
	store.EXPECT().DeleteIrrigationSchedulesForController(gomock.Any(), id).Return(nil)
	store.EXPECT().DeleteIrrigationPreferencesForController(gomock.Any(), id).Return(nil)
	store.EXPECT().DeleteControllerInvitesForController(gomock.Any(), id.Int64).Return(nil)
	store.EXPECT().DeleteControllerMembersForController(gomock.Any(), id.Int64).Return(nil)
	store.EXPECT().DetachDevicesFromController(gomock.Any(), id).Return(nil, nil)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), controllerUID).Return(nil)

	got, err := newControllerService(store, creds).UnlinkControllerDeviceFromUser(context.Background(), controller.Uuid, 42)

	require.ErrorIs(t, err, service.ErrMqttUnavailable)
	require.Nil(t, got)
}

// The transaction itself failing (connection lost, serialization error)
// reaches the caller instead of being logged and forgotten.
func TestClaimReportsATransactionFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	creds := &recordingCreds{}
	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), controllerUID).Return(unownedController(), nil)
	store.EXPECT().ExecTx(gomock.Any(), gomock.Any()).Return(sql.ErrConnDone)

	_, _, err := newControllerService(store, creds).ClaimControllerDeviceByUID(context.Background(), controllerUID, 42, claimRequest())

	require.ErrorIs(t, err, sql.ErrConnDone)
	require.Empty(t, creds.calls)
}
