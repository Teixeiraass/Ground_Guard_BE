package subscriber

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidBattery(t *testing.T) {
	v := func(n int32) *int32 { return &n }
	require.False(t, validBattery(nil).Valid)
	require.False(t, validBattery(v(-1)).Valid)
	require.False(t, validBattery(v(101)).Valid)
	require.Equal(t, int32(0), validBattery(v(0)).Int32)
	require.True(t, validBattery(v(100)).Valid)
}
