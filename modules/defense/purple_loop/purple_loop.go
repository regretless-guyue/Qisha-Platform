// Package purple_loop implements SplitAgent-inspired exercise feedback loops:
// an attack case is executed through the Qisha execution gateway and the
// resulting observation snapshot is evaluated by the defense monitor.
package purple_loop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/defense"
)

type AttackCase struct {
	ID           string
	Name         string
	Description  string
	Request      execution.Request
	ExpectedRule string
	Observe      func(ctx context.Context, result execution.Result, err error) defense.Snapshot
	Severity     defense.Severity
}

type Outcome struct {
	CaseID         string           `json:"case_id"`
	Name           string           `json:"name"`
	ExpectedRule   string           `json:"expected_rule,omitempty"`
	Executed       bool             `json:"executed"`
	Detection      bool             `json:"detection"`
	Passed         bool             `json:"passed"`
	Score          float64          `json:"score"`
	Execution      execution.Result `json:"execution,omitempty"`
	ExecutionError string           `json:"execution_error,omitempty"`
	Alerts         []defense.Alert  `json:"alerts,omitempty"`
	Feedback       string           `json:"feedback,omitempty"`
}

type Report struct {
	Total         int       `json:"total"`
	Passed        int       `json:"passed"`
	DetectionRate float64   `json:"detection_rate"`
	Score         float64   `json:"score"`
	Outcomes      []Outcome `json:"outcomes"`
}

type Loop struct {
	gateway *execution.Gateway
	monitor *defense.Monitor
}

func New(gateway *execution.Gateway, monitor *defense.Monitor) (*Loop, error) {
	if gateway == nil {
		return nil, errors.New("purple loop: execution gateway is required")
	}
	if monitor == nil {
		return nil, errors.New("purple loop: defense monitor is required")
	}
	return &Loop{gateway: gateway, monitor: monitor}, nil
}

// Run executes every case sequentially. An empty ExpectedRule means the case
// exercises a benign baseline and passes when no alert is raised.
func (l *Loop) Run(ctx context.Context, cases []AttackCase) (Report, error) {
	if l == nil || l.gateway == nil || l.monitor == nil {
		return Report{}, errors.New("purple loop is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	report := Report{Outcomes: make([]Outcome, 0, len(cases))}
	for _, testCase := range cases {
		if strings.TrimSpace(testCase.Request.TaskID) == "" || strings.TrimSpace(testCase.Request.Actor) == "" {
			return report, fmt.Errorf("purple loop case %q: execution request requires task_id and actor", testCase.ID)
		}
		result, execErr := l.gateway.Execute(ctx, testCase.Request)
		outcome := Outcome{
			CaseID:       testCase.ID,
			Name:         testCase.Name,
			ExpectedRule: testCase.ExpectedRule,
			Executed:     result.ExitCode == 0 && execErr == nil,
			Execution:    result,
		}
		if execErr != nil {
			outcome.ExecutionError = execErr.Error()
		}
		var snapshot defense.Snapshot
		if testCase.Observe != nil {
			snapshot = testCase.Observe(ctx, result, execErr)
		}
		alerts, detectErr := l.monitor.Detect(ctx, snapshot)
		outcome.Alerts = alerts
		detected := false
		if strings.TrimSpace(testCase.ExpectedRule) == "" {
			detected = len(alerts) == 0
		} else {
			for _, alert := range alerts {
				if alert.Rule == testCase.ExpectedRule {
					detected = true
					break
				}
			}
		}
		outcome.Detection = detected
		switch {
		case execErr != nil:
			outcome.Passed = false
			outcome.Score = 0
			outcome.Feedback = "attack step did not execute: " + execErr.Error()
		case detectErr != nil:
			outcome.Passed = false
			outcome.Score = 0
			outcome.Feedback = "detection evaluation error: " + detectErr.Error()
		case detected:
			outcome.Passed = true
			outcome.Score = 1
			if testCase.ExpectedRule == "" {
				outcome.Feedback = "benign baseline stayed quiet"
			} else {
				outcome.Feedback = "attack case matched expected rule " + testCase.ExpectedRule
			}
		default:
			outcome.Passed = false
			outcome.Score = 0
			if testCase.ExpectedRule == "" {
				outcome.Feedback = "benign baseline raised unexpected alerts"
			} else {
				outcome.Feedback = "expected rule " + testCase.ExpectedRule + " did not fire"
			}
		}
		report.Total++
		if outcome.Passed {
			report.Passed++
		}
		report.Score += outcome.Score
		report.Outcomes = append(report.Outcomes, outcome)
	}
	if report.Total > 0 {
		report.Score /= float64(report.Total)
		report.DetectionRate = float64(report.Passed) / float64(report.Total)
	}
	return report, nil
}
