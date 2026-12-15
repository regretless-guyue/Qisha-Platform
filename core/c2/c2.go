// Package c2 defines the backend interface for command-and-control adapters.
// Qisha ships protocol-independent adapters only; credentials, listener
// addresses and operator identities are supplied by the host configuration.
package c2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/core/execution"
)

type Session struct {
	ID       string            `json:"id"`
	Host     string            `json:"host,omitempty"`
	User     string            `json:"user,omitempty"`
	OS       string            `json:"os,omitempty"`
	Arch     string            `json:"arch,omitempty"`
	Kind     string            `json:"kind,omitempty"`
	LastSeen time.Time         `json:"last_seen,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type ListenerSpec struct {
	Name     string         `json:"name"`
	Protocol string         `json:"protocol"`
	Bind     string         `json:"bind,omitempty"`
	Config   map[string]any `json:"config,omitempty"`
}

type Listener struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Bind     string `json:"bind,omitempty"`
	Active   bool   `json:"active"`
}

// PayloadSpec describes an implant/payload artifact requested from a C2
// backend. Transport, keys and implant settings are supplied by the backend's
// operator configuration, never embedded in Qisha source.
type PayloadSpec struct {
	Name    string            `json:"name"`
	OS      string            `json:"os,omitempty"`
	Arch    string            `json:"arch,omitempty"`
	Format  string            `json:"format,omitempty"`
	Options map[string]string `json:"options,omitempty"`
}

// Payload is a backend-owned artifact reference. Qisha deliberately carries a
// reference instead of raw binary bytes so evidence logs stay small.
type Payload struct {
	ID   string      `json:"id"`
	Spec PayloadSpec `json:"spec"`
	Ref  string      `json:"ref,omitempty"`
}

// PayloadBuilder is an optional capability for C2 backends that can generate
// payload artifacts. Backends without it remain valid command/session backends.
type PayloadBuilder interface {
	BuildPayload(ctx context.Context, spec PayloadSpec) (Payload, error)
}

// ListenerRequest is the gateway-audited listener creation request.
type ListenerRequest struct {
	Backend    string
	Name       string
	Protocol   string
	Bind       string
	Config     map[string]string
	TaskID     string
	Actor      string
	Target     string
	Risk       execution.Risk
	ApprovalID string
	DryRun     bool
}

// PayloadRequest is the gateway-audited payload build request.
type PayloadRequest struct {
	Backend    string
	Spec       PayloadSpec
	TaskID     string
	Actor      string
	Target     string
	Risk       execution.Risk
	ApprovalID string
	DryRun     bool
}

type Task struct {
	SessionID string
	Action    string
	Args      []string
	Timeout   time.Duration
}

type TaskResult struct {
	Output    string         `json:"output,omitempty"`
	ExitCode  int            `json:"exit_code"`
	TimedOut  bool           `json:"timed_out,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// Backend is the only contract a C2 integration needs to implement.
type Backend interface {
	Name() string
	Capabilities() []string
	ListSessions(ctx context.Context) ([]Session, error)
	CreateListener(ctx context.Context, spec ListenerSpec) (Listener, error)
	Task(ctx context.Context, task Task) (TaskResult, error)
	Close() error
}

type Registry struct {
	mu       sync.RWMutex
	backends map[string]Backend
}

func NewRegistry() *Registry {
	return &Registry{backends: make(map[string]Backend)}
}

func (r *Registry) Register(backend Backend) error {
	if backend == nil {
		return errors.New("c2 backend is nil")
	}
	name := strings.TrimSpace(backend.Name())
	if name == "" {
		return errors.New("c2 backend name is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.backends[name]; exists {
		return fmt.Errorf("c2 backend %q already registered", name)
	}
	r.backends[name] = backend
	return nil
}

func (r *Registry) Get(name string) (Backend, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	backend, ok := r.backends[strings.TrimSpace(name)]
	return backend, ok
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.backends))
	for name := range r.backends {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Dispatcher routes C2 tasks through the Qisha execution gateway so policy,
// approval and evidence handling are identical to every other module.
type Dispatcher struct {
	registry *Registry
	gateway  *execution.Gateway
}

// NewDispatcher accepts an existing gateway whose executor routes c2.task to
// GatewayExecutor. Use NewDispatcherWithExecution to construct a dedicated,
// correctly routed gateway from a policy and recorder.
func NewDispatcher(registry *Registry, gateway *execution.Gateway) (*Dispatcher, error) {
	if registry == nil {
		return nil, errors.New("c2 dispatcher: registry is required")
	}
	if gateway == nil {
		return nil, errors.New("c2 dispatcher: execution gateway is required")
	}
	return &Dispatcher{registry: registry, gateway: gateway}, nil
}

func NewDispatcherWithExecution(registry *Registry, policy execution.Policy, recorder execution.Recorder) (*Dispatcher, error) {
	if registry == nil {
		return nil, errors.New("c2 dispatcher: registry is required")
	}
	gateway, err := execution.NewGateway(policy, &GatewayExecutor{Registry: registry}, recorder)
	if err != nil {
		return nil, err
	}
	return &Dispatcher{registry: registry, gateway: gateway}, nil
}

type SubmitRequest struct {
	Backend    string
	SessionID  string
	Action     string
	Args       []string
	TaskID     string
	Actor      string
	Target     string
	Risk       execution.Risk
	Timeout    time.Duration
	ApprovalID string
	DryRun     bool
}

func (d *Dispatcher) Submit(ctx context.Context, req SubmitRequest) (TaskResult, error) {
	if d == nil || d.gateway == nil || d.registry == nil {
		return TaskResult{}, errors.New("c2 dispatcher is not configured")
	}
	if strings.TrimSpace(req.Backend) == "" || strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.Action) == "" {
		return TaskResult{}, errors.New("c2 submit requires backend, session_id and action")
	}
	if _, ok := d.registry.Get(req.Backend); !ok {
		return TaskResult{}, fmt.Errorf("unknown c2 backend %q", req.Backend)
	}
	timeout := req.Timeout
	if timeout < 0 {
		timeout = 0
	}
	result, err := d.gateway.Execute(ctx, execution.Request{
		TaskID:     req.TaskID,
		Actor:      req.Actor,
		Tool:       "c2.task",
		Target:     req.Target,
		Args:       append([]string(nil), req.Args...),
		Risk:       req.Risk,
		Timeout:    timeout,
		ApprovalID: req.ApprovalID,
		DryRun:     req.DryRun,
		Metadata: map[string]string{
			"c2_backend": req.Backend,
			"c2_session": req.SessionID,
			"c2_action":  req.Action,
		},
	})
	if err != nil {
		return TaskResult{}, err
	}
	return TaskResult{Output: result.Output, ExitCode: result.ExitCode, TimedOut: result.TimedOut, Truncated: result.Truncated}, nil
}

// CreateListener creates a C2 listener through the shared execution gateway so
// policy, approval and hash-chained evidence apply to every control action.
func (d *Dispatcher) CreateListener(ctx context.Context, req ListenerRequest) (Listener, error) {
	if d == nil || d.gateway == nil || d.registry == nil {
		return Listener{}, errors.New("c2 dispatcher is not configured")
	}
	if strings.TrimSpace(req.Backend) == "" || strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Protocol) == "" {
		return Listener{}, errors.New("c2 listener requires backend, name and protocol")
	}
	if _, ok := d.registry.Get(req.Backend); !ok {
		return Listener{}, fmt.Errorf("unknown c2 backend %q", req.Backend)
	}
	result, err := d.gateway.Execute(ctx, execution.Request{
		TaskID: req.TaskID, Actor: req.Actor, Tool: "c2.listener", Target: req.Target,
		Risk: req.Risk, ApprovalID: req.ApprovalID, DryRun: req.DryRun,
		Metadata: map[string]string{
			"c2_backend":  req.Backend,
			"c2_name":     req.Name,
			"c2_protocol": req.Protocol,
			"c2_bind":     req.Bind,
			"c2_config":   encodeConfig(req.Config),
		},
	})
	if err != nil {
		return Listener{}, err
	}
	if req.DryRun {
		return Listener{}, nil
	}
	var listener Listener
	if err := json.Unmarshal([]byte(result.Output), &listener); err != nil {
		return Listener{}, fmt.Errorf("decode c2 listener result: %w", err)
	}
	return listener, nil
}

// BuildPayload creates a payload artifact through the gateway-audited C2
// control path. Backends that do not implement PayloadBuilder return an error.
func (d *Dispatcher) BuildPayload(ctx context.Context, req PayloadRequest) (Payload, error) {
	if d == nil || d.gateway == nil || d.registry == nil {
		return Payload{}, errors.New("c2 dispatcher is not configured")
	}
	if strings.TrimSpace(req.Backend) == "" || strings.TrimSpace(req.Spec.Name) == "" {
		return Payload{}, errors.New("c2 payload requires backend and payload name")
	}
	if _, ok := d.registry.Get(req.Backend); !ok {
		return Payload{}, fmt.Errorf("unknown c2 backend %q", req.Backend)
	}
	meta := map[string]string{
		"c2_backend":      req.Backend,
		"c2_payload_name": req.Spec.Name,
		"c2_os":           req.Spec.OS,
		"c2_arch":         req.Spec.Arch,
		"c2_format":       req.Spec.Format,
		"c2_options":      encodeConfig(req.Spec.Options),
	}
	result, err := d.gateway.Execute(ctx, execution.Request{
		TaskID: req.TaskID, Actor: req.Actor, Tool: "c2.payload", Target: req.Target,
		Risk: req.Risk, ApprovalID: req.ApprovalID, DryRun: req.DryRun, Metadata: meta,
	})
	if err != nil {
		return Payload{}, err
	}
	if req.DryRun {
		return Payload{}, nil
	}
	var payload Payload
	if err := json.Unmarshal([]byte(result.Output), &payload); err != nil {
		return Payload{}, fmt.Errorf("decode c2 payload result: %w", err)
	}
	return payload, nil
}

// encodeConfig encodes small string maps into execution metadata. Values are
// JSON-encoded so commas/newlines inside a value remain unambiguous.
func encodeConfig(config map[string]string) string {
	if len(config) == 0 {
		return ""
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeConfig(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var config map[string]string
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil
	}
	return config
}

// GatewayExecutor adapts the C2 registry to execution.Executor. It is used by
// the Dispatcher and can also be wired directly into a host execution gateway.
type GatewayExecutor struct {
	Registry *Registry
}

func (e *GatewayExecutor) Execute(ctx context.Context, req execution.Request) (execution.Result, error) {
	if e == nil || e.Registry == nil {
		return execution.Result{}, errors.New("c2 gateway executor: registry is required")
	}
	if req.Tool != "c2.task" && req.Tool != "c2.listener" && req.Tool != "c2.payload" {
		return execution.Result{}, fmt.Errorf("c2 gateway executor: unsupported tool %q", req.Tool)
	}
	backendName := req.Metadata["c2_backend"]
	backend, ok := e.Registry.Get(backendName)
	if !ok {
		return execution.Result{}, fmt.Errorf("unknown c2 backend %q", backendName)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if req.Timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	switch req.Tool {
	case "c2.listener":
		config := map[string]any{}
		for key, value := range decodeConfig(req.Metadata["c2_config"]) {
			config[key] = value
		}
		listener, err := backend.CreateListener(callCtx, ListenerSpec{
			Name:     req.Metadata["c2_name"],
			Protocol: req.Metadata["c2_protocol"],
			Bind:     req.Metadata["c2_bind"],
			Config:   config,
		})
		if err != nil {
			return execution.Result{}, fmt.Errorf("c2 backend %s: %w", backendName, err)
		}
		raw, err := json.Marshal(listener)
		if err != nil {
			return execution.Result{}, fmt.Errorf("c2 listener result: %w", err)
		}
		return execution.Result{Output: string(raw)}, nil
	case "c2.payload":
		builder, ok := backend.(PayloadBuilder)
		if !ok {
			return execution.Result{}, fmt.Errorf("c2 backend %s does not support payload building", backendName)
		}
		payload, err := builder.BuildPayload(callCtx, PayloadSpec{
			Name:    req.Metadata["c2_payload_name"],
			OS:      req.Metadata["c2_os"],
			Arch:    req.Metadata["c2_arch"],
			Format:  req.Metadata["c2_format"],
			Options: decodeConfig(req.Metadata["c2_options"]),
		})
		if err != nil {
			return execution.Result{}, fmt.Errorf("c2 backend %s: %w", backendName, err)
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return execution.Result{}, fmt.Errorf("c2 payload result: %w", err)
		}
		return execution.Result{Output: string(raw)}, nil
	}
	sessionID := req.Metadata["c2_session"]
	action := req.Metadata["c2_action"]
	result, err := backend.Task(callCtx, Task{
		SessionID: sessionID,
		Action:    action,
		Args:      append([]string(nil), req.Args...),
		Timeout:   req.Timeout,
	})
	if err != nil {
		return execution.Result{}, fmt.Errorf("c2 backend %s: %w", backendName, err)
	}
	return execution.Result{
		Output:    result.Output,
		ExitCode:  result.ExitCode,
		TimedOut:  result.TimedOut,
		Truncated: result.Truncated,
	}, nil
}
