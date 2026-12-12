package harness

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ApprovalBroker coordinates Human-in-the-Loop (HITL) approval prompts between
// a paused agent SSE turn and the REST POST /api/ag-ui/approve endpoint.
type ApprovalBroker struct {
	mu      sync.Mutex
	pending map[string]chan bool
}

func NewApprovalBroker() *ApprovalBroker {
	return &ApprovalBroker{
		pending: make(map[string]chan bool),
	}
}

// Wait registers an approval ID and blocks until the user resolves it, ctx cancels, or timeout expires.
func (b *ApprovalBroker) Wait(ctx context.Context, id string, timeout time.Duration) (bool, error) {
	ch := make(chan bool, 1)
	b.mu.Lock()
	b.pending[id] = ch
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case approved := <-ch:
		return approved, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-timer.C:
		return false, fmt.Errorf("approval timed out after %s", timeout)
	}
}

// Resolve delivers a user's Approve/Deny decision to a waiting agent turn.
func (b *ApprovalBroker) Resolve(id string, approved bool) bool {
	b.mu.Lock()
	ch, ok := b.pending[id]
	b.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- approved:
		return true
	default:
		return false
	}
}
