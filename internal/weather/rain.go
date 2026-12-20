// Package weather answers the one question automatic irrigation asks the
// forecast: is enough rain coming soon that watering now would be wasted?
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// RainChecker reports whether meaningful rain is expected in the next hours
// at a location.
type RainChecker interface {
	RainExpected(ctx context.Context, lat, lon float64) (bool, error)
}

// Noop never expects rain: without a forecast the irrigation just runs.
type Noop struct{}

func (Noop) RainExpected(context.Context, float64, float64) (bool, error) { return false, nil }

const (
	forecastURL = "https://api.openweathermap.org/data/2.5/forecast"
	// Three 3-hour steps: the next ~9 hours.
	forecastSteps = 3
	// Rain worth skipping for: at least this much in one step, or a very
	// likely shower.
	minRainMm      = 1.0
	minProbability = 0.7
	cacheTTL       = 30 * time.Minute
	maxBody        = 1 << 20
)

type cached struct {
	rain      bool
	expiresAt time.Time
}

// OpenWeather asks OpenWeather's 5-day forecast, cached per ~1 km cell so
// neighbouring zones and repeated ticks cost one call per half hour.
type OpenWeather struct {
	apiKey  string
	baseURL string
	client  *http.Client
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

// New returns an OpenWeather checker, or Noop without an API key.
func New(apiKey string) RainChecker {
	if apiKey == "" {
		return Noop{}
	}
	return &OpenWeather{
		apiKey:  apiKey,
		baseURL: forecastURL,
		client:  &http.Client{Timeout: 8 * time.Second},
		now:     time.Now,
		cache:   map[string]cached{},
	}
}

type forecastResponse struct {
	List []struct {
		Pop  float64            `json:"pop"`
		Rain map[string]float64 `json:"rain"`
	} `json:"list"`
}

func (o *OpenWeather) RainExpected(ctx context.Context, lat, lon float64) (bool, error) {
	key := fmt.Sprintf("%.2f,%.2f", round2(lat), round2(lon))
	o.mu.Lock()
	if c, ok := o.cache[key]; ok && o.now().Before(c.expiresAt) {
		o.mu.Unlock()
		return c.rain, nil
	}
	o.mu.Unlock()

	q := url.Values{}
	q.Set("lat", fmt.Sprintf("%.4f", lat))
	q.Set("lon", fmt.Sprintf("%.4f", lon))
	q.Set("cnt", fmt.Sprint(forecastSteps))
	q.Set("units", "metric")
	q.Set("appid", o.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.baseURL+"?"+q.Encode(), nil)
	if err != nil {
		return false, err
	}
	rsp, err := o.client.Do(req)
	if err != nil {
		return false, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("forecast: status %d", rsp.StatusCode)
	}
	var body forecastResponse
	if err := json.NewDecoder(io.LimitReader(rsp.Body, maxBody)).Decode(&body); err != nil {
		return false, fmt.Errorf("forecast: %w", err)
	}

	rain := false
	for _, step := range body.List {
		if step.Rain["3h"] >= minRainMm || step.Pop >= minProbability {
			rain = true
			break
		}
	}

	o.mu.Lock()
	o.cache[key] = cached{rain: rain, expiresAt: o.now().Add(cacheTTL)}
	o.mu.Unlock()
	return rain, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
