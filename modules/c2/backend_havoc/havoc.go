// Package backend_havoc adapts a Havoc teamserver client to the Qisha C2
// backend API. OPSEC profiles come from explicit operator configuration; no
// defaults, credentials or listener addresses are embedded here.
package backend_havoc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/core/c2"
)

// Client is implemented by a host-provided Havoc teamserver client wrapper.
type Client interface {
	ListAgents(ctx context.Context) ([]c2.Session, error)
	CreateListener(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error)
	Task(ctx context.Context, agentID, action string, args []string, timeout time.Duration) (c2.TaskResult, error)
	Close() error
}

type Adapter struct {
	client Client
	name   string
}

func New(client Client) (*Adapter, error) {
	if client == nil {
		return nil, errors.New("havoc adapter: client is required")
	}
	return &Adapter{client: client, name: "havoc"}, nil
}

func (a *Adapter) Name() string { return a.name }

func (a *Adapter) Capabilities() []string {
	return []string{"sessions", "listeners", "command", "upload", "download", "opsec-profile"}
}

func (a *Adapter) ListSessions(ctx context.Context) ([]c2.Session, error) {
	if a == nil || a.client == nil {
		return nil, errors.New("havoc adapter is not configured")
	}
	agents, err := a.client.ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("havoc list agents: %w", err)
	}
	return agents, nil
}

func (a *Adapter) CreateListener(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	if a == nil || a.client == nil {
		return c2.Listener{}, errors.New("havoc adapter is not configured")
	}
	if strings.TrimSpace(spec.Name) == "" || strings.TrimSpace(spec.Protocol) == "" {
		return c2.Listener{}, errors.New("havoc listener requires name and protocol")
	}
	listener, err := a.client.CreateListener(ctx, spec)
	if err != nil {
		return c2.Listener{}, fmt.Errorf("havoc create listener: %w", err)
	}
	return listener, nil
}

func (a *Adapter) Task(ctx context.Context, task c2.Task) (c2.TaskResult, error) {
	if a == nil || a.client == nil {
		return c2.TaskResult{}, errors.New("havoc adapter is not configured")
	}
	if strings.TrimSpace(task.SessionID) == "" || strings.TrimSpace(task.Action) == "" {
		return c2.TaskResult{}, errors.New("havoc task requires session_id and action")
	}
	result, err := a.client.Task(ctx, task.SessionID, task.Action, append([]string(nil), task.Args...), task.Timeout)
	if err != nil {
		return c2.TaskResult{}, fmt.Errorf("havoc task: %w", err)
	}
	return result, nil
}

func (a *Adapter) Close() error {
	if a == nil || a.client == nil {
		return nil
	}
	return a.client.Close()
}

var _ c2.Backend = (*Adapter)(nil)
