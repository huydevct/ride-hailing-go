package geo

import (
	"math"
	"testing"
)

var hoanKiem = Point{Lat: 21.0285, Lng: 105.8542}

func TestDistanceKm(t *testing.T) {
	// One degree of latitude is about 111.2 km everywhere.
	got := DistanceKm(Point{Lat: 21, Lng: 105.85}, Point{Lat: 22, Lng: 105.85})
	if math.Abs(got-111.2) > 0.2 {
		t.Fatalf("got %.2f km, want ≈ 111.2", got)
	}
}

func TestETAUsesRoadFactorAndAverageSpeed(t *testing.T) {
	east := Point{Lat: 21.0285, Lng: 105.8542 + 0.0963} // ≈ 10 km due east
	eta := ETASeconds(hoanKiem, east)

	want := DistanceKm(hoanKiem, east) * RoadFactor / AverageSpeedKmh * 3600
	if math.Abs(float64(eta)-want) > 1 {
		t.Fatalf("got %ds, want ≈ %.0fs", eta, want)
	}
}

func TestBearing(t *testing.T) {
	north := Bearing(hoanKiem, Point{Lat: 21.1, Lng: 105.8542})
	east := Bearing(hoanKiem, Point{Lat: 21.0285, Lng: 105.9})
	if math.Abs(north) > 0.01 || math.Abs(east-90) > 0.5 {
		t.Fatalf("north %.2f°, east %.2f°", north, east)
	}
	if AngleBetween(350, 10) != 20 || AngleBetween(0, 180) != 180 {
		t.Fatal("AngleBetween should wrap around 360°")
	}
}

func TestCellRoundTrip(t *testing.T) {
	cell, err := Cell(hoanKiem, 8)
	if err != nil {
		t.Fatal(err)
	}
	center, err := CellCenter(cell)
	if err != nil {
		t.Fatal(err)
	}
	// A resolution-8 cell has an edge of about 0.5 km.
	if d := DistanceKm(hoanKiem, center); d > 0.6 {
		t.Fatalf("cell center is %.2f km away", d)
	}
}
