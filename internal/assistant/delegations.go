package assistant

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/idelchi/aura/internal/session"
)

// A child works on a private copy while other Task calls run in parallel.
// Only completed snapshots are visible to the parent's session store.
type delegations struct {
	mu    sync.Mutex
	saved map[string]session.Delegation
	busy  map[string]bool
}

func (d *delegations) checkout(name string) (session.Delegation, error) {
	if err := session.ValidateID(name); err != nil {
		return session.Delegation{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy[name] {
		return session.Delegation{}, fmt.Errorf("subagent session %q is already running", name)
	}
	if d.busy == nil {
		d.busy = make(map[string]bool)
	}
	d.busy[name] = true
	child := d.saved[name]
	child.Todos.Items = slices.Clone(child.Todos.Items)
	child.LoadedTools = maps.Clone(child.LoadedTools)
	return child, nil
}

func (d *delegations) release(name string, child session.Delegation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.busy, name)
	if child.Agent != "" {
		if d.saved == nil {
			d.saved = make(map[string]session.Delegation)
		}
		d.saved[name] = child
	}
}

func (d *delegations) snapshot() map[string]session.Delegation {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.saved)
}

func (d *delegations) restore(saved map[string]session.Delegation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.saved = maps.Clone(saved)
}
