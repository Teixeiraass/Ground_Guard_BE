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

// AutomaticIrrigation waters the zones in automatic mode when their soil is
// dry. Once a minute is plenty: sensors report every few minutes.
func AutomaticIrrigation(irrigation service.IrrigationService) Job {
	return Job{
		Name:     "automatic-irrigation",
		Interval: time.Minute,
		Run:      irrigation.ProcessAutomaticIrrigation,
	}
}

// DeviceAlerts tells owners about dry soil, low batteries and sensors that
// went offline.
func DeviceAlerts(alerts service.DeviceAlertService) Job {
	return Job{
		Name:     "device-alerts",
		Interval: 5 * time.Minute,
		Run:      alerts.ProcessDeviceAlerts,
	}
}
