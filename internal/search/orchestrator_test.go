package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// stubProvider is a scripted Provider for orchestrator tests (no HTTP).
type stubProvider struct {
	name   string
	resp   *Response
	err    error
	called *bool
}

func (s *stubProvider) Name() string { return s.name }

func (s *stubProvider) Search(_ context.Context, _ Query) (*Response, error) {
	if s.called != nil {
		*s.called = true
	}
	return s.resp, s.err
}

func TestOrchestrator_ExaSuccessSkipsBrave(t *testing.T) {
	braveCalled := false
	o := &Orchestrator{
		providers: []Provider{
			&stubProvider{name: "exa", resp: &Response{Results: []Result{{Title: "t"}}}},
			&stubProvider{name: "brave", resp: &Response{}, called: &braveCalled},
		},
		notice: func(string, ...any) {},
	}
	resp, err := o.Search(context.Background(), Query{Terms: "x", Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "exa" {
		t.Errorf("provider = %q, want exa", resp.Provider)
	}
	if braveCalled {
		t.Error("brave should not be called when exa succeeds")
	}
}

func TestOrchestrator_FallbackToBrave(t *testing.T) {
	var notices strings.Builder
	o := &Orchestrator{
		providers: []Provider{
			&stubProvider{name: "exa", err: &QuotaError{Provider: "exa", Status: 429, Reason: "rate_limited"}},
			&stubProvider{name: "brave", resp: &Response{Results: []Result{{Title: "b"}}}},
		},
		notice: func(f string, a ...any) { fmt.Fprintf(&notices, f, a...) },
	}
	resp, err := o.Search(context.Background(), Query{Terms: "x", Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "brave" {
		t.Errorf("provider = %q, want brave", resp.Provider)
	}
	if !strings.Contains(notices.String(), "falling back to brave") {
		t.Errorf("notice = %q, want fallback message", notices.String())
	}
}

func TestOrchestrator_BadRequestNoFallback(t *testing.T) {
	braveCalled := false
	o := &Orchestrator{
		providers: []Provider{
			&stubProvider{name: "exa", err: &badRequestError{Provider: "exa", Status: 400}},
			&stubProvider{name: "brave", resp: &Response{}, called: &braveCalled},
		},
		notice: func(string, ...any) {},
	}
	if _, err := o.Search(context.Background(), Query{Terms: "x", Count: 1}); err == nil {
		t.Fatal("want error")
	}
	if braveCalled {
		t.Error("brave should not be called on a bad-request error")
	}
}

func TestOrchestrator_AllExhausted(t *testing.T) {
	o := &Orchestrator{
		providers: []Provider{
			&stubProvider{name: "exa", err: &QuotaError{Provider: "exa", Reason: "rate_limited"}},
			&stubProvider{name: "brave", err: &QuotaError{Provider: "brave", Reason: "rate_limited"}},
		},
		notice: func(string, ...any) {},
	}
	if _, err := o.Search(context.Background(), Query{Terms: "x", Count: 1}); err == nil {
		t.Fatal("want error when all providers are exhausted")
	}
}

func TestNewOrchestrator_NoKeys(t *testing.T) {
	_, err := NewOrchestrator(Options{Provider: "auto"})
	if !errors.Is(err, ErrNoProvider) {
		t.Fatalf("want ErrNoProvider, got %v", err)
	}
}

func TestNewOrchestrator_ForcedMissingKey(t *testing.T) {
	_, err := NewOrchestrator(Options{Provider: "exa"})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want ConfigError, got %v", err)
	}
}

func TestNewOrchestrator_AutoOrder(t *testing.T) {
	o, err := NewOrchestrator(Options{Provider: "auto", ExaKey: "a", BraveKey: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.providers) != 2 || o.providers[0].Name() != "exa" || o.providers[1].Name() != "brave" {
		t.Errorf("provider order wrong: got %d providers", len(o.providers))
	}
}

func TestNewOrchestrator_AutoExaMissingUsesBrave(t *testing.T) {
	o, err := NewOrchestrator(Options{Provider: "auto", BraveKey: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.providers) != 1 || o.providers[0].Name() != "brave" {
		t.Errorf("want brave as sole provider, got %d providers", len(o.providers))
	}
}
