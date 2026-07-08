package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bepitulaz/agent-helper/internal/clierr"
)

// newTestClient points a Client at a test server with a fast poll interval so
// polling tests stay quick.
func newTestClient(srv *httptest.Server) *Client {
	return NewClient(Options{
		APIKey:    "secret",
		Client:    srv.Client(),
		Endpoint:  srv.URL,
		PollEvery: time.Millisecond,
	})
}

func TestRun_CreatesThenPollsToCompletion(t *testing.T) {
	var gotBody runRequest
	var polls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			if got := r.Header.Get("x-api-key"); got != "secret" {
				t.Errorf("x-api-key = %q, want secret", got)
			}
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				// This runs on the server goroutine — use Errorf, not Fatalf.
				t.Errorf("decode create body: %v", err)
				return
			}
			_, _ = w.Write([]byte(`{"id":"run_1","status":"running"}`))
		case http.MethodGet:
			if !strings.HasSuffix(r.URL.Path, "/run_1") {
				t.Errorf("poll path = %q, want .../run_1", r.URL.Path)
			}
			// First poll still running, second completes.
			if atomic.AddInt32(&polls, 1) < 2 {
				_, _ = w.Write([]byte(`{"id":"run_1","status":"running"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"run_1","status":"completed","output":{"structured":{"companies":["Acme"]}},"costDollars":{"total":0.05}}`))
		}
	}))
	defer srv.Close()

	c := newTestClient(srv)
	run, err := c.Run(context.Background(), Request{
		Query:        "find AI infra companies",
		OutputSchema: json.RawMessage(`{"type":"object"}`),
		DataSources:  []string{"fiber"},
		Effort:       "high",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Request body carries query, schema, dataSources, and effort.
	if gotBody.Query != "find AI infra companies" {
		t.Errorf("query = %q", gotBody.Query)
	}
	if len(gotBody.DataSources) != 1 || gotBody.DataSources[0].Provider != "fiber" {
		t.Errorf("dataSources = %+v, want [{fiber}]", gotBody.DataSources)
	}
	if gotBody.Effort != "high" {
		t.Errorf("effort = %q, want high", gotBody.Effort)
	}
	if string(gotBody.OutputSchema) != `{"type":"object"}` {
		t.Errorf("outputSchema = %s", gotBody.OutputSchema)
	}

	if run.Status != statusCompleted {
		t.Errorf("status = %q, want completed", run.Status)
	}
	if run.CostDollars.Total != 0.05 {
		t.Errorf("cost = %v, want 0.05", run.CostDollars.Total)
	}
	if atomic.LoadInt32(&polls) < 2 {
		t.Errorf("polls = %d, want >= 2", polls)
	}
}

func TestRun_CompletesOnCreate(t *testing.T) {
	// A run that is already terminal in the create response needs no polling.
	var polled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			polled = true
		}
		_, _ = w.Write([]byte(`{"id":"run_x","status":"completed","output":{"text":"hi"}}`))
	}))
	defer srv.Close()

	run, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if polled {
		t.Error("polled a run that was already completed on create")
	}
	if run.Output.Text != "hi" {
		t.Errorf("text = %q", run.Output.Text)
	}
}

func TestRun_FailedRunIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"run_f","status":"failed","stopReason":"data_source_error"}`))
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err == nil {
		t.Fatal("want error for failed run")
	}
	if !strings.Contains(err.Error(), "data_source_error") {
		t.Errorf("error = %v, want it to include the stop reason", err)
	}
}

func TestRun_EndpointTrailingSlashDoesNotDoubleSlash(t *testing.T) {
	var gotPollPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gotPollPath = r.URL.Path
			_, _ = w.Write([]byte(`{"id":"run_1","status":"completed"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"run_1","status":"running"}`))
	}))
	defer srv.Close()

	// An override that ends in "/" must still yield a single-slash poll path.
	c := NewClient(Options{APIKey: "secret", Client: srv.Client(), Endpoint: srv.URL + "/", PollEvery: time.Millisecond})
	if _, err := c.Run(context.Background(), Request{Query: "q"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotPollPath != "/run_1" {
		t.Errorf("poll path = %q, want /run_1 (no double slash)", gotPollPath)
	}
}

func TestRun_FailedRunWithNullErrorOmitsLiteralNull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Failed run, empty stopReason, error:null — must not surface "null".
		_, _ = w.Write([]byte(`{"id":"run_n","status":"failed","error":null}`))
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err == nil {
		t.Fatal("want error for failed run")
	}
	if strings.Contains(err.Error(), "null") {
		t.Errorf("error surfaced literal null: %v", err)
	}
	if !strings.Contains(err.Error(), "failed") {
		t.Errorf("error should name the failed status: %v", err)
	}
}

func TestRun_ErrorMessageIncludesServerBodyDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"invalid outputSchema: missing type"}`))
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err == nil {
		t.Fatal("want error for 422")
	}
	if !strings.Contains(err.Error(), "invalid outputSchema") {
		t.Errorf("error dropped server detail: %v", err)
	}
	if !strings.Contains(err.Error(), "422") {
		t.Errorf("error missing status code: %v", err)
	}
}

func TestRun_MissingKeyIsConfigError(t *testing.T) {
	c := NewClient(Options{APIKey: ""})
	_, err := c.Run(context.Background(), Request{Query: "q"})
	var ce *clierr.ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want ConfigError, got %v", err)
	}
}

func TestRun_UnauthorizedIsFatal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err == nil || isTransient(err) {
		t.Fatalf("401 should be a fatal error, got %v", err)
	}
}

func TestRun_RetriesTransientPollErrors(t *testing.T) {
	var polls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"run_r","status":"running"}`))
			return
		}
		// First poll 503 (transient), then completes.
		if atomic.AddInt32(&polls, 1) < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"id":"run_r","status":"completed"}`))
	}))
	defer srv.Close()

	run, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err != nil {
		t.Fatalf("Run: %v, want transient poll error retried", err)
	}
	if run.Status != statusCompleted {
		t.Errorf("status = %q, want completed", run.Status)
	}
}

func TestRun_RetriesTransientCreate(t *testing.T) {
	var posts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// First create 503 (transient), then succeeds — create must retry too.
		if atomic.AddInt32(&posts, 1) < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"id":"run_c","status":"completed"}`))
	}))
	defer srv.Close()

	run, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err != nil {
		t.Fatalf("Run: %v, want transient create retried", err)
	}
	if run.Status != statusCompleted {
		t.Errorf("status = %q, want completed", run.Status)
	}
	if atomic.LoadInt32(&posts) < 2 {
		t.Errorf("posts = %d, want >= 2 (create retried)", posts)
	}
}

func TestRun_RetriesTruncatedPollBody(t *testing.T) {
	var polls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"run_t","status":"running"}`))
			return
		}
		// First poll returns a 200 with a truncated body (decode error), then completes.
		if atomic.AddInt32(&polls, 1) < 2 {
			_, _ = w.Write([]byte(`{"id":"run_t","stat`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"run_t","status":"completed"}`))
	}))
	defer srv.Close()

	run, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err != nil {
		t.Fatalf("Run: %v, want truncated poll body retried", err)
	}
	if run.Status != statusCompleted {
		t.Errorf("status = %q, want completed", run.Status)
	}
}

func TestRun_RetriesRequestTimeoutStatus(t *testing.T) {
	var polls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"run_408","status":"running"}`))
			return
		}
		// 408 Request Timeout is transient and must be retried, not fatal.
		if atomic.AddInt32(&polls, 1) < 2 {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		_, _ = w.Write([]byte(`{"id":"run_408","status":"completed"}`))
	}))
	defer srv.Close()

	if _, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"}); err != nil {
		t.Fatalf("Run: %v, want 408 retried", err)
	}
}

func TestRun_GiveUpErrorIsTerminal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"run_g","status":"running"}`))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable) // never recovers
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err == nil {
		t.Fatal("want give-up error after exhausting retries")
	}
	// The exhausted-retries error must be terminal so no higher layer re-retries it.
	if isTransient(err) {
		t.Errorf("give-up error still reports transient: %v", err)
	}
	if !strings.Contains(err.Error(), "after 5 transient errors") {
		t.Errorf("error = %v, want give-up message naming the retry count", err)
	}
}

func TestRun_ContextCanceledDuringPoll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Never completes: always "running" so the loop keeps polling.
		_, _ = w.Write([]byte(`{"id":"run_c","status":"running"}`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	c := NewClient(Options{APIKey: "secret", Client: srv.Client(), Endpoint: srv.URL, PollEvery: 20 * time.Millisecond})
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()

	_, err := c.Run(ctx, Request{Query: "q"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestRun_OmitsDataSourcesWhenEmpty(t *testing.T) {
	var gotBody runRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
		}
		_, _ = w.Write([]byte(`{"id":"run_e","status":"completed"}`))
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Run(context.Background(), Request{Query: "q"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotBody.DataSources != nil {
		t.Errorf("dataSources = %+v, want omitted when none requested", gotBody.DataSources)
	}
}
