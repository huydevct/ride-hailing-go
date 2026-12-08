package surges

import (
	"go.laravel.com/web"

	"app/pricing"
	"app/support/geo"
)

type cellSurge struct {
	Cell   string    `json:"cell"`
	Center geo.Point `json:"center"`
	Surge  float64   `json:"surge"`
}

// Index returns every surging H3 cell, for the heatmap (internal).
func Index(r *web.Request) *web.Response {
	surges, err := pricing.SurgeMap(r)
	if err != nil {
		return web.Fail(err)
	}

	cells := make([]cellSurge, 0, len(surges))
	for cell, surge := range surges {
		center, err := geo.CellCenter(cell)
		if err != nil {
			continue
		}
		cells = append(cells, cellSurge{Cell: cell, Center: center, Surge: surge})
	}

	return web.JSON(cells)
}
