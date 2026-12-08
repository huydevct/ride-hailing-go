package quotes

import (
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/pricing"
	"app/support/geo"
)

type NewQuote struct {
	Pickup  geo.Point `json:"pickup"`
	Dropoff geo.Point `json:"dropoff"`
}

func (f *NewQuote) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Pickup.Lat, rule.Required, rule.Between(-90.0, 90.0)),
		rule.Field(&f.Pickup.Lng, rule.Required, rule.Between(-180.0, 180.0)),
		rule.Field(&f.Dropoff.Lat, rule.Required, rule.Between(-90.0, 90.0)),
		rule.Field(&f.Dropoff.Lng, rule.Required, rule.Between(-180.0, 180.0)),
	)
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[NewQuote]()
	if err != nil {
		return web.Fail(err)
	}

	quote, err := pricing.NewQuote(r, models.CurrentRider(r).ID, form.Pickup, form.Dropoff)
	if err != nil {
		return web.Fail(err)
	}

	return web.Created(quote)
}
