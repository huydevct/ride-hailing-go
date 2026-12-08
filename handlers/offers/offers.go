package offers

import (
	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// Index lists the driver's open offers, for apps that poll instead of
// listening on their private channel.
func Index(r *web.Request) *web.Response {
	offers, err := model.Query[models.Offer]().
		WhereEq("driver_id", models.CurrentDriver(r).ID).
		WhereEq("status", models.OfferPending).
		WhereGt("expires_at", date.Now(r)).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(offers)
}
