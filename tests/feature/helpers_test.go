package feature_test

import (
	"encoding/json/jsontext"
	"strconv"

	"app/jobs"
	"app/models"
)

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func jobsDeliver(event models.OutboxEvent) jobs.DeliverEvent {
	return jobs.DeliverEvent{EventID: event.ID, Type: event.Type, AggregateID: event.AggregateID, Payload: jsontext.Value(event.Payload)}
}
