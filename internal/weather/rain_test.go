package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func checker(t *testing.T, body string, calls *atomic.Int32) *OpenWeather {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "key", r.URL.Query().Get("appid"))
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	o := New("key").(*OpenWeather)
	o.baseURL = srv.URL
	return o
}

func TestRainExpectedWhenEnoughRainIsForecast(t *testing.T) {
	var calls atomic.Int32
	o := checker(t, `{"list":[{"pop":0.2},{"pop":0.5,"rain":{"3h":2.4}}]}`, &calls)

	rain, err := o.RainExpected(context.Background(), -23.55, -46.63)
	require.NoError(t, err)
	require.True(t, rain)
}

func TestNoRainForDrizzle(t *testing.T) {
	var calls atomic.Int32
	o := checker(t, `{"list":[{"pop":0.3,"rain":{"3h":0.2}}]}`, &calls)

	rain, err := o.RainExpected(context.Background(), -23.55, -46.63)
	require.NoError(t, err)
	require.False(t, rain)
}

func TestForecastIsCachedPerArea(t *testing.T) {
	var calls atomic.Int32
	o := checker(t, `{"list":[]}`, &calls)

	for i := 0; i < 3; i++ {
		_, err := o.RainExpected(context.Background(), -23.5501, -46.6301)
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, calls.Load())

	o.now = func() time.Time { return time.Now().Add(time.Hour) }
	_, err := o.RainExpected(context.Background(), -23.55, -46.63)
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load())
}

func TestNoKeyMeansNoForecast(t *testing.T) {
	rain, err := New("").RainExpected(context.Background(), 0, 0)
	require.NoError(t, err)
	require.False(t, rain)
}
