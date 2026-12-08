package tripcompletions

import (
	"go.laravel.com/web"

	"app/models"
	"app/rides"
)

func Store(r *web.Request) *web.Response {
	id, err := r.PathInt("trip")
	if err != nil {
		return web.Fail(err)
	}

	trip, err := rides.Complete(r, id, models.CurrentDriver(r))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(trip)
}
