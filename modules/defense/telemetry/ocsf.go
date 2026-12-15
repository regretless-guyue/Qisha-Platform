// Package telemetry implements AutoBot-inspired event telemetry with an
// OCSF-shaped event envelope, a Sigma rule subset and pluggable sources.
package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Event follows the OCSF base event profile. Field names mirror OCSF JSON
// property names so downstream SIEM/XDR consumers can ingest them directly.
type Event struct {
	ClassUID     int              `json:"class_uid"`
	ClassName    string           `json:"class_name"`
	CategoryUID  int              `json:"category_uid,omitempty"`
	CategoryName string           `json:"category_name,omitempty"`
	ActivityID   int              `json:"activity_id,omitempty"`
	ActivityName string           `json:"activity_name,omitempty"`
	SeverityID   int              `json:"severity_id"`
	Severity     string           `json:"severity,omitempty"`
	Time         int64            `json:"time"`
	ReceivedTime int64            `json:"time_received,omitempty"`
	Metadata     map[string]any   `json:"metadata,omitempty"`
	Actor        map[string]any   `json:"actor,omitempty"`
	SrcEndpoint  map[string]any   `json:"src_endpoint,omitempty"`
	DstEndpoint  map[string]any   `json:"dst_endpoint,omitempty"`
	Observables  []map[string]any `json:"observables,omitempty"`
	StatusID     int              `json:"status_id,omitempty"`
	RawData      string           `json:"raw_data,omitempty"`
}

func (e Event) Validate() error {
	if e.ClassUID <= 0 {
		return errors.New("ocsf event: class_uid must be positive")
	}
	if strings.TrimSpace(e.ClassName) == "" {
		return errors.New("ocsf event: class_name is required")
	}
	if e.SeverityID < 0 || e.SeverityID > 6 {
		return errors.New("ocsf event: severity_id must be between 0 and 6")
	}
	if e.Time <= 0 {
		return errors.New("ocsf event: time is required")
	}
	return nil
}

func (e Event) JSON() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(e)
}

func (e *Event) SetRawJSON(data []byte) error {
	if e == nil {
		return errors.New("ocsf event is nil")
	}
	if !json.Valid(data) {
		return errors.New("raw event data is not valid JSON")
	}
	e.RawData = string(data)
	return nil
}

func SeverityName(id int) string {
	switch id {
	case 0:
		return "Unknown"
	case 1:
		return "Informational"
	case 2:
		return "Low"
	case 3:
		return "Medium"
	case 4:
		return "High"
	case 5:
		return "Critical"
	case 6:
		return "Fatal"
	default:
		return fmt.Sprintf("Unknown(%d)", id)
	}
}

// NewProcessEvent creates a minimal OCSF Process Activity (class 1007) event.
func NewProcessEvent(actor, srcHost, commandLine string, at time.Time) Event {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	actorMap := map[string]any{}
	if actor != "" {
		actorMap["user"] = map[string]any{"name": actor}
	}
	src := map[string]any{}
	if srcHost != "" {
		src["hostname"] = srcHost
	}
	return Event{
		ClassUID:     1007,
		ClassName:    "Process Activity",
		CategoryUID:  1,
		CategoryName: "System Activity",
		ActivityID:   1,
		ActivityName: "Launch",
		SeverityID:   1,
		Severity:     SeverityName(1),
		Time:         at.UTC().Unix(),
		Actor:        actorMap,
		SrcEndpoint:  src,
		RawData:      commandLine,
	}
}
