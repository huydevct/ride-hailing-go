package tripcancellations

import (
	"go.laravel.com/web"

	"app/models"
	"app/rides"
)

type Cancellation struct {
	Reason string `json:"reason"`
}

// Store cancels the rider's trip, charging a fee when it is late to cancel.
func Store(r *web.Request) *web.Response {
	id, err := r.PathInt("trip")
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Bind[Cancellation]()
	if err != nil {
		return web.Fail(err)
	}

	trip, err := rides.CancelByRider(r, id, models.CurrentRider(r), truncate(form.Reason, 255))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(trip)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}

	return s
}
