package availability

import (
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/fleet"
	"app/models"
)

type Availability struct {
	Status string `json:"status"`
}

func (f *Availability) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Status, rule.Required, rule.In("available", "offline")))
}

// Update takes a driver on or off shift. A busy driver stays busy.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[Availability]()
	if err != nil {
		return web.Fail(err)
	}
	driver := models.CurrentDriver(r)

	var status fleet.Status
	if form.Status == "available" {
		status, err = fleet.GoOnline(r, driver.ID, driver.Rating, driver.AcceptanceRate())
	} else {
		status, err = fleet.GoOffline(r, driver.ID)
	}
	if err != nil {
		return web.Fail(err)
	}

	res := web.JSON(map[string]fleet.Status{"status": status})
	if string(status) != form.Status {
		res.Status = http.StatusConflict
	}

	return res
}
