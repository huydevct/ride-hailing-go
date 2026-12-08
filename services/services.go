package services

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// Services holds the tunables every process reads, built once from the environment.
type Services struct {
	City          string
	JWTSecret     []byte
	InternalToken string

	Dispatch Dispatch
	Pricing  Pricing
	Fleet    Fleet
}

type Dispatch struct {
	SearchRadiiKm  []float64
	CandidateLimit int
	OfferTimeout   time.Duration
	MatchDeadline  time.Duration
	RetryDelay     time.Duration
}

type Pricing struct {
	BaseFare              int64
	PerKm                 int64
	PerMinute             int64
	MinimumFare           int64
	SurgeCap              float64
	SurgeAlpha            float64
	SurgeWindow           time.Duration
	H3Resolution          int
	QuoteTTL              time.Duration
	CancellationFee       int64
	FreeCancelAfterAssign time.Duration
}

type Fleet struct {
	HeartbeatTTL      time.Duration
	MinUpdateInterval time.Duration
	SampleEvery       int
	ReservationTTL    time.Duration
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		City:          env.String("RIDE_CITY", "hn"),
		JWTSecret:     []byte(env.String("JWT_SECRET", "local-dev-secret-change-me")),
		InternalToken: env.String("INTERNAL_TOKEN", ""),
		Dispatch: Dispatch{
			SearchRadiiKm:  []float64{1, 2, 3},
			CandidateLimit: env.Int("DISPATCH_CANDIDATES", 10),
			OfferTimeout:   seconds(env, "DISPATCH_OFFER_TIMEOUT", 10),
			MatchDeadline:  seconds(env, "DISPATCH_MATCH_DEADLINE", 90),
			RetryDelay:     seconds(env, "DISPATCH_RETRY_DELAY", 3),
		},
		Pricing: Pricing{
			BaseFare:              int64(env.Int("PRICING_BASE_FARE", 12000)),
			PerKm:                 int64(env.Int("PRICING_PER_KM", 9000)),
			PerMinute:             int64(env.Int("PRICING_PER_MINUTE", 500)),
			MinimumFare:           int64(env.Int("PRICING_MINIMUM_FARE", 20000)),
			SurgeCap:              3.0,
			SurgeAlpha:            0.3,
			SurgeWindow:           5 * time.Minute,
			H3Resolution:          env.Int("PRICING_H3_RESOLUTION", 8),
			QuoteTTL:              5 * time.Minute,
			CancellationFee:       int64(env.Int("PRICING_CANCELLATION_FEE", 20000)),
			FreeCancelAfterAssign: 2 * time.Minute,
		},
		Fleet: Fleet{
			HeartbeatTTL:      seconds(env, "FLEET_HEARTBEAT_TTL", 30),
			MinUpdateInterval: time.Duration(env.Int("FLEET_MIN_UPDATE_MS", 1000)) * time.Millisecond,
			SampleEvery:       env.Int("FLEET_SAMPLE_EVERY", 6),
			ReservationTTL:    seconds(env, "FLEET_RESERVATION_TTL", 20),
		},
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}

func seconds(env *config.Env, name string, fallback int) time.Duration {
	return time.Duration(env.Int(name, fallback)) * time.Second
}
