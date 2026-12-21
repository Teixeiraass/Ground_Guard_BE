package service

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/mqtt"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
	"github.com/Teixeiraass/ground_guard_be/mqtt/publisher"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
)

var (
	ErrInvalidControllerDeviceUID = errors.New("device_uid must contain exactly 12 hexadecimal characters")
	ErrControllerDeviceConflict   = errors.New("controller device is already linked to another user")
)

var controllerDeviceUIDPattern = regexp.MustCompile(`^[0-9A-Fa-f]{12}$`)

type ControllerDeviceService interface {
	CreateControllerDevice(ctx context.Context, req dto.CreateControllerDeviceRequest, userID int64) (*db.ControllerDevice, error)
	RegisterControllerDevice(ctx context.Context, req dto.RegisterControllerDeviceRequest) (*db.ControllerDevice, error)
	GetControllerDevice(ctx context.Context, controllerDeviceUUID uuid.UUID, userID int64) (*db.ControllerDevice, error)
	ListControllerDevices(ctx context.Context, userID int64, limit int32, offset int32) ([]db.ControllerDevice, error)
	GetControllerDeviceByUID(ctx context.Context, uid string) (*db.ControllerDevice, error)
	// mqttPassword is the broker secret the controller generated and handed
	// to the app over BLE; empty keeps the current one.
	ClaimControllerDeviceByUID(ctx context.Context, uid string, userID int64, req dto.ClaimControllerDeviceRequest) (*db.ControllerDevice, *dto.ControllerDeviceConfigurationResponse, error)
	TriggerControllerDevicePairing(ctx context.Context, uid string, userID int64) (*db.ControllerDevice, error)
	UnlinkControllerDeviceFromUser(ctx context.Context, controllerDeviceUUID uuid.UUID, userID int64) (*db.ControllerDevice, error)
	UpdateNameControllerDevice(ctx context.Context, controllerDeviceUUID uuid.UUID, name string, userID int64) (*db.ControllerDevice, error)
}

type controllerDeviceService struct {
	store      db.Store
	mqttClient client.Client
	creds      dynsec.CredentialManager
}

func NewControllerDeviceService(store db.Store, mqttClients ...client.Client) ControllerDeviceService {
	mqttClient := client.NewNoopClient()
	if len(mqttClients) > 0 && mqttClients[0] != nil {
		mqttClient = mqttClients[0]
	}
	return NewControllerDeviceServiceWithCredentials(store, mqttClient, dynsec.NewManager(mqttClient))
}

func NewControllerDeviceServiceWithCredentials(store db.Store, mqttClient client.Client, creds dynsec.CredentialManager) ControllerDeviceService {
	if mqttClient == nil {
		mqttClient = client.NewNoopClient()
	}
	if creds == nil {
		creds = dynsec.Noop{}
	}
	return &controllerDeviceService{store: store, mqttClient: mqttClient, creds: creds}
}

func (s *controllerDeviceService) createControllerDevice(ctx context.Context, req dto.CreateControllerDeviceRequest, userID sql.NullInt64) (*db.ControllerDevice, error) {
	arg := db.CreateControllerDeviceParams{
		ControllerDeviceUid: req.DeviceUid,
		Name:                req.Name,
		FirmwareVersion:     req.FirmwareVersion,
		FirmwareBuild:       util.ToNullString(req.FirmwareBuild),
		IpAddress:           util.ToInet(req.IpAddress),
		WifiSsid:            util.ToNullString(req.WifiSsid),
		LastSeen: sql.NullTime{
			Time:  time.Now(),
			Valid: true,
		},
		UserID: userID,
	}

	controllerDevice, err := s.store.CreateControllerDevice(ctx, arg)
	if err != nil {
		if _, unique := util.UniqueViolation(err); unique {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}

	return &controllerDevice, nil
}

func (s *controllerDeviceService) CreateControllerDevice(ctx context.Context, req dto.CreateControllerDeviceRequest, userID int64) (*db.ControllerDevice, error) {
	uid := strings.ToUpper(strings.TrimSpace(req.DeviceUid))
	if controllerDeviceUIDPattern.MatchString(uid) {
		req.DeviceUid = uid
	}
	return s.createControllerDevice(ctx, req, sql.NullInt64{Int64: userID, Valid: true})
}

func normalizeControllerDeviceUID(uid string) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(uid))
	if !controllerDeviceUIDPattern.MatchString(normalized) {
		return "", ErrInvalidControllerDeviceUID
	}
	return normalized, nil
}

func (s *controllerDeviceService) RegisterControllerDevice(ctx context.Context, req dto.RegisterControllerDeviceRequest) (*db.ControllerDevice, error) {
	uid, err := normalizeControllerDeviceUID(req.DeviceUid)
	if err != nil {
		return nil, err
	}
	if req.ClaimHash != "" && !claimHashPattern.MatchString(req.ClaimHash) {
		return nil, ErrInvalidClaimHash
	}
	if err := ensureUIDNotSensor(ctx, s.store, uid); err != nil {
		return nil, err
	}
	controllerDevice, err := s.registerControllerDevice(ctx, uid, req)
	if err != nil {
		return nil, err
	}
	return s.recordClaimHash(ctx, *controllerDevice, req.ClaimHash)
}

// recordClaimHash stores the controller's proof-of-possession hash. The
// first one wins: this route is unauthenticated, so a later, different hash
// is refused rather than trusted. Only the owner can clear it.
func (s *controllerDeviceService) recordClaimHash(ctx context.Context, controllerDevice db.ControllerDevice, claimHash string) (*db.ControllerDevice, error) {
	if claimHash == "" {
		return &controllerDevice, nil
	}
	if controllerDevice.ClaimHash.Valid {
		if subtle.ConstantTimeCompare([]byte(controllerDevice.ClaimHash.String), []byte(claimHash)) != 1 {
			return nil, ErrControllerClaimHashConflict
		}
		return &controllerDevice, nil
	}

	updated, err := s.store.SetControllerDeviceClaimHashIfAbsent(ctx, db.SetControllerDeviceClaimHashIfAbsentParams{
		ID:        controllerDevice.ID,
		ClaimHash: sql.NullString{String: claimHash, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		// Someone registered a hash between our read and write.
		current, getErr := s.store.GetControllerDeviceByUID(ctx, controllerDevice.ControllerDeviceUid)
		if getErr != nil {
			return nil, getErr
		}
		if !current.ClaimHash.Valid || subtle.ConstantTimeCompare([]byte(current.ClaimHash.String), []byte(claimHash)) != 1 {
			return nil, ErrControllerClaimHashConflict
		}
		return &current, nil
	}
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (s *controllerDeviceService) registerControllerDevice(ctx context.Context, uid string, req dto.RegisterControllerDeviceRequest) (*db.ControllerDevice, error) {
	existing, err := s.store.GetControllerDeviceByUID(ctx, uid)
	if err == nil {
		// This endpoint is unauthenticated, so it may only set the version
		// of an unclaimed controller. Owned controllers report their
		// version over MQTT telemetry instead.
		if existing.UserID.Valid ||
			(existing.FirmwareVersion == req.FirmwareVersion &&
				existing.FirmwareBuild.String == req.FirmwareBuild) {
			return &existing, nil
		}
		updated, err := s.store.UpdateControllerDeviceFirmware(ctx, db.UpdateControllerDeviceFirmwareParams{
			ID:              existing.ID,
			FirmwareVersion: req.FirmwareVersion,
			FirmwareBuild:   sql.NullString{String: req.FirmwareBuild, Valid: req.FirmwareBuild != ""},
		})
		if err != nil {
			return nil, err
		}
		return &updated, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		name := req.Name
		if name == "" {
			name = fmt.Sprintf("ground_guard_%s", uid)
		}
		controllerDevice, createErr := s.createControllerDevice(ctx, dto.CreateControllerDeviceRequest{
			DeviceUid:       uid,
			Name:            name,
			FirmwareVersion: req.FirmwareVersion,
			FirmwareBuild:   req.FirmwareBuild,
		}, sql.NullInt64{})
		if errors.Is(createErr, ErrAlreadyExists) {
			existing, getErr := s.store.GetControllerDeviceByUID(ctx, uid)
			if getErr != nil {
				return nil, getErr
			}
			return &existing, nil
		}
		return controllerDevice, createErr
	}
	return nil, err
}

func (s *controllerDeviceService) GetControllerDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.ControllerDevice, error) {
	controllerDevice, err := s.store.GetControllerDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}

	// Members of the property see it too.
	role, err := controllerRole(ctx, s.store, controllerDevice, userID)
	if err != nil {
		return nil, err
	}
	if role == "" {
		return nil, ErrDeviceNotOwned
	}

	return &controllerDevice, nil
}

// ownedControllerDevice is GetControllerDevice for what only the owner may
// do (rename, unlink, share).
func (s *controllerDeviceService) ownedControllerDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.ControllerDevice, error) {
	controllerDevice, err := s.store.GetControllerDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}
	if !controllerDevice.UserID.Valid || controllerDevice.UserID.Int64 != userID {
		return nil, ErrDeviceNotOwned
	}
	return &controllerDevice, nil
}

func (s *controllerDeviceService) ListControllerDevices(ctx context.Context, userID int64, limit int32, offset int32) ([]db.ControllerDevice, error) {
	arg := db.ListControllerDevicesParams{
		UserID: sql.NullInt64{
			Int64: userID,
			Valid: true,
		},
		Limit:  limit,
		Offset: offset,
	}

	return s.store.ListControllerDevices(ctx, arg)
}

func (s *controllerDeviceService) GetControllerDeviceByUID(ctx context.Context, uid string) (*db.ControllerDevice, error) {
	normalizedUID, err := normalizeControllerDeviceUID(uid)
	if err != nil {
		return nil, err
	}
	controllerDevice, err := s.store.GetControllerDeviceByUID(ctx, normalizedUID)
	if err != nil {
		return nil, err
	}
	return &controllerDevice, nil
}

// ClaimControllerDeviceByUID links a controller to the user. Knowing the UID
// is not enough: the caller must present the claim token the controller
// handed over BLE (proof of standing next to it) and the broker password it
// generated. Everything is verified before anything is changed.
func (s *controllerDeviceService) ClaimControllerDeviceByUID(ctx context.Context, uid string, userID int64, req dto.ClaimControllerDeviceRequest) (*db.ControllerDevice, *dto.ControllerDeviceConfigurationResponse, error) {
	normalizedUID, err := normalizeControllerDeviceUID(uid)
	if err != nil {
		return nil, nil, err
	}
	if err := validateMqttPassword(req.MqttPassword); err != nil {
		return nil, nil, err
	}

	existing, err := s.store.GetControllerDeviceByUID(ctx, normalizedUID)
	if err != nil {
		return nil, nil, err
	}
	if existing.UserID.Valid && existing.UserID.Int64 != userID {
		return nil, nil, ErrControllerDeviceConflict
	}
	if err := verifyClaimToken(existing, req.ClaimToken); err != nil {
		return nil, nil, err
	}

	// Ownership and the broker account change together. The broker call
	// comes last, inside the transaction: if it fails, the claim is rolled
	// back and the controller stays exactly as it was, instead of ending
	// up owned by someone whose controller can never log in.
	var controllerDevice db.ControllerDevice
	err = s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		controllerDevice, err = q.ClaimControllerDeviceByUID(ctx, db.ClaimControllerDeviceByUIDParams{
			ControllerDeviceUid: normalizedUID,
			UserID:              sql.NullInt64{Int64: userID, Valid: true},
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// Claimed by someone else between the check and the update.
				return ErrControllerDeviceConflict
			}
			return err
		}
		return setMqttCredentials(ctx, q, s.creds, controllerDevice.ControllerDeviceUid, req.MqttPassword)
	})
	if err != nil {
		return nil, nil, err
	}

	configuration, err := s.ensureControllerConfiguration(ctx, controllerDevice)
	if err != nil {
		return nil, nil, err
	}
	return &controllerDevice, configuration, nil
}

// TriggerControllerDevicePairing lets the owner (and only the owner) put
// the controller back in BLE pairing mode. It also forgets the stored claim
// proof, so a controller whose memory was wiped (and so generated a new
// claim token) can register it again; nobody else can claim it meanwhile,
// because it stays linked to its owner.
func (s *controllerDeviceService) TriggerControllerDevicePairing(ctx context.Context, uid string, userID int64) (*db.ControllerDevice, error) {
	normalizedUID, err := normalizeControllerDeviceUID(uid)
	if err != nil {
		return nil, err
	}
	controllerDevice, err := s.store.GetControllerDeviceByUID(ctx, normalizedUID)
	if err != nil {
		return nil, err
	}
	if !controllerDevice.UserID.Valid || controllerDevice.UserID.Int64 != userID {
		return nil, ErrControllerDeviceConflict
	}

	if err := s.store.ClearControllerDeviceClaimHash(ctx, controllerDevice.ID); err != nil {
		return nil, err
	}

	// Best effort: a controller that lost its broker credentials can't be
	// reached over MQTT, and opens its pairing window by itself.
	if _, noop := s.mqttClient.(*client.NoopClient); !noop {
		payload, err := mqtt.NewPairingStartCommand(uuid.New().String())
		if err != nil {
			return nil, err
		}
		if err := publisher.PublishCommand(s.mqttClient, controllerDevice.ControllerDeviceUid, payload); err != nil {
			log.Printf("pairing start not delivered to controller %s: %v", controllerDevice.ControllerDeviceUid, err)
		}
	}

	return &controllerDevice, nil
}

func (s *controllerDeviceService) ensureControllerConfiguration(ctx context.Context, controllerDevice db.ControllerDevice) (*dto.ControllerDeviceConfigurationResponse, error) {
	command, err := s.store.GetLatestControllerDeviceConfigurationCommand(ctx, controllerDevice.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil && command.Status != "FAILED" {
		return &dto.ControllerDeviceConfigurationResponse{Status: command.Status, CommandID: command.Uuid}, nil
	}

	command, err = s.store.CreateControllerDeviceConfigurationCommand(ctx, db.CreateControllerDeviceConfigurationCommandParams{
		ControllerDeviceID: controllerDevice.ID,
		Action:             mqtt.ConfigureControllerAction,
		Timezone:           "America/Sao_Paulo",
	})
	if err != nil {
		if strings.Contains(err.Error(), "unique_violation") {
			command, getErr := s.store.GetLatestControllerDeviceConfigurationCommand(ctx, controllerDevice.ID)
			if getErr != nil {
				return nil, getErr
			}
			return &dto.ControllerDeviceConfigurationResponse{Status: command.Status, CommandID: command.Uuid}, nil
		}
		return nil, err
	}

	status := "PENDING"
	var publishErr error
	if _, noop := s.mqttClient.(*client.NoopClient); noop {
		publishErr = errors.New("mqtt client is disabled")
	} else {
		payload, marshalErr := mqtt.NewControllerConfigurationCommand(command.Uuid.String(), controllerDevice.Uuid.String(), command.Timezone)
		if marshalErr != nil {
			publishErr = marshalErr
		} else {
			publishErr = publisher.PublishCommand(s.mqttClient, controllerDevice.ControllerDeviceUid, payload)
		}
	}
	if publishErr == nil {
		status = "SENT"
	} else {
		_, updateErr := s.store.MarkControllerDeviceConfigurationAttempt(ctx, db.MarkControllerDeviceConfigurationAttemptParams{
			Uuid:          command.Uuid,
			NextAttemptAt: sql.NullTime{Time: time.Now().Add(time.Minute), Valid: true},
			Status:        status,
			ErrorMessage:  sql.NullString{String: publishErr.Error(), Valid: true},
		})
		if updateErr != nil {
			return nil, updateErr
		}
		return &dto.ControllerDeviceConfigurationResponse{Status: status, CommandID: command.Uuid}, nil
	}

	command, err = s.store.MarkControllerDeviceConfigurationAttempt(ctx, db.MarkControllerDeviceConfigurationAttemptParams{
		Uuid:          command.Uuid,
		NextAttemptAt: sql.NullTime{Time: time.Now().Add(time.Minute), Valid: true},
		Status:        status,
	})
	if err != nil {
		return nil, err
	}
	return &dto.ControllerDeviceConfigurationResponse{Status: command.Status, CommandID: command.Uuid}, nil
}

// UnlinkControllerDeviceFromUser removes the controller from the account and
// everything the account had attached to it: its sensors are detached (with
// their groups and map positions), the schedules are deleted and the broker
// accounts are revoked. The next owner starts from a clean device and the
// previous one keeps no way to reach it.
//
// It is one transaction, with the broker revocations as its last step: if
// the broker can't be reached nothing is changed, rather than leaving a
// controller that no longer belongs to anyone but can still log in.
func (s *controllerDeviceService) UnlinkControllerDeviceFromUser(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.ControllerDevice, error) {
	var controllerDevice db.ControllerDevice
	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		controllerDevice, err = releaseController(ctx, q, s.creds, deviceUUID, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &controllerDevice, nil
}

// releaseController takes the controller off the user's account inside the
// caller's transaction, with everything attached to it. Shared by unlinking
// one controller and by deleting the account.
func releaseController(ctx context.Context, q db.Querier, creds dynsec.CredentialManager, deviceUUID uuid.UUID, userID int64) (db.ControllerDevice, error) {
	controllerDevice, err := q.UnlinkControllerDeviceFromUser(ctx, db.UnlinkControllerDeviceFromUserParams{
		Uuid:   deviceUUID,
		UserID: sql.NullInt64{Int64: userID, Valid: true},
	})
	if err != nil {
		return controllerDevice, err
	}

	id := sql.NullInt64{Int64: controllerDevice.ID, Valid: true}
	// Same reason as for a single sensor: once the accounts are
	// revoked an open valve can no longer be closed from here.
	irrigating, err := q.ExistsActiveIrrigationForController(ctx, id)
	if err != nil {
		return controllerDevice, err
	}
	if irrigating {
		return controllerDevice, ErrStopIrrigationFirst
	}
	// Schedules first: the query finds them through the sensors that
	// are still attached at this point.
	if err := q.DeleteIrrigationSchedulesForController(ctx, id); err != nil {
		return controllerDevice, err
	}
	if err := q.DeleteIrrigationPreferencesForController(ctx, id); err != nil {
		return controllerDevice, err
	}
	// Whoever gets the controller next starts with nobody else on it.
	if err := q.DeleteControllerInvitesForController(ctx, controllerDevice.ID); err != nil {
		return controllerDevice, err
	}
	if err := q.DeleteControllerMembersForController(ctx, controllerDevice.ID); err != nil {
		return controllerDevice, err
	}
	sensors, err := q.DetachDevicesFromController(ctx, id)
	if err != nil {
		return controllerDevice, err
	}
	for _, sensor := range sensors {
		if err := revokeMqttCredentials(ctx, q, creds, sensor.DeviceUid); err != nil {
			return controllerDevice, err
		}
	}
	return controllerDevice, revokeMqttCredentials(ctx, q, creds, controllerDevice.ControllerDeviceUid)
}

func (s *controllerDeviceService) UpdateNameControllerDevice(ctx context.Context, deviceUUID uuid.UUID, name string, userID int64) (*db.ControllerDevice, error) {
	if _, err := s.ownedControllerDevice(ctx, deviceUUID, userID); err != nil {
		return nil, err
	}

	arg := db.UpdateNameControllerDeviceParams{
		Uuid: deviceUUID,
		Name: name,
	}

	controllerDevice, err := s.store.UpdateNameControllerDevice(ctx, arg)
	if err != nil {
		return nil, err
	}

	return &controllerDevice, nil
}
