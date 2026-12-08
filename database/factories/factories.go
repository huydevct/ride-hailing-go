package factories

import (
	"fmt"

	"go.laravel.com/factory"

	"app/models"
)

var Rider = factory.New(func(fake *factory.Faker) models.Rider {
	return models.Rider{
		Name:  fake.Name(),
		Phone: fmt.Sprintf("09%08d", fake.Unique().Number(0, 99999999)),
	}
})

var Driver = factory.New(func(fake *factory.Faker) models.Driver {
	return models.Driver{
		Name:         fake.Name(),
		Phone:        fmt.Sprintf("08%08d", fake.Unique().Number(0, 99999999)),
		VehiclePlate: fmt.Sprintf("29A-%05d", fake.Unique().Number(0, 99999)),
		Rating:       4.5 + fake.Float(0, 0.5),
	}
})
