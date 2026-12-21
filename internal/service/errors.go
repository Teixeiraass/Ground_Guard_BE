package service

import "errors"

// Sentinel errors shared across services. Handlers decide the HTTP status
// with errors.Is, never by comparing error text, so a reworded message can't
// silently turn a 403 into a 500.
var (
	// ErrAlreadyExists: a unique constraint was hit (duplicate UID, etc.).
	ErrAlreadyExists = errors.New("unique_violation")
	// ErrUnauthorized: wrong credentials, or an account that may not log in.
	// Deliberately vague: the caller must not learn which.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrInvalidSession: the session isn't the caller's.
	ErrInvalidSession = errors.New("invalid session")

	// ErrDeviceNotInController: the sensor isn't linked to a controller the
	// caller owns.
	ErrDeviceNotInController = errors.New("device doesn't belong to controller device")

	// Irrigation commands refused because of the device's current state.
	ErrDeviceInactive          = errors.New("device is inactive, cannot send command")
	ErrDeviceHasPendingCommand = errors.New("device already has a pending command")
	ErrDeviceAlreadyIrrigating = errors.New("device is already irrigating")
	ErrDeviceNotIrrigating     = errors.New("device is not irrigating")
	ErrDeviceOffline           = errors.New("device is offline, cannot send command")
	// ErrStopIrrigationFirst: unlinking now would leave a valve open that
	// nobody could close any more.
	ErrStopIrrigationFirst = errors.New("stop the irrigation before unlinking the device")

	ErrInvalidStartTime        = errors.New("start_time must use HH:MM format")
	ErrInvalidCropProfile      = errors.New("crop, crop_phase and soil_type must be sent together and come from GET /crop_profiles")
	ErrGroupHasNoDevices       = errors.New("group has no devices")
	ErrUnknownNotificationType = errors.New("unknown notification type")
	ErrMqttDisabled            = errors.New("mqtt client is disabled")

	// Sharing a property.
	ErrInviteNotFound      = errors.New("invite code is invalid, expired or already used")
	ErrInviteOwnController = errors.New("you already own this controller")
	ErrTooManyMembers      = errors.New("this controller already has the maximum number of members")
	ErrTooManyInvites      = errors.New("this controller already has the maximum number of open invites")
	ErrMemberNotFound      = errors.New("member not found")
	ErrInvalidMemberRole   = errors.New("role must be OPERATOR or VIEWER")

	// WhatsApp alerts.
	ErrWhatsappUnavailable = errors.New("whatsapp alerts are not available")
	ErrInvalidPhone        = errors.New("phone must be a full number with country code, e.g. +5511999998888")
	ErrInvalidWhatsappCode = errors.New("the code is wrong or expired")
	ErrWhatsappNotVerified = errors.New("confirm the number with the code first")
)
