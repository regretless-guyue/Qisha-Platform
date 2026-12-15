package telemetry

import (
	"testing"
	"time"
)

func TestSigmaRuleMatchWithModifiersAndCondition(t *testing.T) {
	rule, err := ParseSigma([]byte(`
title: Suspicious denied access
logsource:
  product: linux
detection:
  selection:
    event.code: 4625
    message|contains: denied
  filter:
    user: root
  condition: selection and not filter
level: high
`))
	if err != nil {
		t.Fatalf("parse sigma: %v", err)
	}
	matched, err := rule.Match(map[string]any{"event.code": 4625, "message": "Access denied for admin", "user": "admin"})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if !matched {
		t.Fatalf("expected rule to match non-root denied event")
	}
	matched, err = rule.Match(map[string]any{"event.code": 4625, "message": "Access denied for root", "user": "root"})
	if err != nil {
		t.Fatalf("match filtered: %v", err)
	}
	if matched {
		t.Fatalf("filter selection should suppress root event")
	}
	if _, err := ParseSigma([]byte("title: bad\ndetection:\n  condition: selection\n")); err == nil {
		t.Fatalf("sigma without selections should fail")
	}
}

func TestOCSFProcessEventRoundTrips(t *testing.T) {
	event := NewProcessEvent("alice", "host-1", "/usr/bin/id", time.Unix(1700000000, 0))
	if err := event.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	raw, err := event.JSON()
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(raw) == 0 {
		t.Fatalf("empty OCSF JSON")
	}
	bad := event
	bad.ClassUID = 0
	if err := bad.Validate(); err == nil {
		t.Fatalf("class_uid 0 should fail validation")
	}
}
