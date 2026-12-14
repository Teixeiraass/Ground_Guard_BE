package worker

import (
	"context"
	"time"
)

type firmwareMaintainer interface {
	RunMaintenance(ctx context.Context, now time.Time) error
}

// FirmwareUpdate times out stuck OTA updates and, inside the overnight
// window, starts updates for controllers with auto-update on.
func FirmwareUpdate(firmware firmwareMaintainer) Job {
	return Job{
		Name:     "firmware-update",
		Interval: 5 * time.Minute,
		Run: func(ctx context.Context) error {
			return firmware.RunMaintenance(ctx, time.Now())
		},
	}
}
