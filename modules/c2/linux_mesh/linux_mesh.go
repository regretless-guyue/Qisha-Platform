// Package linux_mesh adapts an emp3r0r-style Linux relay mesh to the Qisha C2
// backend API. The client supplied by the host owns all node identity,
// transport and encryption details.
package linux_mesh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/core/c2"
)

// Client is implemented by a host-provided Linux mesh client wrapper.
type Client interface {
	ListNodes(ctx context.Context) ([]c2.Session, error)
	CreateRelay(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error)
	Dispatch(ctx context.Context, nodeID, action string, args []string, timeout time.Duration) (c2.TaskResult, error)
	Close() error
}

type Adapter struct {
	client Client
	name   string
}

func New(client Client) (*Adapter, error) {
	if client == nil {
		return nil, errors.New("linux mesh adapter: client is required")
	}
	return &Adapter{client: client, name: "linux-mesh"}, nil
}

func (a *Adapter) Name() string { return a.name }

func (a *Adapter) Capabilities() []string {
	return []string{"sessions", "relays", "chain", "command", "linux"}
}

func (a *Adapter) ListSessions(ctx context.Context) ([]c2.Session, error) {
	if a == nil || a.client == nil {
		return nil, errors.New("linux mesh adapter is not configured")
	}
	nodes, err := a.client.ListNodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("linux mesh list nodes: %w", err)
	}
	return nodes, nil
}

func (a *Adapter) CreateListener(ctx context.Context, spec c2.ListenerSpec) (c2.Listener, error) {
	if a == nil || a.client == nil {
		return c2.Listener{}, errors.New("linux mesh adapter is not configured")
	}
	if strings.TrimSpace(spec.Name) == "" || strings.TrimSpace(spec.Protocol) == "" {
		return c2.Listener{}, errors.New("linux mesh relay requires name and protocol")
	}
	relay, err := a.client.CreateRelay(ctx, spec)
	if err != nil {
		return c2.Listener{}, fmt.Errorf("linux mesh create relay: %w", err)
	}
	return relay, nil
}

func (a *Adapter) Task(ctx context.Context, task c2.Task) (c2.TaskResult, error) {
	if a == nil || a.client == nil {
		return c2.TaskResult{}, errors.New("linux mesh adapter is not configured")
	}
	if strings.TrimSpace(task.SessionID) == "" || strings.TrimSpace(task.Action) == "" {
		return c2.TaskResult{}, errors.New("linux mesh task requires session_id and action")
	}
	result, err := a.client.Dispatch(ctx, task.SessionID, task.Action, append([]string(nil), task.Args...), task.Timeout)
	if err != nil {
		return c2.TaskResult{}, fmt.Errorf("linux mesh task: %w", err)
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
