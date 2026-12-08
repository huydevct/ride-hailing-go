package driverlocations

import (
	"errors"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/fleet"
	"app/handlers/locationsocket"
	"app/models"
)

// Store is the HTTP fallback for drivers that cannot keep a socket open.
func Store(r *web.Request) *web.Response {
	loc, err := r.Bind[fleet.Location]()
	if err != nil {
		return web.Fail(err)
	}
	if !loc.Valid() {
		return web.Invalid("lat", "The location is not a valid coordinate.")
	}
	driver := models.CurrentDriver(r)

	update, err := fleet.UpdateLocation(r, driver.ID, loc)
	switch {
	case errors.Is(err, fleet.ErrStale), errors.Is(err, fleet.ErrThrottled):
		return web.Abortf(http.StatusTooManyRequests, "%s", err.Error())
	case err != nil:
		return web.Fail(err)
	}

	locationsocket.Fanout(r, driver.ID, update, loc, date.Now(r))

	return web.JSON(update)
}
