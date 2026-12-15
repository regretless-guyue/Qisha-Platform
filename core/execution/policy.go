package execution

import (
	"context"
	"fmt"
	"path"
	"strings"
)

// ScopePolicyConfig is the serialisable part of a ScopePolicy. The zero value
// is deliberately restrictive: MaxRisk defaults to medium, and approval is
// required for high and critical operations, with no verifier configured.
type ScopePolicyConfig struct {
	AllowedTools      []string `json:"allowed_tools,omitempty"`
	DeniedTools       []string `json:"denied_tools,omitempty"`
	AllowedTargets    []string `json:"allowed_targets,omitempty"`
	DeniedTargets     []string `json:"denied_targets,omitempty"`
	MaxRisk           Risk     `json:"max_risk,omitempty"`
	RequireApprovalAt Risk     `json:"require_approval_at,omitempty"`
}

// ScopePolicy is a small, explicit allow/deny policy for tool execution.
// ApprovalVerifier is injected by the embedding product; without one, an
// approval-gated request is denied.
type ScopePolicy struct {
	cfg      ScopePolicyConfig
	approver func(ctx context.Context, req Request) (bool, error)
}

// NewScopePolicy validates and constructs a policy.
func NewScopePolicy(cfg ScopePolicyConfig) (*ScopePolicy, error) {
	if cfg.MaxRisk == "" {
		cfg.MaxRisk = RiskMedium
	}
	if !cfg.MaxRisk.Valid() {
		return nil, fmt.Errorf("scope policy: invalid max_risk %q", cfg.MaxRisk)
	}
	if cfg.RequireApprovalAt == "" {
		cfg.RequireApprovalAt = RiskHigh
	}
	if !cfg.RequireApprovalAt.Valid() {
		return nil, fmt.Errorf("scope policy: invalid require_approval_at %q", cfg.RequireApprovalAt)
	}
	return &ScopePolicy{cfg: cfg}, nil
}

// SetApprovalVerifier installs the product's approval verification callback.
func (p *ScopePolicy) SetApprovalVerifier(fn func(ctx context.Context, req Request) (bool, error)) {
	p.approver = fn
}

// Authorize implements Policy.
func (p *ScopePolicy) Authorize(ctx context.Context, req Request) (Decision, error) {
	if p == nil {
		return Decision{Reason: "policy is nil"}, nil
	}
	if denied(req.Tool, p.cfg.DeniedTools) {
		return Decision{Reason: "tool is explicitly denied"}, nil
	}
	if len(p.cfg.AllowedTools) > 0 && !allowed(req.Tool, p.cfg.AllowedTools) {
		return Decision{Reason: "tool is not on the allow list"}, nil
	}
	if denied(req.Target, p.cfg.DeniedTargets) {
		return Decision{Reason: "target is explicitly denied"}, nil
	}
	if len(p.cfg.AllowedTargets) > 0 && !allowed(req.Target, p.cfg.AllowedTargets) {
		return Decision{Reason: "target is not on the allow list"}, nil
	}
	rank, _ := req.Risk.Rank()
	maxRank, _ := p.cfg.MaxRisk.Rank()
	if rank > maxRank {
		return Decision{Reason: fmt.Sprintf("risk %s exceeds max_risk %s", req.Risk, p.cfg.MaxRisk)}, nil
	}
	approvalRank, _ := p.cfg.RequireApprovalAt.Rank()
	if approvalRank > 0 && rank >= approvalRank {
		if strings.TrimSpace(req.ApprovalID) == "" {
			return Decision{NeedsApproval: true, Reason: fmt.Sprintf("risk %s requires approval", req.Risk)}, nil
		}
		if p.approver == nil {
			return Decision{Reason: "approval verifier is not configured"}, nil
		}
		ok, err := p.approver(ctx, req)
		if err != nil {
			return Decision{Reason: "approval verification failed: " + err.Error()}, nil
		}
		if !ok {
			return Decision{Reason: "approval was not verified"}, nil
		}
	}
	return Decision{Allowed: true, Reason: "allowed by scope policy"}, nil
}

func allowed(value string, patterns []string) bool {
	return matchAny(value, patterns)
}

func denied(value string, patterns []string) bool {
	return matchAny(value, patterns)
}

func matchAny(value string, patterns []string) bool {
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if pattern == "*" || pattern == value {
			return true
		}
		if ok, err := path.Match(pattern, value); err == nil && ok {
			return true
		}
		if strings.HasSuffix(pattern, "*") && strings.HasPrefix(value, strings.TrimSuffix(pattern, "*")) {
			return true
		}
	}
	return false
}

// IsAllowed is a convenience helper for tests and callers that only need the
// boolean decision.
func (d Decision) IsAllowed() bool { return d.Allowed && !d.NeedsApproval }
