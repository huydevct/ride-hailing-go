package routes

import (
	"strconv"

	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/identity"
	"app/models"
)

// Channels authorizes realtime subscriptions with the same bearer tokens the
// API uses, since riders and drivers have no session.
func Channels(channel *routing.Channels) {
	channel.PrivateRequest("drivers.{driver}", func(r *web.Request) (bool, error) {
		claims, err := identity.Parse(r, r.BearerToken(), identity.RoleDriver)
		if err != nil {
			return false, nil
		}

		return strconv.FormatInt(claims.SubjectID(), 10) == r.PathValue("driver"), nil
	})

	channel.PrivateRequest("trips.{trip}", func(r *web.Request) (bool, error) {
		trip, err := model.FromRoute[models.Trip](r, "trip")
		if err != nil {
			return false, err
		}
		if claims, err := identity.Parse(r, r.BearerToken(), identity.RoleRider); err == nil {
			return claims.SubjectID() == trip.RiderID, nil
		}
		if claims, err := identity.Parse(r, r.BearerToken(), identity.RoleDriver); err == nil {
			return trip.DriverID != nil && claims.SubjectID() == *trip.DriverID, nil
		}

		return false, nil
	})
}
