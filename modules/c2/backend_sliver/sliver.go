// Package backend_sliver adapts a Sliver client to the Qisha C2 backend API.
// The adapter deliberately depends on an interface instead of the Sliver gRPC
// package so that Qisha's dependency graph and operator configuration remain
// under the host's control.
package backend_sliver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/core/c2"
)

// Client is implemented by a host-provided Sliver gRPC client wrapper.
type Client interface {
	ListSessions(ctx context.Context) ([]c2.Session, error)
	CreateListener(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error)
	Execute(ctx context.Context, sessionID, action string, args []string, timeout time.Duration) (c2.TaskResult, error)
	Close() error
}

type Adapter struct {
	client Client
	name   string
}

func New(client Client) (*Adapter, error) {
	if client == nil {
		return nil, errors.New("sliver adapter: client is required")
	}
	return &Adapter{client: client, name: "sliver"}, nil
}

func (a *Adapter) Name() string { return a.name }

func (a *Adapter) Capabilities() []string {
	return []string{"sessions", "listeners", "command", "upload", "download", "portfwd", "pivot"}
}

func (a *Adapter) ListSessions(ctx context.Context) ([]c2.Session, error) {
	if a == nil || a.client == nil {
		return nil, errors.New("sliver adapter is not configured")
	}
	sessions, err := a.client.ListSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("sliver list sessions: %w", err)
	}
	return sessions, nil
}

func (a *Adapter) CreateListener(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	if a == nil || a.client == nil {
		return c2.Listener{}, errors.New("sliver adapter is not configured")
	}
	if strings.TrimSpace(spec.Name) == "" || strings.TrimSpace(spec.Protocol) == "" {
		return c2.Listener{}, errors.New("sliver listener requires name and protocol")
	}
	listener, err := a.client.CreateListener(ctx, spec)
	if err != nil {
		return c2.Listener{}, fmt.Errorf("sliver create listener: %w", err)
	}
	return listener, nil
}

func (a *Adapter) Task(ctx context.Context, task c2.Task) (c2.TaskResult, error) {
	if a == nil || a.client == nil {
		return c2.TaskResult{}, errors.New("sliver adapter is not configured")
	}
	if strings.TrimSpace(task.SessionID) == "" || strings.TrimSpace(task.Action) == "" {
		return c2.TaskResult{}, errors.New("sliver task requires session_id and action")
	}
	result, err := a.client.Execute(ctx, task.SessionID, task.Action, append([]string(nil), task.Args...), task.Timeout)
	if err != nil {
		return c2.TaskResult{}, fmt.Errorf("sliver task: %w", err)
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
