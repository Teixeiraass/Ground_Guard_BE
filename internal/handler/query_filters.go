package handler

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/google/uuid"
)

func parseDateQuery(dateValue string) (time.Time, error) {
	dateValue = strings.TrimSpace(dateValue)
	if dateValue == "" {
		return time.Now().In(time.Local), nil
	}

	return time.ParseInLocation("2006-01-02", dateValue, time.Local)
}

func parseUUIDQuery(value string) (*uuid.UUID, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	parsed, err := uuid.Parse(value)
	if err != nil {
		return nil, err
	}

	return &parsed, nil
}

// maxHistoryRangeDays caps a history request (about a quarter).
const maxHistoryRangeDays = 93

// parseHistoryRange reads start_date/end_date (a missing end means the same
// day) or, without them, the single date (today by default).
func parseHistoryRange(req dto.ListIrrigationHistoryRequest) (time.Time, time.Time, error) {
	if strings.TrimSpace(req.StartDate) == "" && strings.TrimSpace(req.EndDate) == "" {
		date, err := parseDateQuery(req.Date)
		return date, date, err
	}
	if strings.TrimSpace(req.StartDate) == "" {
		return time.Time{}, time.Time{}, errors.New("start_date is required with end_date")
	}
	from, err := parseDateQuery(req.StartDate)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to := from
	if strings.TrimSpace(req.EndDate) != "" {
		if to, err = parseDateQuery(req.EndDate); err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, errors.New("end_date must not be before start_date")
	}
	if to.Sub(from) > maxHistoryRangeDays*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("the range can cover at most %d days", maxHistoryRangeDays)
	}
	return from, to, nil
}
