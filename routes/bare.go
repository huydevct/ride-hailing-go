package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/locationsocket"
)

// Bare routes skip sessions and CSRF. The location socket lives for hours,
// so it has no request timeout.
func Bare(route *routing.Router, cfg *config.Config) {
	route.Handle("GET /ws/driver", locationsocket.Handler).Timeout(0)
}
