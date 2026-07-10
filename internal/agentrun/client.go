// Package agentrun drives Exa's asynchronous Agent API (POST /agent/runs, then
// poll GET /agent/runs/{id}). Unlike the synchronous /search endpoint used by the
// search module, a run is created, then polled until it reaches a terminal state.
// This is the premium "Connect" path (data sources such as Fiber.ai) — Exa-only,
// with no fallback.
package agentrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/httpx"
)

// DefaultEndpoint is the Exa Agent API runs collection. The poll URL for a run is
// this endpoint + "/" + run id.
const DefaultEndpoint = "https://api.exa.ai/agent/runs"

const (
	defaultPollInterval = 2 * time.Second
	// maxPollInterval caps the growing poll/backoff interval. Agent runs take
	// minutes; polling a multi-minute run every 2s is ~30 requests/min for no
	// information, so the interval doubles per poll up to this cap (the cost
	// is at most maxPollInterval of completion-detection latency).
	maxPollInterval = 15 * time.Second
	// maxTransientRetries bounds how many times a single request (the create, or
	// one poll) is retried on transient failures before we give up, independent of
	// the overall deadline.
	maxTransientRetries = 5
)

// Terminal run states. Anything else ("queued", "running", …) means keep polling.
const (
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusCancelled = "cancelled"
)

// Notice is a sink for human-facing diagnostics (wired to stderr by the command)
// so progress notes never contaminate results on stdout.
type Notice func(format string, args ...any)

// Client calls the Exa Agent API.
type Client struct {
	httpClient *http.Client
	apiKey     string
	endpoint   string // POST target; the poll URL is endpoint + "/" + id
	pollEvery  time.Duration
	notice     Notice
}

// Options configures a Client.
type Options struct {
	APIKey    string
	Client    *http.Client
	Endpoint  string        // empty = DefaultEndpoint
	PollEvery time.Duration // <=0 = defaultPollInterval
	Notice    Notice
}

// NewClient builds a Client. It does not validate the key here; Run reports a
// ConfigError when the key is missing so the exit code is correct.
func NewClient(opts Options) *Client {
	c := &Client{
		httpClient: opts.Client,
		apiKey:     opts.APIKey,
		endpoint:   opts.Endpoint,
		pollEvery:  opts.PollEvery,
		notice:     opts.Notice,
	}
	if c.httpClient == nil {
		c.httpClient = http.DefaultClient
	}
	if c.endpoint == "" {
		c.endpoint = DefaultEndpoint
	}
	// Normalize away any trailing slash so the poll URL (endpoint + "/" + id) is
	// well-formed even when an EXA_AGENT_BASE_URL override ends in "/".
	c.endpoint = strings.TrimRight(c.endpoint, "/")
	if c.pollEvery <= 0 {
		c.pollEvery = defaultPollInterval
	}
	if c.notice == nil {
		c.notice = func(string, ...any) {}
	}
	return c
}

// Request is the normalized input for a run.
type Request struct {
	Query        string
	OutputSchema json.RawMessage // nil = omit (server default)
	DataSources  []string        // Connect providers, e.g. ["fiber"]; empty = omit
	Effort       string          // "" = omit
}

// runRequest is the JSON body POSTed to /agent/runs.
type runRequest struct {
	Query        string          `json:"query"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	DataSources  []dataSource    `json:"dataSources,omitempty"`
	Effort       string          `json:"effort,omitempty"`
}

type dataSource struct {
	Provider string `json:"provider"`
}

// Run is the AgentRun object returned by create and poll. Only the fields we act
// on or surface are modeled; unknown fields are ignored on decode.
type Run struct {
	ID          string          `json:"id"`
	Object      string          `json:"object,omitempty"`
	Status      string          `json:"status"`
	StopReason  string          `json:"stopReason,omitempty"`
	CreatedAt   string          `json:"createdAt,omitempty"`
	CompletedAt string          `json:"completedAt,omitempty"`
	Output      RunOutput       `json:"output"`
	Usage       RunUsage        `json:"usage"`
	CostDollars RunCost         `json:"costDollars"`
	Error       json.RawMessage `json:"error,omitempty"` // present on some failures
}

// RunOutput carries the model's answer: free text, the schema-validated JSON
// (nil when no outputSchema was sent), and grounding/citations (kept raw since we
// only pass it through in --json).
type RunOutput struct {
	Text       string          `json:"text"`
	Structured json.RawMessage `json:"structured"`
	Grounding  json.RawMessage `json:"grounding,omitempty"`
}

type RunUsage struct {
	AgentComputeUnits float64 `json:"agentComputeUnits"`
	Searches          int     `json:"searches"`
	Emails            int     `json:"emails"`
	PhoneNumbers      int     `json:"phoneNumbers"`
}

type RunCost struct {
	Total        float64 `json:"total"`
	AgentCompute float64 `json:"agentCompute"`
	Search       float64 `json:"search"`
	Emails       float64 `json:"emails"`
	PhoneNumbers float64 `json:"phoneNumbers"`
}

func (r *Run) isTerminal() bool {
	switch r.Status {
	case statusCompleted, statusFailed, statusCancelled:
		return true
	default:
		return false
	}
}

// Run creates a run and polls until it reaches a terminal state, the context
// deadline fires, or a single request exhausts its transient retries. It returns
// the completed Run, or an error (ConfigError for a missing key; a plain runtime
// error otherwise). A run that ends "failed"/"cancelled" is returned as an error.
func (c *Client) Run(ctx context.Context, req Request) (*Run, error) {
	if c.apiKey == "" {
		return nil, &clierr.ConfigError{Msg: "EXA_API_KEY is not set (required for exa_agent_run)"}
	}

	run, err := c.retry(ctx, "creating run", func() (*Run, error) {
		return c.createRun(ctx, req)
	})
	if err != nil {
		return nil, err
	}

	interval := c.pollEvery
	for !run.isTerminal() {
		if err := sleep(ctx, interval); err != nil {
			return nil, err // context canceled or deadline exceeded
		}
		interval = c.nextInterval(interval)
		id := run.ID
		run, err = c.retry(ctx, "polling run "+id, func() (*Run, error) {
			return c.getRun(ctx, id)
		})
		if err != nil {
			return nil, err
		}
	}
	return finish(run)
}

// nextInterval doubles a poll/backoff interval, capped at maxPollInterval (or
// at the configured base interval when that is larger).
func (c *Client) nextInterval(d time.Duration) time.Duration {
	max := maxPollInterval
	if c.pollEvery > max {
		max = c.pollEvery
	}
	if d *= 2; d > max {
		return max
	}
	return d
}

// retry runs op, retrying transient failures (rate limit, 5xx, timeout, network
// blip, truncated body) up to maxTransientRetries times with a doubling
// backoff that honors the server's Retry-After when it asks for longer — a
// constant delay against a rate-limiting endpoint burns the retry budget
// fastest exactly when the server asked for patience. Context end and
// non-transient errors are returned immediately. The give-up error is
// terminal — it does not report as transient — so callers never re-retry an
// exhausted request.
func (c *Client) retry(ctx context.Context, action string, op func() (*Run, error)) (*Run, error) {
	backoff := c.pollEvery
	for attempt := 1; ; attempt++ {
		run, err := op()
		if err == nil {
			return run, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err() // surface the bare context error for exit-code mapping
		}
		if !isTransient(err) {
			return nil, err
		}
		if attempt >= maxTransientRetries {
			return nil, fmt.Errorf("exa agent: %s failed after %d transient errors: %w", action, attempt, stripTransient(err))
		}
		delay := backoff
		if ra := retryAfterOf(err); ra > delay {
			delay = ra
		}
		backoff = c.nextInterval(backoff)
		c.notice("transient error %s (%v); retrying in %s", action, err, delay)
		if serr := sleep(ctx, delay); serr != nil {
			return nil, serr
		}
	}
}

// finish converts a terminal run into a result or an error.
func finish(run *Run) (*Run, error) {
	switch run.Status {
	case statusCompleted:
		return run, nil
	default: // failed | cancelled
		reason := strings.TrimSpace(run.StopReason)
		if reason == "" {
			// run.Error is raw JSON: ignore absent/"null"/"{}" so we never surface
			// a literal "null" as the failure reason.
			if e := strings.TrimSpace(string(run.Error)); e != "" && e != "null" && e != "{}" {
				reason = e
			}
		}
		if reason != "" {
			return nil, fmt.Errorf("exa agent: run %s %s: %s", run.ID, run.Status, reason)
		}
		return nil, fmt.Errorf("exa agent: run %s %s", run.ID, run.Status)
	}
}

func (c *Client) createRun(ctx context.Context, req Request) (*Run, error) {
	body := runRequest{
		Query:        req.Query,
		OutputSchema: req.OutputSchema,
		Effort:       req.Effort,
	}
	for _, p := range req.DataSources {
		body.DataSources = append(body.DataSources, dataSource{Provider: p})
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("exa agent: encoding request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("exa agent: building request: %w", err)
	}
	c.setHeaders(httpReq)
	return c.do(httpReq, "creating run")
}

func (c *Client) getRun(ctx context.Context, id string) (*Run, error) {
	// id comes from Exa's own response, but PathEscape it defensively so any
	// URL-significant character keeps the poll path well-formed.
	pollURL := c.endpoint + "/" + url.PathEscape(id)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
	if err != nil {
		return nil, fmt.Errorf("exa agent: building poll request: %w", err)
	}
	c.setHeaders(httpReq)
	return c.do(httpReq, "polling run")
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", c.apiKey)
}

// do executes the request, maps non-2xx to an error, and decodes the Run.
func (c *Client) do(req *http.Request, action string) (*Run, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// A network-level failure is transient — worth retrying while polling.
		// (Context cancellation also surfaces here; the poll loop checks ctx.Err
		// first, and errors.Is still unwraps to the context error for the create
		// path via the transientError's Unwrap.)
		return nil, &transientError{err: fmt.Errorf("exa agent: %s: %w", action, err)}
	}
	defer httpx.DrainClose(resp.Body)

	if err := statusError(action, resp); err != nil {
		return nil, err
	}

	var run Run
	if err := httpx.DecodeJSON(resp.Body, &run); err != nil {
		// httpx.DecodeJSON distinguishes three failure modes:
		//   - A raw-byte overflow (MaxResponseBytesError) is treated as
		//     transient, like a pre-body network error: the connection
		//     may have dropped mid-stream and the next attempt may
		//     succeed. Wrapping it as transientError lets the retry
		//     loop kick in.
		//   - A decoded overflow (MaxDecodedBytesError) means the
		//     upstream is hostile or broken in a way more requests
		//     will not fix. Surface it bare so it is non-retriable.
		//   - Any other error (truncated/malformed JSON, a
		//     body-decoding error from json.Unmarshal) is treated as
		//     transient: a truncated body looks the same as a
		//     mid-stream connection drop and the next attempt may
		//     succeed.
		var decErr *httpx.MaxDecodedBytesError
		if errors.As(err, &decErr) {
			return nil, fmt.Errorf("exa agent: decoding %s response: %w", action, err)
		}
		return nil, &transientError{err: fmt.Errorf("exa agent: decoding %s response: %w", action, err)}
	}
	return &run, nil
}
