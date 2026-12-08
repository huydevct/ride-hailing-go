package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/availability"
	"app/handlers/driverlocations"
	"app/handlers/drivertripcancellations"
	"app/handlers/nearbydrivers"
	"app/handlers/offeracceptances"
	"app/handlers/offerrejections"
	"app/handlers/offers"
	"app/handlers/quotes"
	"app/handlers/surges"
	"app/handlers/triparrivals"
	"app/handlers/tripcancellations"
	"app/handlers/tripcompletions"
	"app/handlers/trips"
	"app/handlers/tripstarts"
	"app/identity"
)

// API is served under /api/v1 (see bootstrap/app.go).
func API(route *routing.Router, cfg *config.Config) {
	route.Middleware(auth.Via(identity.Rider)).Group(func(route *routing.Router) {
		route.Post("/quotes", quotes.Store).Name("quotes.store")
		route.Post("/trips", trips.Store).Name("trips.store")
		route.Get("/trips/{trip}", trips.Show).Where("trip", routing.Number).Name("trips.show")
		route.Post("/trips/{trip}/cancellation", tripcancellations.Store).Where("trip", routing.Number)
	})

	route.Prefix("/driver").Middleware(auth.Via(identity.Driver)).Group(func(route *routing.Router) {
		route.Put("/availability", availability.Update)
		route.Post("/locations", driverlocations.Store)
		route.Get("/offers", offers.Index)
		route.Post("/offers/{offer}/acceptance", offeracceptances.Store).Where("offer", routing.Number)
		route.Post("/offers/{offer}/rejection", offerrejections.Store).Where("offer", routing.Number)
		route.Post("/trips/{trip}/arrival", triparrivals.Store).Where("trip", routing.Number)
		route.Post("/trips/{trip}/start", tripstarts.Store).Where("trip", routing.Number)
		route.Post("/trips/{trip}/completion", tripcompletions.Store).Where("trip", routing.Number)
		route.Post("/trips/{trip}/cancellation", drivertripcancellations.Store).Where("trip", routing.Number)
	})

	route.Prefix("/internal").Middleware(identity.Internal{}).Group(func(route *routing.Router) {
		route.Get("/drivers/nearby", nearbydrivers.Index)
		route.Get("/surges", surges.Index)
	})
}
