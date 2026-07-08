package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Notice is a sink for human-facing diagnostics. Callers wire it to stderr so it
// never mixes with results on stdout.
type Notice func(format string, args ...any)

// Orchestrator tries providers in priority order, falling back per shouldFallback.
type Orchestrator struct {
	providers []Provider
	notice    Notice
}

// Options configures orchestrator construction from resolved settings.
type Options struct {
	ExaKey       string
	BraveKey     string
	Provider     string // "auto" (default), "exa", or "brave"
	Client       *http.Client
	Notice       Notice
	ExaBaseURL   string // empty = default endpoint
	BraveBaseURL string // empty = default endpoint
}

// NewOrchestrator builds an orchestrator. It returns a *ConfigError when a forced
// provider lacks its key, or ErrNoProvider when nothing is configured in auto mode.
func NewOrchestrator(opts Options) (*Orchestrator, error) {
	notice := opts.Notice
	if notice == nil {
		notice = func(string, ...any) {}
	}
	client := opts.Client
	if client == nil {
		client = http.DefaultClient
	}

	makeExa := func() *exaProvider {
		p := newExaProvider(client, opts.ExaKey)
		if opts.ExaBaseURL != "" {
			p.baseURL = opts.ExaBaseURL
		}
		return p
	}
	makeBrave := func() *braveProvider {
		p := newBraveProvider(client, opts.BraveKey)
		if opts.BraveBaseURL != "" {
			p.baseURL = opts.BraveBaseURL
		}
		return p
	}

	switch opts.Provider {
	case "exa":
		if opts.ExaKey == "" {
			return nil, &ConfigError{Msg: `provider "exa" selected but EXA_API_KEY is not set`}
		}
		return &Orchestrator{providers: []Provider{makeExa()}, notice: notice}, nil
	case "brave":
		if opts.BraveKey == "" {
			return nil, &ConfigError{Msg: `provider "brave" selected but BRAVE_API_KEY is not set`}
		}
		return &Orchestrator{providers: []Provider{makeBrave()}, notice: notice}, nil
	case "", "auto":
		var ps []Provider
		if opts.ExaKey != "" {
			ps = append(ps, makeExa())
		}
		if opts.BraveKey != "" {
			ps = append(ps, makeBrave())
		}
		if len(ps) == 0 {
			return nil, ErrNoProvider
		}
		return &Orchestrator{providers: ps, notice: notice}, nil
	default:
		return nil, &ConfigError{Msg: fmt.Sprintf("unknown provider %q (want auto, exa, or brave)", opts.Provider)}
	}
}

// Search runs the query against providers in order, applying the fallback policy.
// On success it sets Response.Provider to whichever backend served the results.
func (o *Orchestrator) Search(ctx context.Context, q Query) (*Response, error) {
	var attempted []error
	for i, p := range o.providers {
		resp, err := p.Search(ctx, q)
		if err == nil {
			resp.Provider = p.Name()
			return resp, nil
		}
		attempted = append(attempted, err)

		if !shouldFallback(err) {
			return nil, err // bad request, cancellation: no point trying another provider
		}
		if i+1 < len(o.providers) {
			next := o.providers[i+1]
			o.notice("notice: %s unavailable (%s); falling back to %s\n", p.Name(), fallbackReason(err), next.Name())
			continue
		}
		// Fallback-worthy error but no provider left.
		return nil, fmt.Errorf("all providers exhausted: %w", errors.Join(attempted...))
	}
	return nil, ErrNoProvider
}

func fallbackReason(err error) string {
	var qe *QuotaError
	if errors.As(err, &qe) {
		if qe.RetryAfter != "" {
			return fmt.Sprintf("%s, retry-after %s", qe.Reason, qe.RetryAfter)
		}
		return qe.Reason
	}
	return "transient error"
}
