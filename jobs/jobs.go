package jobs

import "app/dispatch"

var All = []any{
	DeliverEvent{},
	dispatch.MatchTrip{},
	dispatch.ExpireOffer{},
}
