package defense

import (
	"context"
	"regexp"
	"testing"
)

func TestAnomalyDetectorFlagsOutlierAfterBaseline(t *testing.T) {
	d := &AnomalyDetector{Metric: "cpu", Window: 30, Sigma: 3, MinSamples: 3}
	for i := 0; i < 4; i++ {
		alerts, err := d.Detect(context.Background(), Snapshot{Metrics: []Metric{{Name: "cpu", Value: 10}}})
		if err != nil {
			t.Fatalf("baseline detect: %v", err)
		}
		if len(alerts) != 0 {
			t.Fatalf("baseline sample %d raised alerts: %#v", i, alerts)
		}
	}
	alerts, err := d.Detect(context.Background(), Snapshot{Metrics: []Metric{{Name: "cpu", Value: 50}}})
	if err != nil {
		t.Fatalf("outlier detect: %v", err)
	}
	if len(alerts) != 1 {
		t.Fatalf("alerts = %#v, want one anomaly", alerts)
	}
	if alerts[0].Rule != "anomaly:cpu" || alerts[0].Severity != SeverityHigh {
		t.Fatalf("unexpected alert: %#v", alerts[0])
	}
}

func TestLogDetectorMatchesSignaturesAndCapsResults(t *testing.T) {
	d := &LogDetector{
		DetectorName: "ssh-bruteforce",
		Signatures: []Signature{{
			Name: "failed-password", Pattern: regexp.MustCompile(`(?i)failed password`), Severity: SeverityHigh,
		}},
		MaxMatches: 2,
	}
	snapshot := Snapshot{Logs: []LogEntry{
		{Message: "Failed password for root"},
		{Message: "accepted publickey"},
		{Message: "failed password for admin"},
		{Message: "failed password for guest"},
	}}
	alerts, err := d.Detect(context.Background(), snapshot)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if len(alerts) != 2 {
		t.Fatalf("alerts = %d, want MaxMatches cap 2", len(alerts))
	}
	for _, alert := range alerts {
		if alert.Rule != "failed-password" || alert.Detector != "ssh-bruteforce" {
			t.Fatalf("unexpected alert: %#v", alert)
		}
	}
}

func TestMonitorAccumulatesDetectionsAndSortsAlerts(t *testing.T) {
	d := &LogDetector{Signatures: []Signature{{Name: "err", Pattern: regexp.MustCompile(`ERROR`)}}}
	m := NewMonitor(d)
	if _, err := m.Detect(context.Background(), Snapshot{Logs: []LogEntry{{Message: "ERROR one"}}}); err != nil {
		t.Fatalf("first detect: %v", err)
	}
	if _, err := m.Detect(context.Background(), Snapshot{}); err != nil {
		t.Fatalf("second detect: %v", err)
	}
	if len(m.Alerts()) != 1 {
		t.Fatalf("alerts = %d, want 1", len(m.Alerts()))
	}
}
