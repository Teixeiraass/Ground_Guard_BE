package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/crops"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/weather"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/mqtt/publisher"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
)

// irrigationScheduleLeadTime is how far in advance a user is warned before
// an irrigation schedule fires automatically.
const irrigationScheduleLeadTime = 5 * time.Minute

// defaultManualIrrigationSeconds is how long a START without a duration
// runs. Every irrigation has an end the server enforces: without one, a
// lost STOP left the valve open until the firmware's 6h safety limit.
const defaultManualIrrigationSeconds int32 = 30 * 60

// defaultPreferenceDurationSeconds matches the column default of
// irrigation_preferences.irrigation_duration_seconds.
const defaultPreferenceDurationSeconds int32 = 60

type IrrigationService interface {
	CreateIrrigationCommand(ctx context.Context, req dto.CreateIrrigationCommandRequest, userID int64) (*db.IrrigationCommand, error)
	GetIrrigationCommand(ctx context.Context, commandUUID uuid.UUID, userID int64) (*db.IrrigationCommand, error)
	ListIrrigationHistory(ctx context.Context, userID int64, date time.Time, deviceUUID *uuid.UUID) ([]db.IrrigationAction, error)
	ListIrrigationHistoryForDevices(ctx context.Context, userID int64, date time.Time, deviceIDs []int64) ([]db.IrrigationAction, error)
	ListIrrigationHistoryRange(ctx context.Context, userID int64, from, to time.Time, deviceUUID *uuid.UUID) ([]db.IrrigationAction, error)
	GetIrrigationHistory(ctx context.Context, actionUUID uuid.UUID, userID int64) (*db.IrrigationAction, error)
	GetWaterConsumption(ctx context.Context, userID int64, period string, deviceUUID *uuid.UUID) (dto.WaterConsumptionResponse, error)
	GetWaterConsumptionForDevices(ctx context.Context, userID int64, period string, deviceIDs []int64) (dto.WaterConsumptionResponse, error)
	CreateIrrigationPreference(ctx context.Context, req dto.CreateIrrigationPreferenceRequest, userID int64) (*db.IrrigationPreference, error)
	GetIrrigationPreference(ctx context.Context, preferenceUUID uuid.UUID, userID int64) (*db.IrrigationPreference, error)
	UpdateIrrigationPreference(ctx context.Context, preferenceUUID uuid.UUID, req dto.UpdateIrrigationPreferenceRequest, userID int64) (*db.IrrigationPreference, error)
	GetIrrigationPreferenceByDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.IrrigationPreference, error)
	CreateIrrigationSchedule(ctx context.Context, req dto.CreateIrrigationScheduleRequest, userID int64) (*db.IrrigationSchedule, error)
	ListIrrigationSchedules(ctx context.Context, userID int64) ([]db.IrrigationSchedule, error)
	GetIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, userID int64) (*db.IrrigationSchedule, error)
	UpdateIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, req dto.UpdateIrrigationScheduleRequest, userID int64) (*db.IrrigationSchedule, error)
	DeleteIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, userID int64) error
	ProcessDueIrrigationSchedules(ctx context.Context) error
	ProcessScheduledIrrigationCompletion(ctx context.Context) error
	ProcessAutomaticIrrigation(ctx context.Context) error
	ProcessUpcomingIrrigationNotifications(ctx context.Context) error
}

type irrigationService struct {
	store               db.Store
	mqttClient          client.Client
	notificationService NotificationService
	rain                weather.RainChecker
	now                 func() time.Time
}

// IrrigationOption configures optional collaborators of the service.
type IrrigationOption func(*irrigationService)

// WithRainChecker lets automatic irrigation skip a run when rain is coming.
func WithRainChecker(r weather.RainChecker) IrrigationOption {
	return func(s *irrigationService) {
		if r != nil {
			s.rain = r
		}
	}
}

// NewIrrigationService wires notificationService (which already owns the
// WebSocket hub and push sender) so schedule-triggered notifications reuse
// the same delivery pipeline as any other notification.
func NewIrrigationService(store db.Store, mqttClient client.Client, notificationService NotificationService, opts ...IrrigationOption) IrrigationService {
	s := &irrigationService{
		store:               store,
		mqttClient:          mqttClient,
		notificationService: notificationService,
		rain:                weather.Noop{},
		now:                 time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *irrigationService) CreateIrrigationCommand(ctx context.Context, req dto.CreateIrrigationCommandRequest, userID int64) (*db.IrrigationCommand, error) {
	deviceUUID, err := uuid.Parse(req.DeviceID)
	if err != nil {
		return nil, err
	}

	device, err := s.store.GetDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}

	// The owner and the members allowed to operate; viewers only watch.
	if ok, err := canOperateDevice(ctx, s.store, deviceUUID, userID); err != nil || !ok {
		return nil, ErrDeviceNotOwned
	}

	return s.fireIrrigationCommand(ctx, device, userID, req.Action, req.Duration, sql.NullInt64{})
}

// fireIrrigationCommand validates the device/command state, records the
// irrigation_commands row and publishes it over MQTT. It is shared by the
// manual command endpoint (scheduleID zeroed) and the schedule worker
// (scheduleID set), so both paths get the same pending/active guards.
func (s *irrigationService) fireIrrigationCommand(ctx context.Context, device db.Device, userID int64, action string, duration *int32, scheduleID sql.NullInt64) (*db.IrrigationCommand, error) {
	if !strings.EqualFold(strings.TrimSpace(device.Status), "ativo") {
		return nil, ErrDeviceInactive
	}
	// status only tracks the last telemetry; is_online is what the broker
	// says now. A command to an offline sensor can only time out.
	if !device.IsOnline {
		return nil, ErrDeviceOffline
	}

	pending, err := s.store.ExistsPendingIrrigationCommand(ctx, device.ID)
	if err != nil {
		return nil, err
	}

	if pending {
		return nil, ErrDeviceHasPendingCommand
	}

	active, err := s.store.ExistsActiveIrrigationAction(ctx, device.ID)
	if err != nil {
		return nil, err
	}

	// The device's own report counts too: if an answer was lost the server
	// may have no active record while the valve is open, and STOP must
	// still be possible then.
	irrigating := active || device.IsIrrigating

	var durationSeconds sql.NullInt32
	switch action {
	case "START":
		if irrigating {
			return nil, ErrDeviceAlreadyIrrigating
		}
		seconds := defaultManualIrrigationSeconds
		if duration != nil && *duration > 0 {
			seconds = *duration
		}
		durationSeconds = sql.NullInt32{Int32: seconds, Valid: true}
	case "STOP":
		if !irrigating {
			return nil, ErrDeviceNotIrrigating
		}
	}

	command, err := s.store.CreateIrrigationCommand(ctx, db.CreateIrrigationCommandParams{
		DeviceID:        device.ID,
		UserID:          userID,
		Action:          action,
		DurationSeconds: durationSeconds,
		ScheduleID:      scheduleID,
	})
	if err != nil {
		// Another request got its command in first (double tap).
		if _, ok := util.UniqueViolation(err); ok {
			return nil, ErrDeviceHasPendingCommand
		}
		return nil, err
	}

	payload := dto.IrrigationCommandPayload{
		CommandID:       command.Uuid.String(),
		LegacyCommandID: command.Uuid.String(),
		Action:          command.Action,
	}
	if durationSeconds.Valid {
		payload.DurationSeconds = &durationSeconds.Int32
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	if err := publisher.PublishCommand(s.mqttClient, device.DeviceUid, data); err != nil {
		_, updateErr := s.store.UpdateIrrigationCommandStatus(context.Background(), db.UpdateIrrigationCommandStatusParams{
			Uuid:   command.Uuid,
			Status: "FAILED",
			ErrorMessage: sql.NullString{
				String: err.Error(),
				Valid:  true,
			},
		})
		if updateErr != nil {
			return nil, updateErr
		}
		return nil, err
	}

	return &command, nil
}

// ensureDeviceAccess reports a device the user can't see as not found, so
// callers can't even learn that a given id exists. Reading is open to every
// member of the property; changing (operate) to the owner and operators,
// and a viewer trying to change gets ErrDeviceNotOwned.
func (s *irrigationService) ensureDeviceAccess(ctx context.Context, userID, deviceID int64, operate bool) error {
	device, err := s.store.GetDeviceByID(ctx, deviceID)
	if err != nil {
		return err
	}
	role, err := deviceRole(ctx, s.store, device.Uuid, userID)
	if err != nil {
		return err
	}
	if role == "" {
		return sql.ErrNoRows
	}
	if operate && !canOperate(role) {
		return ErrDeviceNotOwned
	}
	return nil
}

func (s *irrigationService) GetIrrigationCommand(ctx context.Context, commandUUID uuid.UUID, userID int64) (*db.IrrigationCommand, error) {
	command, err := s.store.GetIrrigationCommand(ctx, commandUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, command.DeviceID, false); err != nil {
		return nil, err
	}
	return &command, nil
}

func (s *irrigationService) ListIrrigationHistory(ctx context.Context, userID int64, date time.Time, deviceUUID *uuid.UUID) ([]db.IrrigationAction, error) {
	deviceID, err := s.resolveDeviceID(ctx, userID, deviceUUID)
	if err != nil {
		return nil, err
	}

	var deviceIDs []int64
	if deviceID != nil {
		deviceIDs = []int64{*deviceID}
	}
	return s.ListIrrigationHistoryForDevices(ctx, userID, date, deviceIDs)
}

// ListIrrigationHistoryForDevices is the same filtering logic as
// ListIrrigationHistory but scoped to a set of device IDs instead of a
// single device — used for group-level statistics. An empty/nil slice
// means "no device filter" (every device the user owns), matching the
// existing nil-deviceUUID behavior.
func (s *irrigationService) ListIrrigationHistoryForDevices(ctx context.Context, userID int64, date time.Time, deviceIDs []int64) ([]db.IrrigationAction, error) {
	if date.IsZero() {
		date = time.Now().In(time.Local)
	}
	return s.listIrrigationHistoryBetween(ctx, userID, date, date, deviceIDs)
}

// ListIrrigationHistoryRange lists the irrigations started on any day from
// `from` to `to`, both included, newest first.
func (s *irrigationService) ListIrrigationHistoryRange(ctx context.Context, userID int64, from, to time.Time, deviceUUID *uuid.UUID) ([]db.IrrigationAction, error) {
	deviceID, err := s.resolveDeviceID(ctx, userID, deviceUUID)
	if err != nil {
		return nil, err
	}
	var deviceIDs []int64
	if deviceID != nil {
		deviceIDs = []int64{*deviceID}
	}
	return s.listIrrigationHistoryBetween(ctx, userID, from, to, deviceIDs)
}

func (s *irrigationService) listIrrigationHistoryBetween(ctx context.Context, userID int64, from, to time.Time, deviceIDs []int64) ([]db.IrrigationAction, error) {
	dayStart := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	dayEnd := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, to.Location()).AddDate(0, 0, 1)

	actions, err := s.loadAllIrrigationActions(ctx, userID)
	if err != nil {
		return nil, err
	}

	deviceIDSet := toDeviceIDSet(deviceIDs)

	filtered := make([]db.IrrigationAction, 0, len(actions))
	for _, action := range actions {
		if deviceIDSet != nil && !deviceIDSet[action.DeviceID] {
			continue
		}

		startedAt := action.StartedAt.In(dayStart.Location())
		if startedAt.Before(dayStart) || !startedAt.Before(dayEnd) {
			continue
		}

		filtered = append(filtered, action)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].StartedAt.Equal(filtered[j].StartedAt) {
			return filtered[i].ID > filtered[j].ID
		}
		return filtered[i].StartedAt.After(filtered[j].StartedAt)
	})

	return filtered, nil
}

func toDeviceIDSet(deviceIDs []int64) map[int64]bool {
	if len(deviceIDs) == 0 {
		return nil
	}
	set := make(map[int64]bool, len(deviceIDs))
	for _, id := range deviceIDs {
		set[id] = true
	}
	return set
}

func (s *irrigationService) GetIrrigationHistory(ctx context.Context, actionUUID uuid.UUID, userID int64) (*db.IrrigationAction, error) {
	action, err := s.store.GetIrrigationAction(ctx, actionUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, action.DeviceID, false); err != nil {
		return nil, err
	}
	return &action, nil
}

func (s *irrigationService) GetWaterConsumption(ctx context.Context, userID int64, period string, deviceUUID *uuid.UUID) (dto.WaterConsumptionResponse, error) {
	deviceID, err := s.resolveDeviceID(ctx, userID, deviceUUID)
	if err != nil {
		return dto.WaterConsumptionResponse{}, err
	}

	var deviceIDs []int64
	if deviceID != nil {
		deviceIDs = []int64{*deviceID}
	}
	return s.GetWaterConsumptionForDevices(ctx, userID, period, deviceIDs)
}

// GetWaterConsumptionForDevices is the same aggregation as GetWaterConsumption
// but scoped to a set of device IDs instead of a single device — used for
// group-level statistics. An empty/nil slice means every device the user owns.
func (s *irrigationService) GetWaterConsumptionForDevices(ctx context.Context, userID int64, period string, deviceIDs []int64) (dto.WaterConsumptionResponse, error) {
	normalizedPeriod := strings.ToLower(strings.TrimSpace(period))
	if normalizedPeriod == "" {
		normalizedPeriod = "week"
	}

	window, err := buildConsumptionWindow(time.Now().In(time.Local), normalizedPeriod)
	if err != nil {
		return dto.WaterConsumptionResponse{}, err
	}

	actions, err := s.loadAllIrrigationActions(ctx, userID)
	if err != nil {
		return dto.WaterConsumptionResponse{}, err
	}

	deviceIDSet := toDeviceIDSet(deviceIDs)

	flowRates, err := s.flowRatesFor(ctx, actions)
	if err != nil {
		return dto.WaterConsumptionResponse{}, err
	}

	points := make([]dto.WaterConsumptionPoint, len(window.buckets))
	for i, bucket := range window.buckets {
		points[i] = dto.WaterConsumptionPoint{Label: bucket.label}
	}

	var currentTotal, previousTotal int64
	var currentSeconds, previousSeconds int64
	volumeComplete := true

	for _, action := range actions {
		if deviceIDSet != nil && !deviceIDSet[action.DeviceID] {
			continue
		}
		if !strings.EqualFold(action.Status, irrigationActionFinished) {
			continue
		}

		seconds := int64(0)
		if action.DurationSeconds.Valid && action.DurationSeconds.Int32 > 0 {
			seconds = int64(action.DurationSeconds.Int32)
		}
		volume, known := actionVolumeMl(action, seconds, flowRates)
		startedAt := action.StartedAt.In(window.currentStart.Location())

		if !startedAt.Before(window.currentStart) && startedAt.Before(window.currentEnd) {
			currentTotal += volume
			currentSeconds += seconds
			if !known {
				volumeComplete = false
			}
			bucketIndex := int(startedAt.Sub(window.currentStart) / window.bucketDuration)
			if bucketIndex >= 0 && bucketIndex < len(points) {
				points[bucketIndex].WaterVolumeMl += volume
				points[bucketIndex].DurationSeconds += seconds
			}
			continue
		}

		if !startedAt.Before(window.previousStart) && startedAt.Before(window.previousEnd) {
			previousTotal += volume
			previousSeconds += seconds
		}
	}

	difference := currentTotal - previousTotal
	changePercent := 0.0
	if previousTotal != 0 {
		changePercent = (float64(difference) / float64(previousTotal)) * 100
		changePercent = math.Round(changePercent*100) / 100
	}

	return dto.WaterConsumptionResponse{
		Period:             normalizedPeriod,
		CurrentPeriodStart: window.currentStart,
		CurrentPeriodEnd:   window.currentEnd,
		CurrentTotalMl:     currentTotal,
		PreviousTotalMl:    previousTotal,
		DifferenceMl:       difference,
		ChangePercent:      changePercent,
		Points:             points,

		CurrentTotalSeconds:  currentSeconds,
		PreviousTotalSeconds: previousSeconds,
		VolumeComplete:       volumeComplete,
	}, nil
}

// actionVolumeMl is the water an irrigation used: the measured volume when
// there is one, otherwise the time it ran x its zone's flow rate. known is
// false when neither is available.
func actionVolumeMl(action db.IrrigationAction, seconds int64, flowRates map[int64]int32) (volume int64, known bool) {
	if action.WaterVolumeMl.Valid {
		return int64(action.WaterVolumeMl.Int32), true
	}
	if flow, ok := flowRates[action.DeviceID]; ok {
		return seconds * int64(flow) / 60, true
	}
	return 0, seconds == 0
}

func (s *irrigationService) flowRatesFor(ctx context.Context, actions []db.IrrigationAction) (map[int64]int32, error) {
	seen := map[int64]bool{}
	ids := make([]int64, 0)
	for _, action := range actions {
		if !seen[action.DeviceID] {
			seen[action.DeviceID] = true
			ids = append(ids, action.DeviceID)
		}
	}
	rates := make(map[int64]int32, len(ids))
	if len(ids) == 0 {
		return rates, nil
	}
	rows, err := s.store.ListFlowRatesForDevices(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		rates[row.DeviceID] = row.FlowRateMlPerMin
	}
	return rates, nil
}

func (s *irrigationService) CreateIrrigationPreference(ctx context.Context, req dto.CreateIrrigationPreferenceRequest, userID int64) (*db.IrrigationPreference, error) {
	deviceUUID, err := uuid.Parse(req.DeviceUUID)
	if err != nil {
		return nil, err
	}

	device, err := s.store.GetDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, device.ID, true); err != nil {
		return nil, err
	}

	var startHour sql.NullTime
	if req.StartHour != nil {
		t, err := time.Parse("15:04", *req.StartHour)
		if err != nil {
			return nil, err
		}
		startHour = sql.NullTime{Time: t, Valid: true}
	}

	var endHour sql.NullTime
	if req.EndHour != nil {
		t, err := time.Parse("15:04", *req.EndHour)
		if err != nil {
			return nil, err
		}
		endHour = sql.NullTime{Time: t, Valid: true}
	}

	crop, phase, soil, err := cropProfile(req.CropProfileFields)
	if err != nil {
		return nil, err
	}

	duration := defaultPreferenceDurationSeconds
	if req.IrrigationDurationSeconds != nil {
		duration = *req.IrrigationDurationSeconds
	}

	arg := db.CreateIrrigationPreferencesParams{
		DeviceID:                  device.ID,
		IrrigationMode:            req.IrrigationMode,
		MoistureThreshold:         req.MoistureThreshold,
		DryTimeMinutes:            req.DryTimeMinutes,
		MaxIrrigationsPerDay:      req.MaxIrrigationsPerDay,
		StartHour:                 startHour,
		EndHour:                   endHour,
		IrrigationDurationSeconds: duration,
		FlowRateMlPerMin:          dto.FlowRateMlPerMin(req.FlowRateLpm),
		SkipWhenRain:              req.SkipWhenRain == nil || *req.SkipWhenRain,
		Crop:                      crop,
		CropPhase:                 phase,
		SoilType:                  soil,
	}

	preference, err := s.store.CreateIrrigationPreferences(ctx, arg)
	if err != nil {
		// One preference per sensor: the app edits it with PUT.
		if _, ok := util.UniqueViolation(err); ok {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}

	return &preference, nil
}

func (s *irrigationService) UpdateIrrigationPreference(ctx context.Context, preferenceUUID uuid.UUID, req dto.UpdateIrrigationPreferenceRequest, userID int64) (*db.IrrigationPreference, error) {
	current, err := s.store.GetIrrigationPreference(ctx, preferenceUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, current.DeviceID, true); err != nil {
		return nil, err
	}

	startHour, err := optionalHour(req.StartHour)
	if err != nil {
		return nil, err
	}
	endHour, err := optionalHour(req.EndHour)
	if err != nil {
		return nil, err
	}
	crop, phase, soil, err := cropProfile(req.CropProfileFields)
	if err != nil {
		return nil, err
	}

	preference, err := s.store.UpdateIrrigationPreference(ctx, db.UpdateIrrigationPreferenceParams{
		Uuid:                      preferenceUUID,
		Enabled:                   nullBool(req.Enabled),
		IrrigationMode:            nullString(req.IrrigationMode),
		MoistureThreshold:         nullInt32(req.MoistureThreshold),
		DryTimeMinutes:            nullInt32(req.DryTimeMinutes),
		IrrigationDurationSeconds: nullInt32(req.IrrigationDurationSeconds),
		MaxIrrigationsPerDay:      nullInt32(req.MaxIrrigationsPerDay),
		StartHour:                 startHour,
		EndHour:                   endHour,
		FlowRateMlPerMin:          dto.FlowRateMlPerMin(req.FlowRateLpm),
		SkipWhenRain:              nullBool(req.SkipWhenRain),
		Crop:                      crop,
		CropPhase:                 phase,
		SoilType:                  soil,
	})
	if err != nil {
		return nil, err
	}
	return &preference, nil
}

// optionalHour parses an optional "HH:MM"; nil keeps the stored value.
func optionalHour(value *string) (sql.NullTime, error) {
	if value == nil {
		return sql.NullTime{}, nil
	}
	t, err := time.Parse("15:04", *value)
	if err != nil {
		return sql.NullTime{}, ErrInvalidStartTime
	}
	return sql.NullTime{Time: t, Valid: true}, nil
}

func nullBool(v *bool) sql.NullBool {
	if v == nil {
		return sql.NullBool{}
	}
	return sql.NullBool{Bool: *v, Valid: true}
}

func nullString(v *string) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *v, Valid: true}
}

func nullInt32(v *int32) sql.NullInt32 {
	if v == nil {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: *v, Valid: true}
}

func (s *irrigationService) GetIrrigationPreference(ctx context.Context, preferenceUUID uuid.UUID, userID int64) (*db.IrrigationPreference, error) {
	preference, err := s.store.GetIrrigationPreference(ctx, preferenceUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, preference.DeviceID, false); err != nil {
		return nil, err
	}
	return &preference, nil
}

func (s *irrigationService) GetIrrigationPreferenceByDevice(ctx context.Context, deviceUUID uuid.UUID, userID int64) (*db.IrrigationPreference, error) {
	device, err := s.store.GetDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDeviceAccess(ctx, userID, device.ID, false); err != nil {
		return nil, err
	}

	preference, err := s.store.GetIrrigationPreferenceByDevice(ctx, device.ID)
	if err != nil {
		return nil, err
	}
	return &preference, nil
}

const irrigationActionFinished = "FINALIZADO"

type consumptionBucket struct {
	label string
}

type consumptionWindow struct {
	currentStart   time.Time
	currentEnd     time.Time
	previousStart  time.Time
	previousEnd    time.Time
	bucketDuration time.Duration
	buckets        []consumptionBucket
}

func (s *irrigationService) loadAllIrrigationActions(ctx context.Context, userID int64) ([]db.IrrigationAction, error) {
	const pageSize int32 = 100

	var allActions []db.IrrigationAction
	var offset int32

	for {
		actions, err := s.store.ListIrrigationAction(ctx, db.ListIrrigationActionParams{
			UserID: userID,
			Limit:  pageSize,
			Offset: offset,
		})
		if err != nil {
			return nil, err
		}

		allActions = append(allActions, actions...)
		if int32(len(actions)) < pageSize {
			break
		}

		offset += pageSize
	}

	return allActions, nil
}

func (s *irrigationService) resolveDeviceID(ctx context.Context, userID int64, deviceUUID *uuid.UUID) (*int64, error) {
	if deviceUUID == nil {
		return nil, nil
	}

	device, err := s.store.GetDevice(ctx, *deviceUUID)
	if err != nil {
		return nil, err
	}

	if ok, err := canSeeDevice(ctx, s.store, *deviceUUID, userID); err != nil || !ok {
		return nil, ErrDeviceNotOwned
	}

	return &device.ID, nil
}

func (s *irrigationService) CreateIrrigationSchedule(ctx context.Context, req dto.CreateIrrigationScheduleRequest, userID int64) (*db.IrrigationSchedule, error) {
	return createIrrigationSchedule(ctx, s.store, req, userID)
}

// createIrrigationSchedule runs on q so a group can create all of its
// schedules in one transaction.
func createIrrigationSchedule(ctx context.Context, q db.Querier, req dto.CreateIrrigationScheduleRequest, userID int64) (*db.IrrigationSchedule, error) {
	deviceUUID, err := uuid.Parse(req.DeviceUUID)
	if err != nil {
		return nil, err
	}
	device, err := q.GetDevice(ctx, deviceUUID)
	if err != nil {
		return nil, err
	}
	if ok, err := canOperateDevice(ctx, q, deviceUUID, userID); err != nil || !ok {
		return nil, ErrDeviceNotOwned
	}

	startTime, err := dto.ScheduleTime(req.StartTime)
	if err != nil {
		return nil, ErrInvalidStartTime
	}
	if err := validateScheduleDays(req.DaysOfWeek); err != nil {
		return nil, err
	}
	irrigationMode, moistureThreshold, err := normalizeScheduleMode(req.IrrigationMode, req.MoistureThreshold)
	if err != nil {
		return nil, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	schedule, err := q.CreateIrrigationSchedule(ctx, db.CreateIrrigationScheduleParams{
		DeviceID:          device.ID,
		UserID:            userID,
		Name:              dto.ScheduleName(req.Name),
		Enabled:           enabled,
		StartTime:         startTime,
		DurationSeconds:   req.DurationSeconds,
		DaysOfWeek:        req.DaysOfWeek,
		IrrigationMode:    irrigationMode,
		MoistureThreshold: moistureThreshold,
	})
	if err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (s *irrigationService) ListIrrigationSchedules(ctx context.Context, userID int64) ([]db.IrrigationSchedule, error) {
	return s.store.ListIrrigationSchedules(ctx, userID)
}

func (s *irrigationService) GetIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, userID int64) (*db.IrrigationSchedule, error) {
	schedule, err := s.store.GetIrrigationSchedule(ctx, db.GetIrrigationScheduleParams{Uuid: scheduleUUID, UserID: userID})
	if err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (s *irrigationService) UpdateIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, req dto.UpdateIrrigationScheduleRequest, userID int64) (*db.IrrigationSchedule, error) {
	startTime, err := dto.ScheduleTime(req.StartTime)
	if err != nil {
		return nil, ErrInvalidStartTime
	}
	if err := validateScheduleDays(req.DaysOfWeek); err != nil {
		return nil, err
	}
	irrigationMode, moistureThreshold, err := normalizeScheduleMode(req.IrrigationMode, req.MoistureThreshold)
	if err != nil {
		return nil, err
	}

	schedule, err := s.store.UpdateIrrigationSchedule(ctx, db.UpdateIrrigationScheduleParams{
		Uuid:              scheduleUUID,
		UserID:            userID,
		Name:              dto.ScheduleName(req.Name),
		Enabled:           *req.Enabled,
		StartTime:         startTime,
		DurationSeconds:   req.DurationSeconds,
		DaysOfWeek:        req.DaysOfWeek,
		IrrigationMode:    irrigationMode,
		MoistureThreshold: moistureThreshold,
	})
	if err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (s *irrigationService) DeleteIrrigationSchedule(ctx context.Context, scheduleUUID uuid.UUID, userID int64) error {
	_, err := s.store.DeleteIrrigationSchedule(ctx, db.DeleteIrrigationScheduleParams{Uuid: scheduleUUID, UserID: userID})
	return err
}

// scheduleGraceWindow is how long after its time a scheduled irrigation may
// still start. Firing only in the exact minute lost the day's irrigation to
// a restart, a deploy or a slow tick during that minute, and a sensor that
// was briefly offline never got a second try.
const scheduleGraceWindow = 15 * time.Minute

// ProcessDueIrrigationSchedules starts today's run of every enabled schedule
// whose time has come, retrying on each tick inside the grace window until
// the command goes out. A run is marked done only once it has really been
// handled: started, already running, or skipped because the soil is wet
// enough (HUMIDITY mode). A run that could not start by the end of the
// window is reported to the user once.
func (s *irrigationService) ProcessDueIrrigationSchedules(ctx context.Context) error {
	schedules, err := s.store.ListEnabledIrrigationSchedules(ctx)
	if err != nil {
		return err
	}

	now := time.Now().In(time.Local)
	var firstErr error

	for _, sched := range schedules {
		runAt, ok := todaysRun(sched, now)
		if !ok || now.Before(runAt) {
			continue
		}
		// Already handled, or created/edited after its time today: that
		// run is not owed any more.
		if sched.LastTriggeredAt.Valid && !sched.LastTriggeredAt.Time.Before(runAt) {
			continue
		}
		if sched.UpdatedAt.After(runAt) {
			continue
		}

		device, err := s.store.GetDeviceByID(ctx, sched.DeviceID)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}

		if !now.Before(runAt.Add(scheduleGraceWindow)) {
			firstErr = errors.Join(firstErr, s.reportMissedRun(ctx, sched, device, runAt, now))
			continue
		}

		// HUMIDITY: water only when the soil is below the target. It used to
		// start anyway and stop ~20 s later, with a "starting soon" push and
		// a fake irrigation in the history.
		if sched.IrrigationMode == "HUMIDITY" && sched.MoistureThreshold.Valid &&
			device.SoilMoisture.Valid && device.SoilMoisture.Int32 >= sched.MoistureThreshold.Int32 {
			firstErr = errors.Join(firstErr, s.markRunHandled(ctx, sched.ID, now))
			continue
		}

		duration := sched.DurationSeconds
		_, err = s.fireIrrigationCommand(ctx, device, sched.UserID, "START", &duration, sql.NullInt64{Int64: sched.ID, Valid: true})
		switch {
		case err == nil, errors.Is(err, ErrDeviceAlreadyIrrigating):
			firstErr = errors.Join(firstErr, s.markRunHandled(ctx, sched.ID, now))
		case errors.Is(err, ErrDeviceOffline), errors.Is(err, ErrDeviceHasPendingCommand),
			errors.Is(err, ErrDeviceInactive):
			// Expected while the sensor is away: try again next tick.
		default:
			firstErr = errors.Join(firstErr, err)
		}
	}

	return firstErr
}

// todaysRun is the time the schedule runs today, if it runs today.
func todaysRun(sched db.IrrigationSchedule, now time.Time) (time.Time, bool) {
	if !scheduleRunsOnWeekday(sched.DaysOfWeek, now.Weekday()) {
		return time.Time{}, false
	}
	return time.Date(now.Year(), now.Month(), now.Day(),
		sched.StartTime.Hour(), sched.StartTime.Minute(), 0, 0, now.Location()), true
}

func (s *irrigationService) markRunHandled(ctx context.Context, scheduleID int64, now time.Time) error {
	return s.store.UpdateIrrigationScheduleLastTriggered(ctx, db.UpdateIrrigationScheduleLastTriggeredParams{
		ID:              scheduleID,
		LastTriggeredAt: sql.NullTime{Time: now, Valid: true},
	})
}

// reportMissedRun tells the user a scheduled irrigation did not happen, and
// marks the run handled so they are told only once.
func (s *irrigationService) reportMissedRun(ctx context.Context, sched db.IrrigationSchedule, device db.Device, runAt, now time.Time) error {
	reason := "O sistema não conseguiu enviar o comando a tempo."
	if !device.IsOnline {
		reason = "O sensor estava offline."
	}
	title := "Irrigação agendada não aconteceu"
	body := fmt.Sprintf("%s não irrigou às %s. %s", device.Name, runAt.Format("15:04"), reason)
	return errors.Join(
		s.notificationService.CreateAndDeliver(ctx, sched.UserID, NotificationTypeIrrigationFailure, title, body),
		s.markRunHandled(ctx, sched.ID, now),
	)
}

// ProcessUpcomingIrrigationNotifications warns users a few minutes before an
// enabled schedule is about to fire automatically, so there's a heads-up
// before the irrigation actually starts (not just at the exact instant).
// nextRunWithinLeadWindow returns the schedule's run that starts within the
// lead time from now, if any. It looks at today and tomorrow: a run just
// after midnight has its lead window on the previous day, and judging only
// by today's date and weekday would never announce it.
func nextRunWithinLeadWindow(sched db.IrrigationSchedule, now time.Time) (time.Time, bool) {
	for _, day := range []time.Time{now, now.AddDate(0, 0, 1)} {
		if !scheduleRunsOnWeekday(sched.DaysOfWeek, day.Weekday()) {
			continue
		}
		scheduledAt := time.Date(day.Year(), day.Month(), day.Day(), sched.StartTime.Hour(), sched.StartTime.Minute(), 0, 0, now.Location())
		if !now.Before(scheduledAt.Add(-irrigationScheduleLeadTime)) && now.Before(scheduledAt) {
			return scheduledAt, true
		}
	}
	return time.Time{}, false
}

func (s *irrigationService) ProcessUpcomingIrrigationNotifications(ctx context.Context) error {
	schedules, err := s.store.ListEnabledIrrigationSchedules(ctx)
	if err != nil {
		return err
	}

	now := time.Now().In(time.Local)
	var firstErr error

	for _, sched := range schedules {
		scheduledAt, due := nextRunWithinLeadWindow(sched, now)
		if !due {
			continue
		}
		// Already announced for this run (the worker ticks more than once
		// inside the window).
		if sched.LeadNotifiedAt.Valid && !sched.LeadNotifiedAt.Time.Before(scheduledAt.Add(-irrigationScheduleLeadTime)) {
			continue
		}

		device, err := s.store.GetDeviceByID(ctx, sched.DeviceID)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}

		title := "Irrigação automática em breve"
		body := fmt.Sprintf("%s vai começar a irrigar em até %d minutos.", device.Name, int(irrigationScheduleLeadTime.Minutes()))
		if err := s.notificationService.CreateAndDeliver(ctx, sched.UserID, NotificationTypeAutoIrrigationStart, title, body); err != nil {
			firstErr = errors.Join(firstErr, err)
		}

		if err := s.store.UpdateIrrigationScheduleLeadNotified(ctx, db.UpdateIrrigationScheduleLeadNotifiedParams{
			ID:             sched.ID,
			LeadNotifiedAt: sql.NullTime{Time: now, Valid: true},
		}); err != nil {
			firstErr = errors.Join(firstErr, err)
		}
	}

	return firstErr
}

// ProcessScheduledIrrigationCompletion stops every running irrigation, manual
// or scheduled, once the duration it was started with has elapsed or, for a
// HUMIDITY schedule, once the soil reaches the schedule's target. The
// duration lives on the action itself, so an irrigation whose schedule was
// deleted meanwhile is still stopped.
//
// A device that is offline at that point can't receive a STOP: the record is
// closed so the device isn't stuck as "irrigating", and the user is told. If
// the valve is in fact still open, the device reports is_irrigating when it
// reconnects and STOP is accepted again.
func (s *irrigationService) ProcessScheduledIrrigationCompletion(ctx context.Context) error {
	rows, err := s.store.ListActiveIrrigationActions(ctx)
	if err != nil {
		return err
	}

	now := time.Now()
	var firstErr error

	for _, row := range rows {
		seconds := defaultManualIrrigationSeconds
		if row.DurationSeconds.Valid && row.DurationSeconds.Int32 > 0 {
			seconds = row.DurationSeconds.Int32
		}
		elapsed := now.Sub(row.StartedAt)
		reachedThreshold := row.IrrigationMode.Valid && row.IrrigationMode.String == "HUMIDITY" &&
			row.MoistureThreshold.Valid && row.SoilMoisture.Valid &&
			row.SoilMoisture.Int32 >= row.MoistureThreshold.Int32

		if elapsed < time.Duration(seconds)*time.Second && !reachedThreshold {
			continue
		}

		if !row.DeviceIsOnline {
			if err := s.closeUnreachableIrrigation(ctx, row); err != nil {
				firstErr = errors.Join(firstErr, err)
			}
			continue
		}

		device, err := s.store.GetDevice(ctx, row.DeviceUuid)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}

		_, err = s.fireIrrigationCommand(ctx, device, row.UserID, "STOP", nil, row.ScheduleID)
		// A STOP already on its way is the expected state between ticks.
		if err != nil && !errors.Is(err, ErrDeviceHasPendingCommand) {
			firstErr = errors.Join(firstErr, err)
		}
	}

	return firstErr
}

func (s *irrigationService) closeUnreachableIrrigation(ctx context.Context, row db.ListActiveIrrigationActionsRow) error {
	closed, err := s.store.FinishActiveIrrigationActionByDevice(ctx, db.FinishActiveIrrigationActionByDeviceParams{
		DeviceID:     row.DeviceID,
		ErrorMessage: sql.NullString{String: "Dispositivo offline ao fim da irrigação", Valid: true},
	})
	if err != nil || len(closed) == 0 {
		return err
	}

	device, err := s.store.GetDevice(ctx, row.DeviceUuid)
	if err != nil {
		return err
	}
	title := "Não foi possível desligar a irrigação"
	body := fmt.Sprintf("%s ficou offline antes do fim da irrigação. Confira a válvula no local.", device.Name)
	return s.notificationService.CreateAndDeliver(ctx, row.UserID, NotificationTypeIrrigationFailure, title, body)
}

// normalizeScheduleMode defaults an empty mode to DURATION and requires
// moisture_threshold whenever the mode is HUMIDITY.
func normalizeScheduleMode(mode string, threshold *int32) (string, sql.NullInt32, error) {
	if mode == "" {
		mode = "DURATION"
	}
	if mode == "HUMIDITY" {
		if threshold == nil {
			return "", sql.NullInt32{}, errors.New("moisture_threshold is required when irrigation_mode is HUMIDITY")
		}
		return mode, sql.NullInt32{Int32: *threshold, Valid: true}, nil
	}
	return mode, sql.NullInt32{}, nil
}

func scheduleRunsOnWeekday(daysOfWeek string, weekday time.Weekday) bool {
	for _, part := range strings.Split(daysOfWeek, ",") {
		day, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		if time.Weekday(day) == weekday {
			return true
		}
	}
	return false
}

func validateScheduleDays(value string) error {
	parts := strings.Split(value, ",")
	if len(parts) == 0 || len(parts) > 7 {
		return errors.New("days_of_week must contain between 1 and 7 unique days from 0 to 6")
	}
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if len(part) != 1 || part[0] < '0' || part[0] > '6' {
			return errors.New("days_of_week must contain days from 0 to 6 separated by commas")
		}
		if _, ok := seen[part]; ok {
			return errors.New("days_of_week cannot contain duplicate days")
		}
		seen[part] = struct{}{}
	}
	return nil
}

func buildConsumptionWindow(now time.Time, period string) (consumptionWindow, error) {
	switch period {
	case "day":
		currentStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		currentEnd := currentStart.Add(24 * time.Hour)
		return consumptionWindow{
			currentStart:   currentStart,
			currentEnd:     currentEnd,
			previousStart:  currentStart.Add(-24 * time.Hour),
			previousEnd:    currentStart,
			bucketDuration: time.Hour,
			buckets:        buildHourlyBuckets(currentStart, 24),
		}, nil
	case "week":
		currentStart := startOfISOWeek(now)
		currentEnd := currentStart.Add(7 * 24 * time.Hour)
		return consumptionWindow{
			currentStart:   currentStart,
			currentEnd:     currentEnd,
			previousStart:  currentStart.Add(-7 * 24 * time.Hour),
			previousEnd:    currentStart,
			bucketDuration: 24 * time.Hour,
			buckets:        buildDailyBuckets(currentStart, 7),
		}, nil
	case "month":
		currentStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		currentEnd := currentStart.AddDate(0, 1, 0)
		bucketCount := int(currentEnd.Sub(currentStart) / (24 * time.Hour))
		return consumptionWindow{
			currentStart:   currentStart,
			currentEnd:     currentEnd,
			previousStart:  currentStart.AddDate(0, -1, 0),
			previousEnd:    currentStart,
			bucketDuration: 24 * time.Hour,
			buckets:        buildDailyBuckets(currentStart, bucketCount),
		}, nil
	default:
		return consumptionWindow{}, fmt.Errorf("invalid period: %s", period)
	}
}

func startOfISOWeek(now time.Time) time.Time {
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	start := now.AddDate(0, 0, -(weekday - 1))
	return time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, now.Location())
}

func buildHourlyBuckets(start time.Time, count int) []consumptionBucket {
	buckets := make([]consumptionBucket, 0, count)
	for i := 0; i < count; i++ {
		bucketStart := start.Add(time.Duration(i) * time.Hour)
		buckets = append(buckets, consumptionBucket{label: bucketStart.Format("15h")})
	}
	return buckets
}

func buildDailyBuckets(start time.Time, count int) []consumptionBucket {
	weekdayLabels := map[time.Weekday]string{
		time.Monday:    "Seg",
		time.Tuesday:   "Ter",
		time.Wednesday: "Qua",
		time.Thursday:  "Qui",
		time.Friday:    "Sex",
		time.Saturday:  "Sab",
		time.Sunday:    "Dom",
	}

	buckets := make([]consumptionBucket, 0, count)
	for i := 0; i < count; i++ {
		bucketStart := start.AddDate(0, 0, i)
		label := bucketStart.Format("02")
		if count == 7 {
			label = weekdayLabels[bucketStart.Weekday()]
		}
		buckets = append(buckets, consumptionBucket{label: label})
	}
	return buckets
}

// cropProfile checks the crop fields: none (keep or leave unset), or all
// three naming a known combination.
func cropProfile(f dto.CropProfileFields) (crop, phase, soil sql.NullString, err error) {
	if f.Crop == nil && f.CropPhase == nil && f.SoilType == nil {
		return crop, phase, soil, nil
	}
	if f.Crop == nil || f.CropPhase == nil || f.SoilType == nil ||
		!crops.Valid(*f.Crop, *f.CropPhase, *f.SoilType) {
		return crop, phase, soil, ErrInvalidCropProfile
	}
	return sql.NullString{String: *f.Crop, Valid: true},
		sql.NullString{String: *f.CropPhase, Valid: true},
		sql.NullString{String: *f.SoilType, Valid: true}, nil
}
