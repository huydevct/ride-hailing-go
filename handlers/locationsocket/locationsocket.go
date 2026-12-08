// Package locationsocket ingests driver GPS over a long-lived WebSocket
// (Phase 1). One socket per driver; each message is a position, each reply an
// acknowledgement the driver app uses to back off.
package locationsocket

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"go.laravel.com/broadcast"
	"go.laravel.com/date"

	"app/fleet"
	"app/identity"
	"app/jobs"
)

type message struct {
	fleet.Location
	Seq int64 `json:"seq"`
}

type ack struct {
	Seq    int64        `json:"seq"`
	Result string       `json:"result"`
	Status fleet.Status `json:"status,omitempty"`
	TripID int64        `json:"trip_id,omitempty"`
}

// Handler serves GET /ws/driver?token=<driver JWT>.
var Handler = http.HandlerFunc(serve)

func serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	token := r.URL.Query().Get("token")
	if bearer, ok := bearerToken(r); ok {
		token = bearer
	}
	claims, err := identity.Parse(ctx, token, identity.RoleDriver)
	if err != nil {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)

		return
	}
	driverID := claims.SubjectID()

	// Drivers connect from native apps, which send no Origin header...
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1024)

	for {
		readCtx, cancel := context.WithTimeout(ctx, time.Minute)
		_, data, err := conn.Read(readCtx)
		cancel()
		if err != nil {
			return
		}

		reply := handle(ctx, driverID, data)
		encoded, _ := json.Marshal(reply)
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = conn.Write(writeCtx, websocket.MessageText, encoded)
		cancel()
		if err != nil {
			return
		}
	}
}

func handle(ctx context.Context, driverID int64, data []byte) ack {
	var msg message
	if err := json.Unmarshal(data, &msg); err != nil || !msg.Valid() {
		return ack{Seq: msg.Seq, Result: "invalid"}
	}

	update, err := fleet.UpdateLocation(ctx, driverID, msg.Location)
	switch {
	case errors.Is(err, fleet.ErrStale):
		return ack{Seq: msg.Seq, Result: "stale"}
	case errors.Is(err, fleet.ErrThrottled):
		return ack{Seq: msg.Seq, Result: "throttled"}
	case err != nil:
		slog.ErrorContext(ctx, "store driver location", "driver_id", driverID, "error", err)

		return ack{Seq: msg.Seq, Result: "error"}
	}

	Fanout(ctx, driverID, update, msg.Location, date.Now(ctx))

	return ack{Seq: msg.Seq, Result: "ok", Status: update.Status, TripID: update.TripID}
}

// Fanout samples the position for history and, while the driver is on a
// trip, pushes it to the rider at most every few seconds.
func Fanout(ctx context.Context, driverID int64, update fleet.Update, loc fleet.Location, now time.Time) {
	fleet.Sample(ctx, driverID, update.TripID, loc, now)

	if update.TripID == 0 || update.Status != fleet.OnTrip || !due(driverID, now) {
		return
	}
	err := broadcast.Send(ctx, jobs.TripChannel(update.TripID), "driver.location", map[string]any{
		"driver_id": driverID,
		"location":  loc.Point,
		"heading":   loc.Heading,
		"at":        now,
	})
	if err != nil {
		slog.WarnContext(ctx, "broadcast driver location", "driver_id", driverID, "error", err)
	}
}

const trackingInterval = 3 * time.Second

var lastPushed sync.Map

func due(driverID int64, now time.Time) bool {
	if last, ok := lastPushed.Load(driverID); ok && now.Sub(last.(time.Time)) < trackingInterval {
		return false
	}
	lastPushed.Store(driverID, now)

	return true
}

func bearerToken(r *http.Request) (string, bool) {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) > len(prefix) && h[:len(prefix)] == prefix {
		return h[len(prefix):], true
	}

	return "", false
}
