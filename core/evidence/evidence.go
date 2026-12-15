// Package evidence defines the unified evidence record exchanged by all Qisha
// modules. The record deliberately carries references (poc_ref) instead of raw
// secrets or command output, so it is safe to persist and publish in reports.
package evidence

import (
	"errors"
	"fmt"
	"strings"
)

// Module identifiers accepted in evidence records.
const (
	ModuleRecon    = "recon"
	ModuleBypass   = "bypass"
	ModuleMutation = "mutation"
	ModuleExec     = "exec"
	ModuleLateral  = "lateral"
	ModuleC2       = "c2"
	ModuleDefense  = "defense"
	ModuleAudit    = "audit"
	ModuleGraph    = "graph"
)

const (
	LevelL1 = "L1"
	LevelL2 = "L2"
	LevelL3 = "L3"
	LevelL4 = "L4"
)

const (
	StatusConfirmed  = "confirmed"
	StatusUnverified = "unverified"
	StatusRejected   = "rejected"
	StatusTimeout    = "timeout"
)

// Record is the canonical evidence JSON shape shared by every module.
type Record struct {
	Module        string `json:"module"`
	Target        string `json:"target"`
	Action        string `json:"action"`
	EvidenceLevel string `json:"evidence_level"`
	PocRef        string `json:"poc_ref"`
	SessionID     string `json:"session_id"`
	Status        string `json:"status"`
}

var validModules = map[string]bool{
	ModuleRecon: true, ModuleBypass: true, ModuleMutation: true, ModuleExec: true,
	ModuleLateral: true, ModuleC2: true, ModuleDefense: true, ModuleAudit: true,
	ModuleGraph: true,
}

func ValidModule(module string) bool { return validModules[strings.ToLower(strings.TrimSpace(module))] }

func ValidLevel(level string) bool {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case LevelL1, LevelL2, LevelL3, LevelL4:
		return true
	default:
		return false
	}
}

func ValidStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusConfirmed, StatusUnverified, StatusRejected, StatusTimeout:
		return true
	default:
		return false
	}
}

// Normalize canonicalizes casing/whitespace and enforces the evidence rule:
// a confirmed high-risk finding without a usable poc_ref is downgraded to
// unverified. It never silently upgrades a finding.
func (r Record) Normalize(highRisk bool) Record {
	r.Module = strings.ToLower(strings.TrimSpace(r.Module))
	r.Target = strings.TrimSpace(r.Target)
	r.Action = strings.TrimSpace(r.Action)
	r.EvidenceLevel = strings.ToUpper(strings.TrimSpace(r.EvidenceLevel))
	r.PocRef = strings.TrimSpace(r.PocRef)
	r.SessionID = strings.TrimSpace(r.SessionID)
	r.Status = strings.ToLower(strings.TrimSpace(r.Status))
	if r.Status == "" {
		r.Status = StatusUnverified
	}
	if r.EvidenceLevel == "" {
		r.EvidenceLevel = LevelL1
	}
	if !ValidLevel(r.EvidenceLevel) {
		r.EvidenceLevel = LevelL1
	}
	if !ValidStatus(r.Status) {
		r.Status = StatusUnverified
	}
	if highRisk && r.Status == StatusConfirmed && r.PocRef == "" {
		r.Status = StatusUnverified
	}
	return r
}

// Validate checks the normalized record. A confirmed high-risk record is only
// valid when it carries a poc_ref; callers with risk context should call
// Normalize(true) first if they want automatic downgrade semantics.
func (r Record) Validate() error {
	if !ValidModule(r.Module) {
		return fmt.Errorf("evidence: unknown module %q", r.Module)
	}
	if strings.TrimSpace(r.Target) == "" {
		return errors.New("evidence: target is required")
	}
	if strings.TrimSpace(r.Action) == "" {
		return errors.New("evidence: action is required")
	}
	if !ValidLevel(r.EvidenceLevel) {
		return fmt.Errorf("evidence: invalid evidence_level %q", r.EvidenceLevel)
	}
	if !ValidStatus(r.Status) {
		return fmt.Errorf("evidence: invalid status %q", r.Status)
	}
	if r.SessionID == "" {
		return errors.New("evidence: session_id is required")
	}
	return nil
}

// New builds a normalized record. It is a convenience for modules that do not
// have a risk grade at hand; pass highRisk=true for high/critical findings.
func New(module, target, action, sessionID, level, pocRef, status string, highRisk bool) (Record, error) {
	r := Record{
		Module: module, Target: target, Action: action,
		EvidenceLevel: level, PocRef: pocRef, SessionID: sessionID, Status: status,
	}.Normalize(highRisk)
	if err := r.Validate(); err != nil {
		return Record{}, err
	}
	return r, nil
}
