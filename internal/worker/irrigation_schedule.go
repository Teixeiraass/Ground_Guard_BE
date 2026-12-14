package worker

import (
	"context"
	"errors"
	"time"

	"github.com/Teixeiraass/ground_guard_be/internal/service"
)

// IrrigationSchedule announces, starts and completes scheduled irrigation.
// The three steps are independent: one failing must not skip the others.
func IrrigationSchedule(irrigation service.IrrigationService) Job {
	return Job{
		Name:     "irrigation-schedule",
		Interval: 20 * time.Second,
		Run: func(ctx context.Context) error {
			return errors.Join(
				irrigation.ProcessUpcomingIrrigationNotifications(ctx),
				irrigation.ProcessDueIrrigationSchedules(ctx),
				irrigation.ProcessScheduledIrrigationCompletion(ctx),
			)
		},
	}
}
