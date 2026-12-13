//go:build e2e

package e2e

import (
	"context"
	"database/sql"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Each test here replays one attack from the security review against the
// real API, database and broker, and checks that it now fails.

// Critical: /devices/register is public and used to pass any device_uid to
// the broker with the API's admin rights. Naming the API's own account made
// the API delete itself from the broker.
func TestE2E_PublicRegistrationCannotTouchTheApiBrokerAccount(t *testing.T) {
	for _, uid := range []string{cfg.MQTTUsername, "ground-guard-api", "+", "#", "admin"} {
		status, raw := anonymous(t).do(http.MethodPost, "/devices/register", obj{
			"device_uid": uid, "name": "x", "status": "ATIVO", "mqtt_password": newDevicePassword(),
		})
		require.Equalf(t, http.StatusBadRequest, status, "%q: %s", uid, raw)
	}

	// The API still owns its broker account: a full claim, which creates a
	// broker user and delivers a command over MQTT, keeps working.
	claimController(t, newUser(t))
}

// High: knowing a controller's UID (its MAC address) used to be enough to
// take it. Now the claim needs the token the controller only hands over BLE.
func TestE2E_ControllerClaimRequiresProofOfPossession(t *testing.T) {
	uid := randomDeviceUID()
	claimToken := newDevicePassword()
	registerController(t, uid, claimToken)

	attacker := newUser(t)
	stolen := newDevicePassword()

	status, _ := attacker.api.do(http.MethodPut, "/controller-devices/claim/"+uid, nil)
	require.Equal(t, http.StatusBadRequest, status, "a claim with no proof is refused")
	status, _ = attacker.api.do(http.MethodPut, "/controller-devices/claim/"+uid, obj{"mqtt_password": stolen})
	require.Equal(t, http.StatusBadRequest, status, "the UID alone is not a proof")
	status, raw := attacker.api.do(http.MethodPut, "/controller-devices/claim/"+uid,
		obj{"mqtt_password": stolen, "claim_token": newDevicePassword()})
	require.Equal(t, http.StatusForbidden, status)
	require.Contains(t, string(raw), "claim_token_invalid")

	controller, err := store.GetControllerDeviceByUID(context.Background(), uid)
	require.NoError(t, err)
	require.False(t, controller.UserID.Valid, "the controller must still be unowned")
	_, err = connectRaw(t, uid, uid, stolen)
	require.Error(t, err, "the attacker's broker password must not have been registered")

	// The person holding the device claims it.
	owner := newUser(t)
	password := newDevicePassword()
	owner.api.expect(http.MethodPut, "/controller-devices/claim/"+uid,
		obj{"mqtt_password": password, "claim_token": claimToken}, http.StatusOK, nil)
	newFakeFirmware(t, uid, password)
}

func TestE2E_ClaimHashOnFileIsNeverReplacedByAnonymousRegistration(t *testing.T) {
	uid := randomDeviceUID()
	claimToken := newDevicePassword()
	registerController(t, uid, claimToken)

	// An impostor registering its own hash for the same UID is refused...
	impostorToken := newDevicePassword()
	status, _ := anonymous(t).do(http.MethodPost, "/controller-devices/register", obj{
		"device_uid": uid, "firmware_version": "1.0.0", "firmware_build": "1",
		"claim_hash": hashOf(impostorToken),
	})
	require.Equal(t, http.StatusConflict, status)

	// ...so its token opens nothing, and the real one still does.
	user := newUser(t)
	status, _ = user.api.do(http.MethodPut, "/controller-devices/claim/"+uid,
		obj{"mqtt_password": newDevicePassword(), "claim_token": impostorToken})
	require.Equal(t, http.StatusForbidden, status)
	user.api.expect(http.MethodPut, "/controller-devices/claim/"+uid,
		obj{"mqtt_password": newDevicePassword(), "claim_token": claimToken}, http.StatusOK, nil)
}

func TestE2E_ClaimBeforeTheControllerRegisteredItsProofAsksToRetry(t *testing.T) {
	uid := randomDeviceUID()
	anonymous(t).expect(http.MethodPost, "/controller-devices/register", obj{
		"device_uid": uid, "firmware_version": "1.0.0", "firmware_build": "1",
	}, http.StatusOK, nil)

	status, raw := newUser(t).api.do(http.MethodPut, "/controller-devices/claim/"+uid,
		obj{"mqtt_password": newDevicePassword(), "claim_token": newDevicePassword()})
	require.Equal(t, http.StatusConflict, status)
	require.Contains(t, string(raw), "claim_not_ready")
}

// High: sensors and controllers share the UID format. Registering a
// controller with a sensor's UID used to replace the sensor's broker account.
func TestE2E_ASensorUIDCannotBeHijackedThroughTheControllerFlow(t *testing.T) {
	sensorUID := randomDeviceUID()
	sensorPassword := newDevicePassword()
	anonymous(t).expect(http.MethodPost, "/devices/register", obj{
		"device_uid": sensorUID, "name": "Sensor", "status": "ATIVO", "mqtt_password": sensorPassword,
	}, http.StatusOK, nil)

	status, _ := anonymous(t).do(http.MethodPost, "/controller-devices/register", obj{
		"device_uid": sensorUID, "firmware_version": "1.0.0", "firmware_build": "1",
		"claim_hash": hashOf(newDevicePassword()),
	})
	require.Equal(t, http.StatusConflict, status, "a sensor UID can't also become a controller")

	newFakeFirmware(t, sensorUID, sensorPassword) // the sensor still logs in

	// And the reverse: a controller UID can't be registered as a sensor.
	controllerUID := randomDeviceUID()
	registerController(t, controllerUID, newDevicePassword())
	status, _ = anonymous(t).do(http.MethodPost, "/devices/register", obj{
		"device_uid": controllerUID, "name": "x", "status": "ATIVO", "mqtt_password": newDevicePassword(),
	})
	require.Equal(t, http.StatusConflict, status)
}

// Medium: the public sensor registration used to change the sensor's status
// (INATIVO blocks irrigation) and return its data to anyone with the UID.
func TestE2E_SensorRegistrationNeedsTheSensorsOwnSecretAndReturnsNoData(t *testing.T) {
	ctx := context.Background()
	uid := randomDeviceUID()
	password := newDevicePassword()

	status, raw := anonymous(t).do(http.MethodPost, "/devices/register", obj{
		"device_uid": uid, "name": "Horta", "status": "ATIVO", "mqtt_password": password,
	})
	require.Equal(t, http.StatusOK, status)
	require.JSONEq(t, `{"device_uid":"`+uid+`","registered":true}`, string(raw),
		"the sensor gets a confirmation, never readings, location or ownership")

	for name, body := range map[string]obj{
		"no password":    {"device_uid": uid, "name": "x", "status": "INATIVO"},
		"wrong password": {"device_uid": uid, "name": "x", "status": "INATIVO", "mqtt_password": newDevicePassword()},
	} {
		status, _ := anonymous(t).do(http.MethodPost, "/devices/register", body)
		require.GreaterOrEqual(t, status, 400, name)
		device, err := store.GetDeviceByUID(ctx, uid)
		require.NoError(t, err)
		require.Equal(t, "ATIVO", device.Status, "%s must not change the sensor", name)
	}
}

// Medium: what one owner configured used to follow the device to the next
// owner: schedules kept firing and the old group kept showing readings.
func TestE2E_NothingOfThePreviousOwnerSurvivesAnOwnershipChange(t *testing.T) {
	ctx := context.Background()
	previous := newUser(t)
	ctrl := claimController(t, previous)

	sensorUID := randomDeviceUID()
	sensorPassword := newDevicePassword()
	anonymous(t).expect(http.MethodPost, "/devices/register", obj{
		"device_uid": sensorUID, "name": "Horta", "status": "ATIVO", "mqtt_password": sensorPassword,
	}, http.StatusOK, nil)
	dbDevice, err := store.GetDeviceByUID(ctx, sensorUID)
	require.NoError(t, err)

	var linked obj
	previous.api.expect(http.MethodPut, "/devices/link/"+dbDevice.QrToken+"?controller_uuid="+ctrl.UUID, nil, http.StatusOK, &linked)
	deviceUUID := linked["uuid"].(string)

	var group obj
	previous.api.expect(http.MethodPost, "/device-groups", obj{"name": "Canteiro"}, http.StatusCreated, &group)
	groupUUID := group["uuid"].(string)
	previous.api.expect(http.MethodPut, "/devices/"+deviceUUID+"/group", obj{"group_uuid": groupUUID}, http.StatusOK, nil)
	previous.api.expect(http.MethodPut, "/devices/"+deviceUUID+"/location", obj{"latitude": -23.55, "longitude": -46.63}, http.StatusOK, nil)

	status, raw := previous.api.do(http.MethodPost, "/irrigation/schedules", obj{
		"device_uuid": deviceUUID, "name": "Manhã", "start_time": "06:00",
		"duration_seconds": 600, "days_of_week": "0,1,2,3,4,5,6",
	})
	require.Lessf(t, status, 300, "create schedule: %s", raw)

	scheduled := func() bool {
		schedules, err := store.ListEnabledIrrigationSchedules(ctx)
		require.NoError(t, err)
		for _, s := range schedules {
			if s.DeviceID == dbDevice.ID {
				return true
			}
		}
		return false
	}
	require.True(t, scheduled(), "the owner's schedule is active while they own the device")

	// The previous owner gives the controller up.
	previous.api.expect(http.MethodPut, "/controller-devices/unlink/"+ctrl.UUID, nil, http.StatusOK, nil)

	require.False(t, scheduled(), "their schedule must not keep watering")
	after, err := store.GetDeviceByUID(ctx, sensorUID)
	require.NoError(t, err)
	require.False(t, after.ControllerDeviceID.Valid, "the sensor leaves with the controller")
	require.False(t, after.GroupID.Valid, "and leaves the previous owner's group")
	require.False(t, after.Latitude.Valid, "and their map")

	var groupView obj
	previous.api.expect(http.MethodGet, "/device-groups/"+groupUUID, nil, http.StatusOK, &groupView)
	if devices, ok := groupView["devices"].([]any); ok {
		require.Empty(t, devices, "the old group must not show the device any more")
	}

	_, err = store.GetMqttDeviceCredential(ctx, ctrl.UID)
	require.ErrorIs(t, err, sql.ErrNoRows, "the controller's broker credential is revoked")
	eventually(t, "old broker password stops working", func() bool {
		_, err := connectRaw(t, ctrl.UID, ctrl.UID, ctrl.Password)
		return err != nil
	})
}

// A banned user's schedules must stop too, not only their logins.
func TestE2E_SchedulesOfABannedUserNeverFire(t *testing.T) {
	ctx := context.Background()
	owner := newUser(t)
	ctrl := claimController(t, owner)

	sensorUID := randomDeviceUID()
	anonymous(t).expect(http.MethodPost, "/devices/register", obj{
		"device_uid": sensorUID, "name": "Horta", "status": "ATIVO", "mqtt_password": newDevicePassword(),
	}, http.StatusOK, nil)
	dbDevice, err := store.GetDeviceByUID(ctx, sensorUID)
	require.NoError(t, err)
	var linked obj
	owner.api.expect(http.MethodPut, "/devices/link/"+dbDevice.QrToken+"?controller_uuid="+ctrl.UUID, nil, http.StatusOK, &linked)
	status, raw := owner.api.do(http.MethodPost, "/irrigation/schedules", obj{
		"device_uuid": linked["uuid"], "name": "Manhã", "start_time": "06:00",
		"duration_seconds": 600, "days_of_week": "0,1,2,3,4,5,6",
	})
	require.Lessf(t, status, 300, "create schedule: %s", raw)

	admin := newUser(t)
	makeAdmin(t, admin)
	admin.api.expect(http.MethodPut, "/admin/users/"+owner.UUID+"/ban", obj{"reason": "teste"}, http.StatusOK, nil)

	schedules, err := store.ListEnabledIrrigationSchedules(ctx)
	require.NoError(t, err)
	for _, s := range schedules {
		require.NotEqual(t, dbDevice.ID, s.DeviceID, "a banned user's schedule must not be picked up by the worker")
	}
}
