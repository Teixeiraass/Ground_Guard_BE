package service

import (
	"testing"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/stretchr/testify/require"
)

// A run just after midnight has its lead window on the previous day.
func TestNextRunWithinLeadWindowCrossesMidnight(t *testing.T) {
	loc := time.Local
	// Monday 23:58; the schedule runs Tuesdays at 00:01.
	monday := time.Date(2026, 11, 9, 23, 58, 0, 0, loc)
	sched := db.IrrigationSchedule{
		StartTime:  time.Date(0, 1, 1, 0, 1, 0, 0, time.UTC),
		DaysOfWeek: "2",
	}

	scheduledAt, due := nextRunWithinLeadWindow(sched, monday)
	require.True(t, due)
	require.Equal(t, time.Date(2026, 11, 10, 0, 1, 0, 0, loc), scheduledAt)

	// The same clock time on a day whose next day isn't scheduled: nothing.
	_, due = nextRunWithinLeadWindow(sched, monday.AddDate(0, 0, 1))
	require.False(t, due)

	// Same-day runs keep working, and only inside the window.
	noon := db.IrrigationSchedule{StartTime: time.Date(0, 1, 1, 12, 0, 0, 0, time.UTC), DaysOfWeek: "1"}
	_, due = nextRunWithinLeadWindow(noon, time.Date(2026, 11, 9, 11, 57, 0, 0, loc))
	require.True(t, due)
	_, due = nextRunWithinLeadWindow(noon, time.Date(2026, 11, 9, 11, 50, 0, 0, loc))
	require.False(t, due)
	_, due = nextRunWithinLeadWindow(noon, time.Date(2026, 11, 9, 12, 0, 0, 0, loc))
	require.False(t, due, "not after the run has started")
}
