package dto

import (
	"database/sql"
	"math"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/google/uuid"
)

type CreateIrrigationPreferenceRequest struct {
	DeviceUUID           string  `json:"device_uuid" binding:"required,uuid"`
	IrrigationMode       string  `json:"irrigation_mode" binding:"required,oneof=INTELIGENTE MANUAL"`
	MoistureThreshold    int32   `json:"moisture_threshold" binding:"required,min=1,max=100"`
	DryTimeMinutes       int32   `json:"dry_time_minutes" binding:"required,min=1,max=10080"`
	MaxIrrigationsPerDay int32   `json:"max_irrigation_per_day" binding:"required,min=1,max=48"`
	StartHour            *string `json:"start_hour" binding:"omitempty"`
	EndHour              *string `json:"end_hour" binding:"omitempty"`
	// Optional: the table default (60 s) applies when it is left out.
	IrrigationDurationSeconds *int32 `json:"irrigation_duration_seconds" binding:"omitempty,min=1,max=86400"`
	// Flow of the zone's valve in litres per minute, used to estimate water use.
	FlowRateLpm *float64 `json:"flow_rate_lpm" binding:"omitempty,gt=0,lte=1000"`
	// Automatic mode skips a run when rain is forecast. Default true.
	SkipWhenRain *bool `json:"skip_when_rain"`
	CropProfileFields
}

// CropProfileFields name what is planted (keys from GET /crop_profiles).
// The three go together: all or none.
type CropProfileFields struct {
	Crop      *string `json:"crop" binding:"omitempty,max=40"`
	CropPhase *string `json:"crop_phase" binding:"omitempty,max=40"`
	SoilType  *string `json:"soil_type" binding:"omitempty,max=40"`
}

// UpdateIrrigationPreferenceRequest changes only the fields that are sent.
type UpdateIrrigationPreferenceRequest struct {
	Enabled                   *bool    `json:"enabled"`
	IrrigationMode            *string  `json:"irrigation_mode" binding:"omitempty,oneof=INTELIGENTE MANUAL"`
	MoistureThreshold         *int32   `json:"moisture_threshold" binding:"omitempty,min=1,max=100"`
	DryTimeMinutes            *int32   `json:"dry_time_minutes" binding:"omitempty,min=1,max=10080"`
	IrrigationDurationSeconds *int32   `json:"irrigation_duration_seconds" binding:"omitempty,min=1,max=86400"`
	MaxIrrigationsPerDay      *int32   `json:"max_irrigations_per_day" binding:"omitempty,min=1,max=48"`
	StartHour                 *string  `json:"start_hour" binding:"omitempty"`
	EndHour                   *string  `json:"end_hour" binding:"omitempty"`
	FlowRateLpm               *float64 `json:"flow_rate_lpm" binding:"omitempty,gt=0,lte=1000"`
	SkipWhenRain              *bool    `json:"skip_when_rain"`
	CropProfileFields
}

// FlowRateMlPerMin converts the API's litres per minute to what is stored.
func FlowRateMlPerMin(lpm *float64) sql.NullInt32 {
	if lpm == nil {
		return sql.NullInt32{}
	}
	ml := int32(math.Round(*lpm * 1000))
	if ml < 1 {
		ml = 1
	}
	return sql.NullInt32{Int32: ml, Valid: true}
}

type IrrigationPreferenceResponse struct {
	Uuid                      uuid.UUID `json:"uuid"`
	DeviceID                  int64     `json:"device_id"`
	Enabled                   bool      `json:"enabled"`
	IrrigationMode            string    `json:"irrigation_mode"`
	MoistureThreshold         int32     `json:"moisture_threshold"`
	DryTimeMinutes            int32     `json:"dry_time_minutes"`
	IrrigationDurationSeconds int32     `json:"irrigation_duration_seconds"`
	MaxIrrigationsPerDay      int32     `json:"max_irrigations_per_day"`
	StartHour                 *string   `json:"start_hour,omitempty"`
	EndHour                   *string   `json:"end_hour,omitempty"`
	// Litres per minute; absent when the user hasn't set it.
	FlowRateLpm  *float64 `json:"flow_rate_lpm,omitempty"`
	SkipWhenRain bool     `json:"skip_when_rain"`
	// Automatic mode state, for the app to explain what it is doing.
	DrySince      *time.Time `json:"dry_since,omitempty"`
	LastAutoRunAt *time.Time `json:"last_auto_run_at,omitempty"`
	AutoRunsToday int32      `json:"auto_runs_today"`
	Crop          *string    `json:"crop,omitempty"`
	CropPhase     *string    `json:"crop_phase,omitempty"`
	SoilType      *string    `json:"soil_type,omitempty"`
}

func NewIrrigationPreferenceResponse(irrigationPreference db.IrrigationPreference) IrrigationPreferenceResponse {
	var startHour *string
	if irrigationPreference.StartHour.Valid {
		s := irrigationPreference.StartHour.Time.Format("15:04")
		startHour = &s
	}

	var endHour *string
	if irrigationPreference.EndHour.Valid {
		s := irrigationPreference.EndHour.Time.Format("15:04")
		endHour = &s
	}

	var flowRate *float64
	if irrigationPreference.FlowRateMlPerMin.Valid {
		lpm := float64(irrigationPreference.FlowRateMlPerMin.Int32) / 1000
		flowRate = &lpm
	}

	return IrrigationPreferenceResponse{
		Uuid:                      irrigationPreference.Uuid,
		DeviceID:                  irrigationPreference.DeviceID,
		Enabled:                   irrigationPreference.Enabled,
		IrrigationMode:            irrigationPreference.IrrigationMode,
		MoistureThreshold:         irrigationPreference.MoistureThreshold,
		DryTimeMinutes:            irrigationPreference.DryTimeMinutes,
		IrrigationDurationSeconds: irrigationPreference.IrrigationDurationSeconds,
		MaxIrrigationsPerDay:      irrigationPreference.MaxIrrigationsPerDay,
		StartHour:                 startHour,
		EndHour:                   endHour,
		FlowRateLpm:               flowRate,
		SkipWhenRain:              irrigationPreference.SkipWhenRain,
		DrySince:                  nullTimePtr(irrigationPreference.DrySince),
		LastAutoRunAt:             nullTimePtr(irrigationPreference.LastAutoRunAt),
		AutoRunsToday:             autoRunsToday(irrigationPreference),
		Crop:                      nullStringPtr(irrigationPreference.Crop),
		CropPhase:                 nullStringPtr(irrigationPreference.CropPhase),
		SoilType:                  nullStringPtr(irrigationPreference.SoilType),
	}
}

type GetIrrigationPreferenceRequest struct {
	UUID string `uri:"uuid" binding:"required"`
}

func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func autoRunsToday(p db.IrrigationPreference) int32 {
	if !p.AutoRunsDate.Valid {
		return 0
	}
	y, m, d := p.AutoRunsDate.Time.UTC().Date()
	ny, nm, nd := time.Now().In(time.Local).Date()
	if y == ny && m == nm && d == nd {
		return p.AutoRunsCount
	}
	return 0
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}
