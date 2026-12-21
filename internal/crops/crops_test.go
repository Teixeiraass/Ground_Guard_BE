package crops

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSuggestAdjustsForSoil(t *testing.T) {
	medium, ok := Suggest("tomate", "floracao", "medio")
	require.True(t, ok)
	require.Equal(t, int32(55), medium.MoistureThreshold)
	require.Equal(t, int32(900), medium.IrrigationDurationSeconds)

	sand, _ := Suggest("tomate", "floracao", "arenoso")
	require.Greater(t, sand.MoistureThreshold, medium.MoistureThreshold)
	require.Less(t, sand.IrrigationDurationSeconds, medium.IrrigationDurationSeconds)
	require.Greater(t, sand.MaxIrrigationsPerDay, medium.MaxIrrigationsPerDay)

	clay, _ := Suggest("tomate", "floracao", "argiloso")
	require.Less(t, clay.MoistureThreshold, medium.MoistureThreshold)
	require.Greater(t, clay.IrrigationDurationSeconds, medium.IrrigationDurationSeconds)
}

func TestUnknownKeysAreRejected(t *testing.T) {
	require.False(t, Valid("tomate", "nope", "medio"))
	require.False(t, Valid("nope", "floracao", "medio"))
	require.False(t, Valid("tomate", "floracao", "lua"))
	require.True(t, Valid("cafe", "producao", "argiloso"))
}

// Every combination must produce values the preferences API accepts.
func TestEverySuggestionIsAcceptedByTheAPI(t *testing.T) {
	for _, c := range Catalog() {
		require.NotEmpty(t, c.Phases, c.Key)
		for _, p := range c.Phases {
			for _, s := range Soils() {
				got, ok := Suggest(c.Key, p.Key, s.Key)
				require.True(t, ok)
				require.GreaterOrEqual(t, got.MoistureThreshold, int32(1))
				require.LessOrEqual(t, got.MoistureThreshold, int32(100))
				require.GreaterOrEqual(t, got.DryTimeMinutes, int32(1))
				require.LessOrEqual(t, got.DryTimeMinutes, int32(10080))
				require.GreaterOrEqual(t, got.IrrigationDurationSeconds, int32(60))
				require.Zero(t, got.IrrigationDurationSeconds%60)
				require.GreaterOrEqual(t, got.MaxIrrigationsPerDay, int32(1))
				require.LessOrEqual(t, got.MaxIrrigationsPerDay, int32(10))
			}
		}
	}
}
