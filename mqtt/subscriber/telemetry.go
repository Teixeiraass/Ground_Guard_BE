package subscriber

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/mqtt"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/Teixeiraass/ground_guard_be/websocket"
	"github.com/google/uuid"
)

type TelemetrySubscriber struct {
	client     client.Client
	store      db.Store
	hub        *websocket.Hub
	otaHandler OtaEventHandler
}

// OtaEventHandler processes firmware-update progress reported by controllers.
type OtaEventHandler interface {
	HandleOtaEvent(ctx context.Context, deviceUID string, event mqtt.OtaEventPayload) error
}

func (s *TelemetrySubscriber) SetOtaEventHandler(h OtaEventHandler) {
	s.otaHandler = h
}

const maxControllerConfigurationAttempts int32 = 5

type IrrigationEventPayload struct {
	CommandID string `json:"command_id"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	Action    string `json:"action,omitempty"`
}

const (
	IrrigationActionActive   = "ATIVO"
	IrrigationActionFinished = "FINALIZADO"

	// stateCloseMinAgeSeconds: an irrigation younger than this is not closed
	// by a "not irrigating" state report, which may be older than its START.
	stateCloseMinAgeSeconds = 20
)

func NewTelemetrySubscriber(
	c client.Client,
	store db.Store,
	hub *websocket.Hub,
) *TelemetrySubscriber {

	return &TelemetrySubscriber{
		client: c,
		store:  store,
		hub:    hub,
	}
}

type DeviceStatePayload struct {
	IsIrrigating bool   `json:"is_irrigating"`
	IsOnline     bool   `json:"is_online"`
	Status       string `json:"status"`
}

func (s *TelemetrySubscriber) retryControllerConfiguration(ctx context.Context, deviceUID string) error {
	controller, err := s.store.GetControllerDeviceByUID(ctx, deviceUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	command, err := s.store.GetLatestControllerDeviceConfigurationCommand(ctx, controller.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// SENT without an ack is re-sent too: a controller can only log in to the
	// broker after its owner's claim registered its credentials, so it is
	// never subscribed when the claim first publishes the command. The
	// command is idempotent and stops once the controller acks SUCCESS.
	if command.Status != "PENDING" && command.Status != "SENT" {
		return nil
	}

	payload, err := mqtt.NewControllerConfigurationCommand(
		command.Uuid.String(),
		controller.Uuid.String(),
		command.Timezone,
	)
	if err != nil {
		return err
	}

	status := "SENT"
	var publishErr error
	if _, noop := s.client.(*client.NoopClient); noop {
		publishErr = fmt.Errorf("mqtt client is disabled")
		status = "PENDING"
	} else {
		publishErr = s.client.Publish(mqtt.DeviceCommandTopic(s.client.TopicPrefix(), deviceUID), payload)
		if publishErr != nil {
			status = "PENDING"
		}
	}
	if command.Attempts+1 >= maxControllerConfigurationAttempts && publishErr != nil {
		status = "FAILED"
	}
	nextAttempt := time.Now().Add(time.Duration(1<<minInt32(command.Attempts, 5)) * time.Second)
	_, err = s.store.MarkControllerDeviceConfigurationAttempt(ctx, db.MarkControllerDeviceConfigurationAttemptParams{
		Uuid:          command.Uuid,
		NextAttemptAt: util.ToNullTime(nextAttempt),
		Status:        status,
		ErrorMessage: sql.NullString{
			String: func() string {
				if publishErr != nil {
					return publishErr.Error()
				}
				return ""
			}(),
			Valid: publishErr != nil,
		},
	})
	return err
}

func minInt32(value, max int32) int32 {
	if value < max {
		return value
	}
	return max
}

func nullBool(v *bool) sql.NullBool {
	if v == nil {
		return sql.NullBool{}
	}
	return sql.NullBool{Bool: *v, Valid: true}
}

func nullInt32(v *int32) sql.NullInt32 {
	if v == nil {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: *v, Valid: true}
}

func (s *TelemetrySubscriber) RetryPendingControllerConfiguration(ctx context.Context, deviceUID string) error {
	return s.retryControllerConfiguration(ctx, deviceUID)
}

func (s *TelemetrySubscriber) RetryAllPendingControllerConfigurations(ctx context.Context) error {
	commands, err := s.store.GetPendingControllerDeviceConfigurationCommands(ctx, maxControllerConfigurationAttempts)
	if err != nil {
		return err
	}
	for _, command := range commands {
		controller, err := s.store.GetControllerDeviceByID(ctx, command.ControllerDeviceID)
		if err != nil {
			return err
		}
		if err := s.retryControllerConfiguration(ctx, controller.ControllerDeviceUid); err != nil {
			return err
		}
	}
	return nil
}

func (s *TelemetrySubscriber) Start() error {
	if reconnectClient, ok := s.client.(client.ReconnectAwareClient); ok {
		reconnectClient.SetOnConnect(func() {
			if err := s.subscribeTopics(); err != nil {
				log.Printf("mqtt subscription restore error: %v", err)
			}
			if err := s.RetryAllPendingControllerConfigurations(context.Background()); err != nil {
				fmt.Printf("mqtt controller configuration retry error: %v\n", err)
			}
		})
	}
	return s.subscribeTopics()
}

func (s *TelemetrySubscriber) subscribeTopics() error {
	if err := s.client.Subscribe(
		mqtt.DeviceTelemetryWildcard(s.client.TopicPrefix()),
		s.handleTelemetryMessage,
	); err != nil {
		return err
	}
	if err := s.client.Subscribe(
		mqtt.DeviceEventWildcard(s.client.TopicPrefix()),
		s.handleEventMessage,
	); err != nil {
		return err
	}

	if err := s.client.Subscribe(
		mqtt.DeviceStateWildcard(s.client.TopicPrefix()),
		s.handleStateMessage,
	); err != nil {
		return err
	}

	return nil
}

func (s *TelemetrySubscriber) handleTelemetryMessage(topic string, payload []byte) {
	log.Printf("mqtt telemetry received topic=%s payload_bytes=%d", topic, len(payload))
	if err := s.HandleTelemetry(context.Background(), topic, payload); err != nil {
		fmt.Printf("mqtt telemetry error on topic %s: %v\n", topic, err)
		return
	}
	log.Printf("mqtt telemetry processed topic=%s", topic)
}

func (s *TelemetrySubscriber) handleEventMessage(topic string, payload []byte) {
	if err := s.HandleEvent(context.Background(), topic, payload); err != nil {
		fmt.Printf("mqtt event error on topic %s: %v\n", topic, err)
	}
}

func (s *TelemetrySubscriber) handleStateMessage(topic string, payload []byte) {
	log.Printf("mqtt state received topic=%s payload_bytes=%d", topic, len(payload))
	if err := s.HandleState(context.Background(), topic, payload); err != nil {
		fmt.Printf("mqtt state error on topic %s: %v\n", topic, err)
		return
	}
	log.Printf("mqtt state processed topic=%s", topic)
}

func (s *TelemetrySubscriber) HandleEvent(ctx context.Context, topic string, payload []byte) error {
	deviceUID, ok := mqtt.DeviceUIDFromEventTopic(s.client.TopicPrefix(), topic)
	if !ok {
		return fmt.Errorf("invalid event topic: %s", topic)
	}

	var otaEvent mqtt.OtaEventPayload
	if err := json.Unmarshal(payload, &otaEvent); err == nil && otaEvent.OtaStatus != "" {
		if s.otaHandler == nil {
			return fmt.Errorf("ota event received but no handler is configured")
		}
		return s.otaHandler.HandleOtaEvent(ctx, deviceUID, otaEvent)
	}

	var event IrrigationEventPayload
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("invalid event payload: %w", err)
	}

	switch event.Status {
	case "SUCCESS", "FAILED":
	default:
		return fmt.Errorf("invalid status %s", event.Status)
	}

	commandUUID, err := uuid.Parse(event.CommandID)
	if err != nil {
		return fmt.Errorf("invalid command id: %w", err)
	}

	controllerCommand, controllerErr := s.store.GetControllerDeviceConfigurationCommand(ctx, commandUUID)
	if controllerErr == nil {
		controller, err := s.store.GetControllerDeviceByUID(ctx, deviceUID)
		if err != nil {
			return fmt.Errorf("failed to get controller device: %w", err)
		}
		if controllerCommand.ControllerDeviceID != controller.ID {
			return fmt.Errorf("controller device mismatch")
		}
		if controllerCommand.Status == "ACKNOWLEDGED" || controllerCommand.Status == "FAILED" {
			return nil
		}
		status := "ACKNOWLEDGED"
		if event.Status == "FAILED" {
			status = "FAILED"
		}
		_, err = s.store.UpdateControllerDeviceConfigurationStatus(ctx, db.UpdateControllerDeviceConfigurationStatusParams{
			Uuid:   commandUUID,
			Status: status,
			ErrorMessage: sql.NullString{
				String: event.Error,
				Valid:  event.Error != "",
			},
		})
		return err
	}
	if !errors.Is(controllerErr, sql.ErrNoRows) {
		return controllerErr
	}

	command, err := s.store.GetIrrigationCommand(ctx, commandUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("command not found")
		}
		return err
	}

	// TIMEOUT is only the server giving up waiting: an answer that arrives
	// later still says what the valve did, and dropping it left an open
	// valve with no record that STOP could close.
	if command.Status != "PENDING" && command.Status != "TIMEOUT" {
		return nil
	}

	device, err := s.store.GetDeviceByUID(ctx, deviceUID)
	if err != nil {
		return fmt.Errorf("failed to get device: %w", err)
	}

	if command.DeviceID != device.ID {
		return fmt.Errorf("device mismatch")
	}

	ackErr := sql.NullString{String: event.Error, Valid: event.Error != ""}
	if command.Status == "TIMEOUT" {
		command, err = s.store.AcceptLateIrrigationCommandAck(ctx, db.AcceptLateIrrigationCommandAckParams{
			Uuid: command.Uuid, Status: event.Status, ErrorMessage: ackErr,
		})
	} else {
		command, err = s.store.UpdateIrrigationCommandStatus(ctx, db.UpdateIrrigationCommandStatusParams{
			Uuid: command.Uuid, Status: event.Status, ErrorMessage: ackErr,
		})
	}
	if errors.Is(err, sql.ErrNoRows) {
		// The timeout job or a duplicate delivery got there first.
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to update command: %w", err)
	}

	if event.Status != "SUCCESS" {
		return nil
	}

	switch command.Action {
	case "START":
		triggerType := "MANUAL"
		if command.ScheduleID.Valid {
			triggerType = "AGENDADO"
		}

		action, err := s.store.CreateIrrigationAction(ctx, db.CreateIrrigationActionParams{
			DeviceID:        device.ID,
			UserID:          command.UserID,
			DurationSeconds: command.DurationSeconds,
			Status:          IrrigationActionActive,
			TriggerType:     triggerType,
			ScheduleID:      command.ScheduleID,
		})
		if _, dup := util.UniqueViolation(err); dup {
			// Already recorded as running (one active row per device):
			// attach this command to it instead of opening a second one.
			action, err = s.store.GetActiveIrrigationActionByDevice(ctx, device.ID)
		}
		if err != nil {
			return fmt.Errorf("failed to create irrigation action: %w", err)
		}

		_, err = s.store.LinkIrrigationCommandAction(ctx, db.LinkIrrigationCommandActionParams{
			ID: command.ID,
			IrrigationActionID: sql.NullInt64{
				Int64: action.ID,
				Valid: true,
			},
		})
		if err != nil {
			return err
		}
	case "STOP":
		action, err := s.store.GetActiveIrrigationActionByDevice(ctx, device.ID)
		if errors.Is(err, sql.ErrNoRows) {
			// Already closed by the device's own state report.
			return nil
		}
		if err != nil {
			return err
		}

		_, err = s.store.UpdateIrrigationAction(ctx, db.UpdateIrrigationActionParams{
			Uuid: action.Uuid,
			FinishedAt: sql.NullTime{
				Time:  time.Now(),
				Valid: true,
			},
			DurationSeconds: sql.NullInt32{
				Int32: int32(time.Since(action.StartedAt).Seconds()),
				Valid: true,
			},
			Status: IrrigationActionFinished,
		})
		if err != nil {
			return err
		}

		_, err = s.store.LinkIrrigationCommandAction(ctx, db.LinkIrrigationCommandActionParams{
			ID: command.ID,
			IrrigationActionID: sql.NullInt64{
				Int64: action.ID,
				Valid: true,
			},
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *TelemetrySubscriber) HandleState(ctx context.Context, topic string, payload []byte) error {

	deviceUID, ok := mqtt.DeviceUIDFromStateTopic(s.client.TopicPrefix(), topic)
	if !ok {
		return fmt.Errorf("invalid state topic")
	}

	var state DeviceStatePayload

	if err := json.Unmarshal(payload, &state); err != nil {
		return err
	}
	isOnline := state.IsOnline
	status := state.Status
	if status != "" {
		switch status {
		case mqtt.DeviceStatusOnline, "ONLINE":
			isOnline = true
			status = mqtt.DeviceStatusOnline
		case mqtt.DeviceStatusOffline, "OFFLINE":
			isOnline = false
			status = mqtt.DeviceStatusOffline
		default:
			return fmt.Errorf("invalid state status %s", status)
		}
	} else if isOnline {
		status = mqtt.DeviceStatusOnline
	} else {
		status = mqtt.DeviceStatusOffline
	}

	controller, controllerErr := s.store.GetControllerDeviceByUID(ctx, deviceUID)
	if controllerErr == nil {
		updatedController, updateErr := s.store.UpdateControllerDeviceState(ctx, db.UpdateControllerDeviceStateParams{
			ControllerDeviceUid: deviceUID,
			IsOnline:            isOnline,
		})
		if updateErr != nil {
			return updateErr
		}
		if isOnline {
			if err := s.retryControllerConfiguration(ctx, deviceUID); err != nil {
				fmt.Printf("mqtt controller configuration retry error on state for %s: %v\n", deviceUID, err)
			}
		}
		if controller.UserID.Valid && s.hub != nil {
			s.broadcastToController(ctx, controller.ID, controller.UserID.Int64, map[string]any{
				"type":            "controller_device_state",
				"device_uid":      deviceUID,
				"controller_uuid": updatedController.Uuid,
				"status":          status,
				"is_irrigating":   state.IsIrrigating,
				"is_online":       isOnline,
			})
		}
		log.Printf("mqtt state controller updated device_uid=%s status=%s is_online=%t websocket_user_id=%d",
			deviceUID, status, isOnline, controller.UserID.Int64)
		return nil
	}
	if !errors.Is(controllerErr, sql.ErrNoRows) {
		return controllerErr
	}

	updatedDevice, err := s.store.UpdateDeviceState(ctx, db.UpdateDeviceStateParams{
		DeviceUid:    deviceUID,
		IsIrrigating: state.IsIrrigating,
		IsOnline:     isOnline,
	})
	if err != nil {
		return err
	}

	// An online sensor saying it is not irrigating closes the running
	// record: it stopped on its own (firmware safety limit, reboot) or its
	// STOP answer was lost. The minimum age keeps a late state message from
	// closing an irrigation that has just started. An offline sensor says
	// nothing about the valve, so its record stays as it is.
	if isOnline && !state.IsIrrigating {
		if _, err := s.store.FinishActiveIrrigationActionByDevice(ctx, db.FinishActiveIrrigationActionByDeviceParams{
			DeviceID:      updatedDevice.ID,
			ErrorMessage:  sql.NullString{String: "Encerrada pelo estado informado pelo dispositivo", Valid: true},
			MinAgeSeconds: stateCloseMinAgeSeconds,
		}); err != nil {
			return fmt.Errorf("close finished irrigation: %w", err)
		}
	}

	if s.hub != nil {
		s.broadcastToDeviceAudience(ctx, deviceUID, map[string]any{
			"type":          "device_state",
			"device_uid":    deviceUID,
			"is_irrigating": state.IsIrrigating,
			"is_online":     isOnline,
		})
	}
	log.Printf("mqtt state device updated device_uid=%s status=%s is_online=%t",
		deviceUID, status, isOnline)

	return nil
}

func (s *TelemetrySubscriber) HandleTelemetry(ctx context.Context, topic string, payload []byte) error {
	deviceUID, ok := mqtt.DeviceUIDFromTelemetryTopic(s.client.TopicPrefix(), topic)
	if !ok {
		return fmt.Errorf("invalid telemetry topic: %s", topic)
	}

	var telemetry mqtt.TelemetryPayload
	if err := json.Unmarshal(payload, &telemetry); err != nil {
		return fmt.Errorf("invalid telemetry payload: %w", err)
	}
	status := telemetry.Status
	if status == "" {
		status = mqtt.DeviceStatusOnline
	}

	controller, controllerErr := s.store.GetControllerDeviceByUID(ctx, deviceUID)
	if controllerErr == nil {
		updatedController, err := s.store.UpdateControllerDeviceTelemetryByUID(ctx, db.UpdateControllerDeviceTelemetryByUIDParams{
			ControllerDeviceUid: deviceUID,
			LastSeen:            util.ToNullTime(time.Now()),
			IpAddress:           util.ToInet(telemetry.IPAddress),
			WifiSsid:            util.ToNullString(telemetry.WifiSSID),
		})
		if err != nil {
			return fmt.Errorf("update controller device telemetry: %w", err)
		}
		if telemetry.FirmwareVersion != "" && util.IsValidVersion(telemetry.FirmwareVersion) &&
			(telemetry.FirmwareVersion != updatedController.FirmwareVersion ||
				telemetry.FirmwareBuild != updatedController.FirmwareBuild.String) {
			updatedController, err = s.store.UpdateControllerDeviceFirmware(ctx, db.UpdateControllerDeviceFirmwareParams{
				ID:              updatedController.ID,
				FirmwareVersion: telemetry.FirmwareVersion,
				FirmwareBuild:   sql.NullString{String: telemetry.FirmwareBuild, Valid: telemetry.FirmwareBuild != ""},
			})
			if err != nil {
				return fmt.Errorf("update controller firmware version: %w", err)
			}
		}
		if err := s.retryControllerConfiguration(ctx, deviceUID); err != nil {
			fmt.Printf("mqtt controller configuration retry error on telemetry for %s: %v\n", deviceUID, err)
		}
		if controller.UserID.Valid && s.hub != nil {
			s.broadcastToController(ctx, controller.ID, controller.UserID.Int64, map[string]any{
				"type":                  "controller_device_telemetry",
				"device_uid":            deviceUID,
				"controller_uuid":       updatedController.Uuid,
				"status":                status,
				"is_online":             true,
				"ip_address":            telemetry.IPAddress,
				"wifi_ssid":             telemetry.WifiSSID,
				"provisioning_required": telemetry.ProvisioningRequired,
				"last_seen":             updatedController.LastSeen.Time,
			})
		}
		log.Printf("mqtt telemetry controller updated device_uid=%s status=%s ip=%s wifi_ssid=%s websocket_user_id=%d",
			deviceUID, status, telemetry.IPAddress, telemetry.WifiSSID, controller.UserID.Int64)
		return nil
	}
	if !errors.Is(controllerErr, sql.ErrNoRows) {
		return fmt.Errorf("find controller device by uid: %w", controllerErr)
	}

	moisture, moistureValid := telemetry.ValidSoilMoisture()

	device, err := s.store.UpdateDeviceTelemetryByUID(ctx, db.UpdateDeviceTelemetryByUIDParams{
		DeviceUid:    deviceUID,
		LastSeen:     util.ToNullTime(time.Now()),
		Status:       status,
		SoilMoisture: sql.NullInt32{Int32: moisture, Valid: moistureValid},
		SoilSensorOk: nullBool(telemetry.SensorOK),
		SoilRaw:      nullInt32(telemetry.SoilRaw),
		WifiRssi:     nullInt32(telemetry.RSSI),
		BatteryLevel: validBattery(telemetry.Battery),
	})
	if err != nil {
		return fmt.Errorf("update device telemetry: %w", err)
	}

	if moistureValid {
		latestHistory, err := s.store.GetLatestDeviceSensorHistory(ctx, device.ID)
		shouldInsertHistory := false
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				shouldInsertHistory = true
			} else {
				return fmt.Errorf("failed to get latest sensor history: %w", err)
			}
		} else if time.Since(latestHistory.CreatedAt) >= 5*time.Minute {
			shouldInsertHistory = true
		}

		if shouldInsertHistory {
			_, err = s.store.CreateDeviceSensorHistory(ctx, db.CreateDeviceSensorHistoryParams{
				DeviceID:     device.ID,
				SoilMoisture: moisture,
			})
			if err != nil {
				return fmt.Errorf("failed to create sensor history: %w", err)
			}
		}
	}

	if s.hub != nil {
		event := map[string]any{
			"type":       "device_telemetry",
			"device_uid": deviceUID,
			"wifi_ssid":  telemetry.WifiSSID,
			"ip_address": telemetry.IPAddress,
		}
		if moistureValid {
			event["soil_moisture"] = moisture
		}
		if telemetry.SensorOK != nil {
			event["sensor_ok"] = *telemetry.SensorOK
		}
		if b := validBattery(telemetry.Battery); b.Valid {
			event["battery"] = b.Int32
		}
		s.broadcastToDeviceAudience(ctx, deviceUID, event)
	}
	log.Printf("mqtt telemetry device updated device_uid=%s status=%s ip=%s wifi_ssid=%s",
		deviceUID, status, telemetry.IPAddress, telemetry.WifiSSID)

	return nil
}

// validBattery drops readings outside 0–100 (a broken divider or garbage).
func validBattery(v *int32) sql.NullInt32 {
	if v == nil || *v < 0 || *v > 100 {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: *v, Valid: true}
}

// broadcastToDeviceAudience sends a sensor's live event to its owner and
// to every member of its property.
func (s *TelemetrySubscriber) broadcastToDeviceAudience(ctx context.Context, deviceUID string, payload any) {
	users, err := s.store.ListDeviceAudienceByUID(ctx, deviceUID)
	if err != nil {
		log.Printf("mqtt websocket audience lookup failed device_uid=%s: %v", deviceUID, err)
		return
	}
	for _, userID := range users {
		s.hub.BroadcastToUser(userID, payload)
	}
}

// broadcastToController sends a controller's live event to its owner and
// members.
func (s *TelemetrySubscriber) broadcastToController(ctx context.Context, controllerID, ownerID int64, payload any) {
	s.hub.BroadcastToUser(ownerID, payload)
	members, err := s.store.ListControllerMemberUserIDs(ctx, controllerID)
	if err != nil {
		log.Printf("mqtt websocket member lookup failed controller_id=%d: %v", controllerID, err)
		return
	}
	for _, userID := range members {
		s.hub.BroadcastToUser(userID, payload)
	}
}
