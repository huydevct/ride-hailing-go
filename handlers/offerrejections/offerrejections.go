package offerrejections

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

	if err := dispatch.Decline(r, id, models.CurrentDriver(r)); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
