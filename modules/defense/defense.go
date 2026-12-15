// Package defense provides lightweight, pluggable defensive monitoring
// adapted from Suijin's log and metrics pipeline.
package defense

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Severity string

const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

type LogEntry struct {
	Time    time.Time      `json:"time"`
	Source  string         `json:"source,omitempty"`
	Level   string         `json:"level,omitempty"`
	Message string         `json:"message"`
	Fields  map[string]any `json:"fields,omitempty"`
}

type Metric struct {
	Name   string            `json:"name"`
	Value  float64           `json:"value"`
	Labels map[string]string `json:"labels,omitempty"`
}

type Snapshot struct {
	Logs    []LogEntry `json:"logs,omitempty"`
	Metrics []Metric   `json:"metrics,omitempty"`
}

type Alert struct {
	Rule     string         `json:"rule"`
	Detector string         `json:"detector"`
	Severity Severity       `json:"severity"`
	Message  string         `json:"message"`
	Time     time.Time      `json:"time"`
	Labels   map[string]any `json:"labels,omitempty"`
	Evidence string         `json:"evidence,omitempty"`
}

type Detector interface {
	Name() string
	Detect(ctx context.Context, snapshot Snapshot) ([]Alert, error)
}

type Monitor struct {
	mu        sync.Mutex
	detectors []Detector
	alerts    []Alert
	maxAlerts int
}

func NewMonitor(detectors ...Detector) *Monitor {
	return &Monitor{detectors: append([]Detector(nil), detectors...), maxAlerts: 1000}
}

func (m *Monitor) Register(detector Detector) error {
	if detector == nil {
		return errors.New("defense detector is nil")
	}
	if strings.TrimSpace(detector.Name()) == "" {
		return errors.New("defense detector name is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.detectors = append(m.detectors, detector)
	return nil
}

// Detect fans out a snapshot to every detector, records and returns alerts.
func (m *Monitor) Detect(ctx context.Context, snapshot Snapshot) ([]Alert, error) {
	if m == nil {
		return nil, errors.New("defense monitor is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	detectors := append([]Detector(nil), m.detectors...)
	m.mu.Unlock()
	var alerts []Alert
	var errs []error
	for _, detector := range detectors {
		produced, err := detector.Detect(ctx, snapshot)
		if err != nil {
			errs = append(errs, fmt.Errorf("detector %s: %w", detector.Name(), err))
			continue
		}
		for _, alert := range produced {
			if alert.Time.IsZero() {
				alert.Time = time.Now().UTC()
			}
			if alert.Detector == "" {
				alert.Detector = detector.Name()
			}
			alerts = append(alerts, alert)
		}
	}
	if len(alerts) > 0 {
		m.mu.Lock()
		m.alerts = append(m.alerts, alerts...)
		if len(m.alerts) > m.maxAlerts {
			m.alerts = m.alerts[len(m.alerts)-m.maxAlerts:]
		}
		m.mu.Unlock()
	}
	return alerts, errors.Join(errs...)
}

func (m *Monitor) Alerts() []Alert {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Alert(nil), m.alerts...)
}

// AnomalyDetector keeps a rolling baseline per metric and alerts when the new
// sample differs from the mean by at least Sigma standard deviations.
type AnomalyDetector struct {
	DetectorName string
	Metric       string
	Window       int
	Sigma        float64
	MinSamples   int
	Severity     Severity

	mu     sync.Mutex
	values []float64
}

func (d *AnomalyDetector) Name() string {
	if d.DetectorName != "" {
		return d.DetectorName
	}
	return "anomaly:" + d.Metric
}

func (d *AnomalyDetector) Detect(_ context.Context, snapshot Snapshot) ([]Alert, error) {
	if d.Window <= 0 {
		d.Window = 30
	}
	if d.Sigma <= 0 {
		d.Sigma = 3
	}
	if d.MinSamples < 2 {
		d.MinSamples = 5
	}
	var current *float64
	for _, metric := range snapshot.Metrics {
		if metric.Name == d.Metric {
			value := metric.Value
			current = &value
		}
	}
	if current == nil {
		return nil, nil
	}
	d.mu.Lock()
	values := append([]float64(nil), d.values...)
	d.values = append(d.values, *current)
	if len(d.values) > d.Window {
		d.values = d.values[len(d.values)-d.Window:]
	}
	d.mu.Unlock()
	if len(values) < d.MinSamples {
		return nil, nil
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	var variance float64
	for _, value := range values {
		delta := value - mean
		variance += delta * delta
	}
	stddev := math.Sqrt(variance / float64(len(values)))
	var z float64
	if stddev == 0 {
		if *current == mean {
			return nil, nil
		}
		if *current > mean {
			z = math.Inf(1)
		} else {
			z = math.Inf(-1)
		}
	} else {
		z = (*current - mean) / stddev
	}
	if math.Abs(z) < d.Sigma {
		return nil, nil
	}
	severity := d.Severity
	if severity == "" {
		severity = SeverityHigh
	}
	return []Alert{{
		Rule:     d.Name(),
		Detector: d.Name(),
		Severity: severity,
		Message:  fmt.Sprintf("metric %s value %.4f deviates %.2f sigma from mean %.4f", d.Metric, *current, z, mean),
		Labels:   map[string]any{"metric": d.Metric, "value": *current, "mean": mean, "stddev": stddev, "zscore": z},
	}}, nil
}

// Signature is a regular-expression log rule.
type Signature struct {
	Name     string
	Pattern  *regexp.Regexp
	Severity Severity
}

type LogDetector struct {
	DetectorName string
	Signatures   []Signature
	MaxMatches   int
}

func (d *LogDetector) Name() string {
	if d.DetectorName != "" {
		return d.DetectorName
	}
	return "log-signatures"
}

func (d *LogDetector) Detect(_ context.Context, snapshot Snapshot) ([]Alert, error) {
	if d == nil {
		return nil, errors.New("log detector is nil")
	}
	var alerts []Alert
	for _, entry := range snapshot.Logs {
		text := strings.TrimSpace(entry.Message)
		if text == "" {
			continue
		}
		for _, sig := range d.Signatures {
			if sig.Pattern == nil || !sig.Pattern.MatchString(text) {
				continue
			}
			name := sig.Name
			if name == "" {
				name = sig.Pattern.String()
			}
			severity := sig.Severity
			if severity == "" {
				severity = SeverityMedium
			}
			alerts = append(alerts, Alert{
				Rule:     name,
				Detector: d.Name(),
				Severity: severity,
				Message:  text,
				Time:     entry.Time,
				Evidence: entry.Source,
				Labels:   map[string]any{"source": entry.Source, "level": entry.Level},
			})
			if d.MaxMatches > 0 && len(alerts) >= d.MaxMatches {
				return alerts, nil
			}
		}
	}
	return alerts, nil
}

func SortedAlerts(alerts []Alert) []Alert {
	out := append([]Alert(nil), alerts...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}
