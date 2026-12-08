package nearbydrivers

import (
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/fleet"
	"app/support/geo"
)

type Search struct {
	Lat    float64 `json:"lat"`
	Lng    float64 `json:"lng"`
	Radius float64 `json:"radius"`
	Limit  int     `json:"limit"`
}

func (f *Search) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Lat, rule.Required, rule.Between(-90.0, 90.0)),
		rule.Field(&f.Lng, rule.Required, rule.Between(-180.0, 180.0)),
		rule.Field(&f.Radius, rule.Between(0.0, 10.0)),
		rule.Field(&f.Limit, rule.Between(0, 100)),
	)
}

// Index lists available drivers near a point (internal, Phase 1).
func Index(r *web.Request) *web.Response {
	search, err := r.Query[Search]()
	if err != nil {
		return web.Fail(err)
	}
	if search.Radius == 0 {
		search.Radius = 3
	}
	if search.Limit == 0 {
		search.Limit = 20
	}

	drivers, err := fleet.Nearby(r, geo.Point{Lat: search.Lat, Lng: search.Lng}, search.Radius, search.Limit)
	if err != nil {
		return web.Fail(err)
	}
	if drivers == nil {
		drivers = []fleet.Candidate{}
	}

	return web.JSON(drivers)
}
