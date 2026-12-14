package client

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const telemetryTopic = "ground-guard/devices/AABBCCDDEEFF/telemetry"

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	require.Eventually(t, cond, 2*time.Second, 5*time.Millisecond)
}

func TestIntakeDeliversMessages(t *testing.T) {
	in := newIntake(2, 8)
	var got atomic.Int64

	require.True(t, in.dispatch(func(topic string, payload []byte) {
		if topic == telemetryTopic && string(payload) == "{}" {
			got.Add(1)
		}
	}, telemetryTopic, []byte("{}")))

	waitFor(t, func() bool { return got.Load() == 1 })
}

func TestIntakeDropsOversizedPayloads(t *testing.T) {
	in := newIntake(1, 8)
	called := false

	ok := in.dispatch(func(string, []byte) { called = true }, telemetryTopic, []byte(strings.Repeat("x", maxPayloadBytes+1)))

	require.False(t, ok)
	time.Sleep(20 * time.Millisecond)
	require.False(t, called)
	require.EqualValues(t, 1, in.dropped.Load())
}

// One device flooding must not be able to exceed its budget, however fast
// it publishes.
func TestIntakeLimitsAFloodingTopic(t *testing.T) {
	in := newIntake(4, 4096)
	frozen := time.Now()
	in.now = func() time.Time { return frozen }
	var handled atomic.Int64

	accepted := 0
	for i := 0; i < 1000; i++ {
		if in.dispatch(func(string, []byte) { handled.Add(1) }, telemetryTopic, []byte("{}")) {
			accepted++
		}
	}

	require.Equal(t, perTopicBurst, accepted)
	waitFor(t, func() bool { return handled.Load() == int64(perTopicBurst) })
	require.EqualValues(t, 1000-perTopicBurst, in.dropped.Load())
}

func TestIntakeFloodOnOneTopicDoesNotStarveAnother(t *testing.T) {
	in := newIntake(4, 4096)
	frozen := time.Now()
	in.now = func() time.Time { return frozen }

	for i := 0; i < 500; i++ {
		in.dispatch(func(string, []byte) {}, telemetryTopic, []byte("{}"))
	}

	var other atomic.Int64
	require.True(t, in.dispatch(func(string, []byte) { other.Add(1) },
		"ground-guard/devices/112233445566/telemetry", []byte("{}")))
	waitFor(t, func() bool { return other.Load() == 1 })
}

func TestIntakeDropsWhenTheQueueIsFullInsteadOfGrowing(t *testing.T) {
	in := newIntake(1, 2)
	release := make(chan struct{})
	var started sync.WaitGroup
	started.Add(1)
	var once sync.Once
	blocking := func(string, []byte) {
		once.Do(started.Done)
		<-release
	}

	// One message occupies the worker, two fill the queue.
	require.True(t, in.dispatch(blocking, "ground-guard/devices/000000000001/state", nil))
	started.Wait()
	require.True(t, in.dispatch(blocking, "ground-guard/devices/000000000002/state", nil))
	require.True(t, in.dispatch(blocking, "ground-guard/devices/000000000003/state", nil))

	require.False(t, in.dispatch(blocking, "ground-guard/devices/000000000004/state", nil))
	require.EqualValues(t, 1, in.dropped.Load())
	close(release)
}

// The API's own exchange with the broker (credential management) must
// never be throttled by device traffic rules.
func TestIntakeNeverLimitsBrokerControlTopics(t *testing.T) {
	in := newIntake(4, 4096)
	frozen := time.Now()
	in.now = func() time.Time { return frozen }
	var handled atomic.Int64

	for i := 0; i < 200; i++ {
		require.True(t, in.dispatch(func(string, []byte) { handled.Add(1) },
			"$CONTROL/dynamic-security/v1/response", []byte(strings.Repeat("x", maxPayloadBytes+10))))
	}
	waitFor(t, func() bool { return handled.Load() == 200 })
}

func TestIntakeSurvivesAHandlerPanic(t *testing.T) {
	in := newIntake(1, 8)
	var after atomic.Int64

	require.True(t, in.dispatch(func(string, []byte) { panic("malformed input") }, telemetryTopic, nil))
	require.True(t, in.dispatch(func(string, []byte) { after.Add(1) }, telemetryTopic, nil))

	waitFor(t, func() bool { return after.Load() == 1 })
}

func TestIntakeForgetsIdleTopics(t *testing.T) {
	in := newIntake(1, 8)
	now := time.Now()
	in.now = func() time.Time { return now }
	in.dispatch(func(string, []byte) {}, telemetryTopic, nil)
	require.Len(t, in.limiters, 1)

	now = now.Add(limiterIdleTTL + time.Minute)
	in.evictIdle()
	require.Empty(t, in.limiters)
}
