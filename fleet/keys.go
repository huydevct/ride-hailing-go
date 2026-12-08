// Package fleet keeps the live state of every driver in Valkey: the latest
// position, availability and reservations. Nothing here touches Postgres on
// the hot path (ADR-002).
//
// Every key carries the city as a hash tag, so one city's keys share a
// cluster slot and multi-key Lua scripts stay legal when sharded (ADR-003)...
package fleet

import (
	"context"
	"fmt"
	"strconv"

	"app/services"
)

type Status string

const (
	Offline   Status = "offline"
	Available Status = "available"
	Reserved  Status = "reserved"
	OnTrip    Status = "on_trip"
)

type keys struct{ prefix string }

func keysFor(ctx context.Context) keys {
	return keys{prefix: fmt.Sprintf("rh:{%s}", services.From(ctx).City)}
}

func (k keys) driver(id int64) string { return k.prefix + ":driver:" + strconv.FormatInt(id, 10) }
func (k keys) available() string      { return k.prefix + ":geo:available" }
func (k keys) heartbeats() string     { return k.prefix + ":heartbeats" }
func (k keys) reservations() string   { return k.prefix + ":reservations" }
func (k keys) lock(name string) string {
	return k.prefix + ":lock:" + name
}
