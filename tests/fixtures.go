package tests

import (
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/fleet"
	"app/identity"
	"app/models"
	"app/support/geo"
)

// HoanKiem is the pickup most tests use.
var HoanKiem = geo.Point{Lat: 21.0285, Lng: 105.8542}

// Dropoff is a destination about 5 km away.
var Dropoff = geo.Point{Lat: 21.0, Lng: 105.82}

func Rider(t testing.TB, client *laraveltest.Client) (models.Rider, *laraveltest.Client) {
	t.Helper()
	rider := client.Create(factories.Rider)

	return rider, client.WithToken(token(t, client, identity.RoleRider, rider.ID))
}

func Driver(t testing.TB, client *laraveltest.Client) (models.Driver, *laraveltest.Client) {
	t.Helper()
	driver := client.Create(factories.Driver)

	return driver, client.WithToken(token(t, client, identity.RoleDriver, driver.ID))
}

// OnlineDriver creates a driver who is available at p.
func OnlineDriver(t testing.TB, client *laraveltest.Client, p geo.Point) (models.Driver, *laraveltest.Client) {
	t.Helper()
	driver, as := Driver(t, client)
	ctx := client.Context()

	if _, err := fleet.GoOnline(ctx, driver.ID, driver.Rating, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.UpdateLocation(ctx, driver.ID, fleet.Location{Point: p, Timestamp: client.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}

	return driver, as
}

func token(t testing.TB, client *laraveltest.Client, role identity.Role, id int64) string {
	t.Helper()
	token, err := identity.Issue(client.Context(), role, id, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	return token
}
