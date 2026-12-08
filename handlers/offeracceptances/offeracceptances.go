package offeracceptances

import (
	"go.laravel.com/web"

	"app/dispatch"
	"app/models"
)

func Store(r *web.Request) *web.Response {
	id, err := r.PathInt("offer")
	if err != nil {
		return web.Fail(err)
	}

	trip, err := dispatch.Accept(r, id, models.CurrentDriver(r))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(trip)
}
