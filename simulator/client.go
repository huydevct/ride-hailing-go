// Package simulator drives the system from the outside, the way rider and
// driver apps do: HTTP for the API and a WebSocket for GPS. The demo, the
// driver bots and the load tests are built on it.
package simulator

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"time"

	"app/support/geo"
)

// API is one app's view of the HTTP API.
type API struct {
	Base  string
	Token string
	HTTP  *http.Client
}

var sharedHTTP = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        10_000,
		MaxIdleConnsPerHost: 10_000,
		IdleConnTimeout:     90 * time.Second,
	},
}

func NewAPI(base, token string) *API {
	return &API{Base: base, Token: token, HTTP: sharedHTTP}
}

// StatusError is a response outside 2xx.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// Do sends a JSON request and decodes a JSON response into out (if not nil).
func (a *API) Do(ctx context.Context, method, path string, body any, out any, headers ...string) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, a.Base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.Token)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}

	res, err := a.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return &StatusError{Status: res.StatusCode, Body: string(data)}
	}
	if out == nil || len(data) == 0 {
		return nil
	}

	return json.Unmarshal(data, out)
}

// Hanoi is the box the simulators place people in.
var Hanoi = struct{ MinLat, MaxLat, MinLng, MaxLng float64 }{20.98, 21.07, 105.78, 105.88}

// Landmarks are the hubs drivers cruise between.
var Landmarks = []geo.Point{
	{Lat: 21.0285, Lng: 105.8542}, // Hoàn Kiếm
	{Lat: 21.0368, Lng: 105.8349}, // Ba Đình
	{Lat: 21.0362, Lng: 105.7905}, // Cầu Giấy
	{Lat: 21.0181, Lng: 105.8299}, // Đống Đa
	{Lat: 21.0058, Lng: 105.8573}, // Hai Bà Trưng
	{Lat: 21.0656, Lng: 105.8239}, // Tây Hồ
	{Lat: 21.0469, Lng: 105.8726}, // Long Biên
	{Lat: 20.9936, Lng: 105.8027}, // Thanh Xuân
	{Lat: 20.9813, Lng: 105.8459}, // Hoàng Mai
	{Lat: 21.0285, Lng: 105.7790}, // Mỹ Đình
}

// RandomPoint returns a point uniformly inside Hanoi.
func RandomPoint(rng *rand.Rand) geo.Point {
	return geo.Point{
		Lat: Hanoi.MinLat + rng.Float64()*(Hanoi.MaxLat-Hanoi.MinLat),
		Lng: Hanoi.MinLng + rng.Float64()*(Hanoi.MaxLng-Hanoi.MinLng),
	}
}

// Around returns a random point within radiusKm of p.
func Around(rng *rand.Rand, p geo.Point, radiusKm float64) geo.Point {
	r := radiusKm * math.Sqrt(rng.Float64())
	theta := rng.Float64() * 2 * math.Pi
	dLat := r * math.Cos(theta) / 111.2
	dLng := r * math.Sin(theta) / (111.2 * math.Cos(p.Lat*math.Pi/180))

	return geo.Point{Lat: p.Lat + dLat, Lng: p.Lng + dLng}
}

// Move advances from p towards target by speedKmh for d, and reports whether it arrived.
func Move(p, target geo.Point, speedKmh float64, d time.Duration) (geo.Point, bool) {
	step := speedKmh * d.Hours()
	dist := geo.DistanceKm(p, target)
	if dist <= step || dist == 0 {
		return target, true
	}
	f := step / dist

	return geo.Point{Lat: p.Lat + (target.Lat-p.Lat)*f, Lng: p.Lng + (target.Lng-p.Lng)*f}, false
}

// Percentiles summarizes latencies.
type Percentiles struct {
	Count         int
	P50, P95, P99 time.Duration
	Max           time.Duration
}

func Summarize(samples []time.Duration) Percentiles {
	if len(samples) == 0 {
		return Percentiles{}
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	at := func(q float64) time.Duration { return sorted[min(len(sorted)-1, int(q*float64(len(sorted))))] }

	return Percentiles{Count: len(sorted), P50: at(0.50), P95: at(0.95), P99: at(0.99), Max: sorted[len(sorted)-1]}
}

func (p Percentiles) String() string {
	return fmt.Sprintf("n=%d p50=%s p95=%s p99=%s max=%s", p.Count, round(p.P50), round(p.P95), round(p.P99), round(p.Max))
}

func round(d time.Duration) time.Duration {
	if d > 10*time.Millisecond {
		return d.Round(time.Millisecond)
	}

	return d.Round(10 * time.Microsecond)
}
