package drivertripcancellations

import (
	"go.laravel.com/web"

	"app/models"
	"app/rides"
)

type Cancellation struct {
	Reason string `json:"reason"`
}

// Store hands an assigned trip back to dispatch.
func Store(r *web.Request) *web.Response {
	id, err := r.PathInt("trip")
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Bind[Cancellation]()
	if err != nil {
		return web.Fail(err)
	}
	if len(form.Reason) > 200 {
		form.Reason = form.Reason[:200]
	}

	trip, err := rides.CancelByDriver(r, id, models.CurrentDriver(r), form.Reason)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(trip)
}
