package forgejo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/extsync"
)

func TestParseIssueKey(t *testing.T) {
	tests := []struct {
		key  string
		repo string
		n    int
		ok   bool
	}{
		{"octo/hello#12", "octo/hello", 12, true},
		{"octo/hello.go#1", "octo/hello.go", 1, true},
		{"octo/hello", "", 0, false},
		{"octo/hello#0", "", 0, false},
		{"octo/hello#x", "", 0, false},
		{"octo#1", "", 0, false},
		{"octo/../x#1", "", 0, false},
		{"octo/a b#1", "", 0, false},
	}
	for _, tt := range tests {
		repo, n, err := ParseIssueKey(tt.key)
		if (err == nil) != tt.ok || repo != tt.repo || n != tt.n {
			t.Errorf("ParseIssueKey(%q) = %q, %d, %v", tt.key, repo, n, err)
		}
	}
}

type fakeForgejo struct {
	requests []string
	bodies   []map[string]any
	handle   func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeForgejo) client(t *testing.T) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token tok" {
			t.Errorf("headers = %v", r.Header)
		}
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.bodies = append(f.bodies, b)
		w.Header().Set("Content-Type", "application/json")
		f.handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL + "/", Token: "tok", UserAgent: "test"}
}

// memReasons is a Reasons in memory.
type memReasons map[string]time.Time

func (m memReasons) NotPlanned(_ context.Context, key string) (time.Time, bool, error) {
	at, ok := m[key]
	return at, ok, nil
}

func (m memReasons) SetNotPlanned(_ context.Context, key string, at time.Time) error {
	m[key] = at
	return nil
}

func (m memReasons) ClearNotPlanned(_ context.Context, key string) error {
	delete(m, key)
	return nil
}

const issueJSON = `{"number":12,"html_url":"https://code.example.org/octo/hello/issues/12","title":"Crash","body":"Steps","state":"closed","closed_at":"2026-12-07T09:59:00Z","updated_at":"2026-12-07T10:00:00Z","pull_request":null}`

func TestClient_Issue(t *testing.T) {
	closedAt := time.Date(2026, 12, 7, 9, 59, 0, 0, time.UTC)
	tests := []struct {
		name       string
		reasons    memReasons
		notPlanned bool
	}{
		{"closed by someone", memReasons{}, false},
		{"closed by the app as not planned", memReasons{"octo/hello#12": closedAt}, true},
		{"closed again since", memReasons{"octo/hello#12": closedAt.Add(-time.Hour)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(issueJSON)) }}
			c := f.client(t)
			c.Reasons = tt.reasons
			is, err := c.Issue(context.Background(), "octo/hello#12")
			if err != nil {
				t.Fatal(err)
			}
			want := extsync.Issue{
				Key: "octo/hello#12", Container: "octo/hello", URL: "https://code.example.org/octo/hello/issues/12",
				State:     extsync.State{Title: "Crash", Body: "Steps", Closed: true, NotPlanned: tt.notPlanned},
				UpdatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
			}
			if *is != want {
				t.Errorf("issue = %+v, want %+v", *is, want)
			}
			if f.requests[0] != "GET /api/v1/repos/octo/hello/issues/12" {
				t.Errorf("request = %s", f.requests[0])
			}
		})
	}
}

func TestClient_PullRequestsAreNotIssues(t *testing.T) {
	f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":3,"title":"PR","state":"open","pull_request":{"merged":false}}`))
	}}
	if _, err := f.client(t).Issue(context.Background(), "octo/hello#3"); !errors.Is(err, extsync.ErrIssueNotFound) {
		t.Errorf("err = %v, want ErrIssueNotFound", err)
	}
}

func TestClient_UpdateIssueSendsTheStateAndRemembersNotPlanned(t *testing.T) {
	tests := []struct {
		state      extsync.State
		want       string
		remembered bool
	}{
		{extsync.State{Title: "a"}, "open", false},
		{extsync.State{Title: "a", Closed: true}, "closed", false},
		{extsync.State{Title: "a", Closed: true, NotPlanned: true}, "closed", true},
	}
	for _, tt := range tests {
		f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(issueJSON)) }}
		c := f.client(t)
		reasons := memReasons{"octo/hello#12": time.Unix(0, 0)}
		c.Reasons = reasons
		is, err := c.UpdateIssue(context.Background(), "octo/hello#12", tt.state)
		if err != nil {
			t.Fatal(err)
		}
		b := f.bodies[0]
		if f.requests[0] != "PATCH /api/v1/repos/octo/hello/issues/12" || b["state"] != tt.want || b["title"] != "a" {
			t.Errorf("%+v: sent %s %v", tt.state, f.requests[0], b)
		}
		if _, ok := reasons["octo/hello#12"]; ok != tt.remembered {
			t.Errorf("%+v: remembered = %v", tt.state, ok)
		}
		if is.NotPlanned != tt.remembered {
			t.Errorf("%+v: read back not planned = %v", tt.state, is.NotPlanned)
		}
	}
}

func TestClient_CreateIssue(t *testing.T) {
	f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(issueJSON)) }}
	c := f.client(t)
	c.Reasons = memReasons{}
	is, err := c.CreateIssue(context.Background(), "octo/hello", extsync.State{Title: "Done", Closed: true, NotPlanned: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || f.requests[0] != "POST /api/v1/repos/octo/hello/issues" || f.bodies[0]["closed"] != true {
		t.Errorf("requests = %v %v", f.requests, f.bodies)
	}
	if is.Key != "octo/hello#12" || !is.NotPlanned {
		t.Errorf("issue = %+v", is)
	}
}

func TestClient_AddComment(t *testing.T) {
	f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"id":4242}`)) }}
	id, err := f.client(t).AddComment(context.Background(), "octo/hello#12", "hi")
	if err != nil || id != "4242" {
		t.Fatalf("id, err = %q, %v", id, err)
	}
	if f.requests[0] != "POST /api/v1/repos/octo/hello/issues/12/comments" || f.bodies[0]["body"] != "hi" {
		t.Errorf("sent %s %v", f.requests[0], f.bodies[0])
	}
}

func TestClient_Errors(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		header    map[string]string
		notFound  bool
		temporary bool
		after     time.Duration
	}{
		{"not found", 404, nil, true, false, 0},
		{"server error", 502, nil, false, true, 0},
		{"too many requests", 429, map[string]string{"Retry-After": "30"}, false, true, 30 * time.Second},
		{"forbidden", 403, nil, false, false, 0},
		{"unauthorized", 401, nil, false, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"message":"nope"}`))
			}}
			_, err := f.client(t).Issue(context.Background(), "octo/hello#12")
			var temp *extsync.TemporaryError
			if errors.Is(err, extsync.ErrIssueNotFound) != tt.notFound || errors.As(err, &temp) != tt.temporary {
				t.Fatalf("err = %v", err)
			}
			if temp != nil && temp.RetryAfter != tt.after {
				t.Errorf("retry after %s, want %s", temp.RetryAfter, tt.after)
			}
			var fe *Error
			if !errors.As(err, &fe) || fe.Status != tt.status {
				t.Errorf("err = %v, want a *Error with status %d", err, tt.status)
			}
		})
	}
}

func TestIssueRepository_FollowsAMove(t *testing.T) {
	f := &fakeForgejo{handle: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":3,"repository":{"full_name":"octo/elsewhere"}}`))
	}}
	if got, err := f.client(t).IssueRepository(context.Background(), "octo/hello#12"); err != nil || got != "octo/elsewhere" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestPullRequest(t *testing.T) {
	f := &fakeForgejo{handle: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/octo/hello/pulls/34" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"number":34,"html_url":"https://forgejo.example/octo/hello/pulls/34","title":"Fix","body":null,"state":"closed","merged":true,
			"updated_at":"2026-12-07T10:00:00Z","head":{"ref":"fix"},"base":{"repo":{"full_name":"octo/hello"}}}`))
	}}
	c := f.client(t)
	pr, err := c.PullRequest(context.Background(), "octo/hello", 34)
	if err != nil || pr.State != "merged" || pr.Repository != "octo/hello" || pr.Number != 34 || pr.Branch != "fix" {
		t.Errorf("got %+v, %v", pr, err)
	}
	if _, err := c.PullRequest(context.Background(), "octo/hello", 35); !errors.Is(err, extsync.ErrIssueNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
}
