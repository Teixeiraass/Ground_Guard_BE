package service

import (
	"database/sql"
	"testing"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/stretchr/testify/require"
)

func TestActionVolumeMl(t *testing.T) {
	flows := map[int64]int32{1: 12000} // 12 L/min

	// Time x flow: 5 min at 12 L/min = 60 L.
	v, known := actionVolumeMl(db.IrrigationAction{DeviceID: 1}, 300, flows)
	require.True(t, known)
	require.Equal(t, int64(60000), v)

	// A measured volume wins over the estimate.
	v, known = actionVolumeMl(db.IrrigationAction{DeviceID: 1, WaterVolumeMl: sql.NullInt32{Int32: 1234, Valid: true}}, 300, flows)
	require.True(t, known)
	require.Equal(t, int64(1234), v)

	// No flow rate for the zone: unknown, counted as 0.
	v, known = actionVolumeMl(db.IrrigationAction{DeviceID: 2}, 300, flows)
	require.False(t, known)
	require.Zero(t, v)

	// Nothing ran: zero is exact.
	_, known = actionVolumeMl(db.IrrigationAction{DeviceID: 2}, 0, flows)
	require.True(t, known)
}
