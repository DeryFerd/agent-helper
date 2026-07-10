package search

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// hangingProvider blocks until its context ends, mimicking a connected-but-
// stalled upstream, and wraps the context error the way real providers do.
type hangingProvider struct{ name string }

func (h *hangingProvider) Name() string { return h.name }

func (h *hangingProvider) Search(ctx context.Context, _ Query) (*Response, error) {
	<-ctx.Done()
	return nil, fmt.Errorf("%s: request failed: %w", h.name, ctx.Err())
}

// TestOrchestrator_SoftDeadlineLeavesFallbackBudget verifies that a hanging
// primary provider is cut off before the shared deadline so the fallback
// still gets to run.
func TestOrchestrator_SoftDeadlineLeavesFallbackBudget(t *testing.T) {
	o := &Orchestrator{
		providers: []Provider{
			&hangingProvider{name: "exa"},
			&stubProvider{name: "brave", resp: &Response{Results: []Result{{Title: "b"}}}},
		},
		notice: func(string, ...any) {},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	start := time.Now()
	resp, err := o.Search(ctx, Query{Terms: "x", Count: 1})
	if err != nil {
		t.Fatalf("Search: %v (elapsed %v)", err, time.Since(start))
	}
	if resp.Provider != "brave" {
		t.Errorf("provider = %q, want brave", resp.Provider)
	}
	// The primary must have been cut off before the full 2s budget.
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("fallback only ran after the full budget elapsed (%v)", elapsed)
	}
}

// TestOrchestrator_CallerCancelStillFinal verifies the soft-deadline carve-out
// does not weaken the rule that the caller's own cancellation is final.
func TestOrchestrator_CallerCancelStillFinal(t *testing.T) {
	braveCalled := false
	o := &Orchestrator{
		providers: []Provider{
			&hangingProvider{name: "exa"},
			&stubProvider{name: "brave", resp: &Response{}, called: &braveCalled},
		},
		notice: func(string, ...any) {},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	if _, err := o.Search(ctx, Query{Terms: "x", Count: 1}); err == nil {
		t.Fatal("Search should fail when the caller cancels")
	}
	if braveCalled {
		t.Error("fallback ran after caller cancellation")
	}
}
