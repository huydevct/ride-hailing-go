// Package geo holds the plain geometry the dispatcher and pricing share.
package geo

import (
	"fmt"
	"math"

	"github.com/uber/h3-go/v4"
)

const earthRadiusKm = 6371.0088

// RoadFactor stretches straight-line distance into an estimate of road distance (ETA v1, ADR-010)...
const RoadFactor = 1.3

// AverageSpeedKmh is the city-wide average speed used by ETA v1.
const AverageSpeedKmh = 25.0

type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func (p Point) Valid() bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lng >= -180 && p.Lng <= 180 && !(p.Lat == 0 && p.Lng == 0)
}

// DistanceKm is the haversine great-circle distance.
func DistanceKm(a, b Point) float64 {
	lat1, lat2 := radians(a.Lat), radians(b.Lat)
	dLat := lat2 - lat1
	dLng := radians(b.Lng - a.Lng)

	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLng/2)*math.Sin(dLng/2)

	return 2 * earthRadiusKm * math.Asin(math.Min(1, math.Sqrt(h)))
}

// RoadKm estimates the driving distance between two points.
func RoadKm(a, b Point) float64 {
	return DistanceKm(a, b) * RoadFactor
}

// ETASeconds estimates the driving time between two points.
func ETASeconds(a, b Point) int {
	return int(math.Round(RoadKm(a, b) / AverageSpeedKmh * 3600))
}

// Bearing returns the initial compass bearing from a to b, in degrees [0, 360).
func Bearing(a, b Point) float64 {
	lat1, lat2 := radians(a.Lat), radians(b.Lat)
	dLng := radians(b.Lng - a.Lng)

	y := math.Sin(dLng) * math.Cos(lat2)
	x := math.Cos(lat1)*math.Sin(lat2) - math.Sin(lat1)*math.Cos(lat2)*math.Cos(dLng)

	return math.Mod(degrees(math.Atan2(y, x))+360, 360)
}

// AngleBetween returns the smallest difference between two bearings, in degrees [0, 180].
func AngleBetween(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	if d > 180 {
		d = 360 - d
	}

	return d
}

// Cell returns the H3 cell id of p at the given resolution, as the hex string H3 tools print.
func Cell(p Point, resolution int) (string, error) {
	cell, err := h3.LatLngToCell(h3.NewLatLng(p.Lat, p.Lng), resolution)
	if err != nil {
		return "", fmt.Errorf("h3 cell: %w", err)
	}

	return cell.String(), nil
}

// CellCenter returns the centroid of an H3 cell.
func CellCenter(id string) (Point, error) {
	cell := h3.CellFromString(id)
	if !cell.IsValid() {
		return Point{}, fmt.Errorf("h3 cell %q is invalid", id)
	}
	ll, err := cell.LatLng()
	if err != nil {
		return Point{}, err
	}

	return Point{Lat: ll.Lat, Lng: ll.Lng}, nil
}

func radians(d float64) float64 { return d * math.Pi / 180 }
func degrees(r float64) float64 { return r * 180 / math.Pi }
