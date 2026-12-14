package worker

import (
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
)

// IrrigationTimeout fails commands a device never acknowledged.
func IrrigationTimeout(store db.Store) Job {
	return Job{
		Name:     "irrigation-timeout",
		Interval: 10 * time.Second,
		Run:      store.FailTimedOutCommands,
	}
}
