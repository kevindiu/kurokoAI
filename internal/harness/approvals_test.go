package harness

import (
	"context"
	"testing"
	"time"
)

func TestApprovalBroker_ResolveAndDeny(t *testing.T) {
	b := NewApprovalBroker()

	// Approve case
	go func() {
		time.Sleep(20 * time.Millisecond)
		b.Resolve("req-1", true)
	}()
	ok, err := b.Wait(context.Background(), "req-1", time.Second)
	if err != nil || !ok {
		t.Fatalf("expected approval=true, got ok=%v err=%v", ok, err)
	}

	// Deny case
	go func() {
		time.Sleep(20 * time.Millisecond)
		b.Resolve("req-2", false)
	}()
	ok, err = b.Wait(context.Background(), "req-2", time.Second)
	if err != nil || ok {
		t.Fatalf("expected approval=false, got ok=%v err=%v", ok, err)
	}
}
