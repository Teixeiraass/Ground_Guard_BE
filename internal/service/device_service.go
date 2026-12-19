package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
)

type DeviceService interface {
	CreateDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error)
	RegisterDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error)
	GetDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.Device, error)
	ListDevices(ctx context.Context, userID int64, limit int32, offset int32) ([]db.Device, error)
	ListDevicesByController(ctx context.Context, controllerUUID uuid.UUID, userID int64, limit int32, offset int32) ([]db.Device, error)
	GetDeviceByUID(ctx context.Context, uid string) (*db.Device, error)
	LinkDeviceToControllerDeviceByQrToken(ctx context.Context, qrToken string, controllerDeviceUUID uuid.UUID, userID int64) (*db.Device, error)
	UnlinkDeviceFromControllerDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.Device, error)
	UpdateNameDevice(ctx context.Context, userID int64, deviceUUID uuid.UUID, name string) (*db.Device, error)
	AssignDeviceToGroup(ctx context.Context, userID int64, deviceUUID uuid.UUID, groupUUID *uuid.UUID) (*db.Device, error)
	UpdateDeviceLocation(ctx context.Context, userID int64, deviceUUID uuid.UUID, latitude, longitude *float64) (*db.Device, error)
}

var ErrDeviceNotOwned = errors.New("device doesn't belong to authenticated user")

func (s *deviceService) ensureDeviceOwner(ctx context.Context, userID int64, deviceUUID uuid.UUID) error {
	deviceUserID, err := s.store.GetDeviceUserID(ctx, deviceUUID)
	if err != nil {
		return err
	}
	if !deviceUserID.Valid || deviceUserID.Int64 != userID {
		return ErrDeviceNotOwned
	}
	return nil
}

// UpdateDeviceLocation sets the sensor's position on the map; nil
// coordinates remove it from the map.
func (s *deviceService) UpdateDeviceLocation(ctx context.Context, userID int64, deviceUUID uuid.UUID, latitude, longitude *float64) (*db.Device, error) {
	if err := s.ensureDeviceOwner(ctx, userID, deviceUUID); err != nil {
		return nil, err
	}

	arg := db.UpdateDeviceLocationParams{Uuid: deviceUUID}
	if latitude != nil && longitude != nil {
		arg.Latitude = sql.NullFloat64{Float64: *latitude, Valid: true}
		arg.Longitude = sql.NullFloat64{Float64: *longitude, Valid: true}
	}

	device, err := s.store.UpdateDeviceLocation(ctx, arg)
	if err != nil {
		return nil, err
	}
	return &device, nil
}

type deviceService struct {
	store db.Store
	creds dynsec.CredentialManager
}

// NewDeviceService takes an optional broker credential manager; without one
// sensor MQTT passwords are recorded but never pushed to a broker.
func NewDeviceService(store db.Store, creds ...dynsec.CredentialManager) DeviceService {
	var manager dynsec.CredentialManager = dynsec.Noop{}
	if len(creds) > 0 && creds[0] != nil {
		manager = creds[0]
	}
	return &deviceService{store: store, creds: manager}
}

func (s *deviceService) createDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error) {
	uid, err := normalizeDeviceUID(req.DeviceUid)
	if err != nil {
		return nil, err
	}
	req.DeviceUid = uid
	if err := ensureUIDNotController(ctx, s.store, uid); err != nil {
		return nil, err
	}

	qrToken, err := util.GenerateQRToken(12)
	if err != nil {
		return nil, err
	}

	qrFileName, err := util.GenerateQRCodeImage(qrToken)
	if err != nil {
		return nil, err
	}

	arg := db.CreateDeviceParams{
		DeviceUid: req.DeviceUid,
		Name:      req.Name,
		Status:    req.Status,
		LastSeen: sql.NullTime{
			Time:  time.Now(),
			Valid: true,
		},
		QrToken:    qrToken,
		QrCodeFile: util.ToNullString(qrFileName),
	}

	device, err := s.store.CreateDevice(ctx, arg)
	if err != nil {
		if _, unique := util.UniqueViolation(err); unique {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}

	return &device, nil
}

func (s *deviceService) CreateDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error) {
	return s.createDevice(ctx, req)
}

// RegisterDevice is called by the sensor itself, without a user session.
// The sensor proves who it is with the broker password it generated on its
// first boot: the first registration of a UID records that password, and
// every later one must present the same. Nothing about an existing sensor
// is read or changed before that check passes.
func (s *deviceService) RegisterDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error) {
	uid, err := normalizeDeviceUID(req.DeviceUid)
	if err != nil {
		return nil, err
	}
	req.DeviceUid = uid

	if err := validateMqttPassword(req.MqttPassword); err != nil {
		return nil, err
	}
	if err := ensureUIDNotController(ctx, s.store, uid); err != nil {
		return nil, err
	}
	if err := bootstrapMqttCredentials(ctx, s.store, s.creds, uid, req.MqttPassword); err != nil {
		return nil, err
	}

	return s.registerDevice(ctx, req)
}

func (s *deviceService) registerDevice(ctx context.Context, req dto.CreateDeviceRequest) (*db.Device, error) {
	_, err := s.store.GetDeviceByUID(ctx, req.DeviceUid)

	if errors.Is(err, sql.ErrNoRows) {
		return s.createDevice(ctx, req)
	}

	if err != nil {
		return nil, err
	}

	device, err := s.store.UpdateDeviceRegistration(ctx, db.UpdateDeviceRegistrationParams{
		DeviceUid: req.DeviceUid,
		Status:    req.Status,
	})

	if err != nil {
		return nil, err
	}

	return &device, nil
}

func (s *deviceService) GetDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.Device, error) {
	device, err := s.store.GetDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}

	deviceUserID, err := s.store.GetDeviceUserID(ctx, deviceUUID)
	if err != nil || !deviceUserID.Valid || deviceUserID.Int64 != userID {
		return nil, ErrDeviceNotInController
	}

	return &device, nil
}

func (s *deviceService) ListDevices(ctx context.Context, userID int64, limit int32, offset int32) ([]db.Device, error) {
	return s.store.ListDevicesByUserID(ctx, db.ListDevicesByUserIDParams{
		UserID: sql.NullInt64{Int64: userID, Valid: true},
		Limit:  limit,
		Offset: offset,
	})
}

func (s *deviceService) ListDevicesByController(ctx context.Context, controllerUUID uuid.UUID, userID int64, limit int32, offset int32) ([]db.Device, error) {
	return s.store.ListDevicesByControllerUUIDAndUserID(ctx, db.ListDevicesByControllerUUIDAndUserIDParams{
		ControllerUuid: controllerUUID,
		UserID:         sql.NullInt64{Int64: userID, Valid: true},
		PageLimit:      limit,
		PageOffset:     offset,
	})
}

func (s *deviceService) GetDeviceByUID(ctx context.Context, uid string) (*db.Device, error) {
	device, err := s.store.GetDeviceByUID(ctx, uid)
	if err != nil {
		return nil, err
	}
	return &device, nil
}

func (s *deviceService) LinkDeviceToControllerDeviceByQrToken(ctx context.Context, qrToken string, controllerDeviceUUID uuid.UUID, userID int64) (*db.Device, error) {
	arg := db.LinkDeviceToUserControllerByQrTokenParams{
		QrToken: qrToken,
		Uuid:    controllerDeviceUUID,
		UserID:  sql.NullInt64{Int64: userID, Valid: true},
	}

	device, err := s.store.LinkDeviceToUserControllerByQrToken(ctx, arg)
	if err != nil {
		return nil, err
	}

	return &device, nil
}

// UnlinkDeviceFromControllerDevice removes a sensor from the account in one
// transaction: the link, the previous owner's schedules for it and its
// broker account all go, or none does.
func (s *deviceService) UnlinkDeviceFromControllerDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.Device, error) {
	var device db.Device
	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		device, err = q.UnlinkDeviceFromUserController(ctx, db.UnlinkDeviceFromUserControllerParams{
			Uuid:   deviceUUID,
			UserID: sql.NullInt64{Int64: userID, Valid: true},
		})
		if err != nil {
			return err
		}
		// Its broker account goes below, so no STOP could reach it after
		// this: an open valve would stay open. The user stops it first.
		active, err := q.ExistsActiveIrrigationAction(ctx, device.ID)
		if err != nil {
			return err
		}
		if active || (device.IsOnline && device.IsIrrigating) {
			return ErrStopIrrigationFirst
		}
		// What the previous owner configured must not follow the sensor to
		// its next owner: their schedules would keep watering someone
		// else's garden.
		if err := q.DeleteIrrigationSchedulesForDevice(ctx, device.ID); err != nil {
			return err
		}
		if err := q.DeleteIrrigationPreferenceByDeviceId(ctx, device.ID); err != nil {
			return err
		}
		// The owner giving the sensor up is the only way to reset its
		// broker password: the next registration (e.g. after a reflash
		// wiped the sensor's NVS) may set a new one.
		return revokeMqttCredentials(ctx, q, s.creds, device.DeviceUid)
	})
	if err != nil {
		return nil, err
	}
	return &device, nil
}

func (s *deviceService) AssignDeviceToGroup(ctx context.Context, userID int64, deviceUUID uuid.UUID, groupUUID *uuid.UUID) (*db.Device, error) {
	deviceUserID, err := s.store.GetDeviceUserID(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}
	if !deviceUserID.Valid || deviceUserID.Int64 != userID {
		return nil, ErrDeviceNotOwned
	}

	groupID := sql.NullInt64{}
	if groupUUID != nil {
		group, err := s.store.GetDeviceGroup(ctx, db.GetDeviceGroupParams{Uuid: *groupUUID, UserID: userID})
		if err != nil {
			return nil, err
		}
		groupID = sql.NullInt64{Int64: group.ID, Valid: true}
	}

	device, err := s.store.AssignDeviceToGroup(ctx, db.AssignDeviceToGroupParams{
		Uuid:    deviceUUID,
		GroupID: groupID,
	})
	if err != nil {
		return nil, err
	}
	return &device, nil
}

func (s *deviceService) UpdateNameDevice(ctx context.Context, userID int64, deviceUUID uuid.UUID, name string) (*db.Device, error) {
	if err := s.ensureDeviceOwner(ctx, userID, deviceUUID); err != nil {
		return nil, err
	}

	arg := db.UpdateNameDeviceParams{
		Uuid: deviceUUID,
		Name: name,
	}

	device, err := s.store.UpdateNameDevice(ctx, arg)
	if err != nil {
		return nil, err
	}

	return &device, nil
}
