package simulator

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"

	"app/fleet"
	"app/models"
	"app/support/geo"
)

// Socket is a driver's GPS connection.
type Socket struct {
	conn *websocket.Conn
	seq  int64
}

// Ack is the server's answer to one position.
type Ack struct {
	Seq    int64        `json:"seq"`
	Result string       `json:"result"`
	Status fleet.Status `json:"status"`
	TripID int64        `json:"trip_id"`
}

// Dial opens a driver's socket; base is the server's http(s) URL.
func Dial(ctx context.Context, base, token string) (*Socket, error) {
	url := strings.Replace(base, "http", "ws", 1) + "/ws/driver?token=" + token
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: sharedHTTP})
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", url, err)
	}

	return &Socket{conn: conn}, nil
}

// Send reports a position and waits for its acknowledgement.
func (s *Socket) Send(ctx context.Context, p geo.Point, heading float64, at time.Time) (Ack, error) {
	s.seq++
	msg, err := json.Marshal(map[string]any{
		"lat": p.Lat, "lng": p.Lng, "heading": heading, "speed_kmh": 30, "ts": at.UnixMilli(), "seq": s.seq,
	})
	if err != nil {
		return Ack{}, err
	}
	if err := s.conn.Write(ctx, websocket.MessageText, msg); err != nil {
		return Ack{}, err
	}
	_, data, err := s.conn.Read(ctx)
	if err != nil {
		return Ack{}, err
	}

	var ack Ack
	err = json.Unmarshal(data, &ack)

	return ack, err
}

func (s *Socket) Close() { s.conn.Close(websocket.StatusNormalClosure, "bye") }

// DriverApp is the driver's HTTP side.
type DriverApp struct{ *API }

func (d DriverApp) GoOnline(ctx context.Context) error {
	return d.Do(ctx, "PUT", "/api/v1/driver/availability", map[string]string{"status": "available"}, nil)
}

func (d DriverApp) Offers(ctx context.Context) ([]models.Offer, error) {
	var offers []models.Offer
	err := d.Do(ctx, "GET", "/api/v1/driver/offers", nil, &offers)

	return offers, err
}

func (d DriverApp) Accept(ctx context.Context, offerID int64) (models.Trip, error) {
	var trip models.Trip
	err := d.Do(ctx, "POST", fmt.Sprintf("/api/v1/driver/offers/%d/acceptance", offerID), nil, &trip)

	return trip, err
}

func (d DriverApp) Decline(ctx context.Context, offerID int64) error {
	return d.Do(ctx, "POST", fmt.Sprintf("/api/v1/driver/offers/%d/rejection", offerID), nil, nil)
}

// Advance posts a trip step: arrival, start or completion.
func (d DriverApp) Advance(ctx context.Context, tripID int64, step string) (models.Trip, error) {
	var trip models.Trip
	err := d.Do(ctx, "POST", fmt.Sprintf("/api/v1/driver/trips/%d/%s", tripID, step), nil, &trip)

	return trip, err
}

// RiderApp is the rider's HTTP side.
type RiderApp struct{ *API }

type Quote struct {
	ID    string  `json:"id"`
	Fare  int64   `json:"fare"`
	Surge float64 `json:"surge"`
}

func (r RiderApp) Quote(ctx context.Context, pickup, dropoff geo.Point) (Quote, error) {
	var q Quote
	err := r.Do(ctx, "POST", "/api/v1/quotes", map[string]geo.Point{"pickup": pickup, "dropoff": dropoff}, &q)

	return q, err
}

func (r RiderApp) Request(ctx context.Context, quoteID, key string) (models.Trip, error) {
	var trip models.Trip
	err := r.Do(ctx, "POST", "/api/v1/trips", map[string]string{"quote_id": quoteID}, &trip, "Idempotency-Key", key)

	return trip, err
}

func (r RiderApp) Trip(ctx context.Context, id int64) (models.Trip, error) {
	var trip models.Trip
	err := r.Do(ctx, "GET", fmt.Sprintf("/api/v1/trips/%d", id), nil, &trip)

	return trip, err
}
