package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeForgejo is the part of a Forgejo instance's REST API (/api/v1) the
// app uses, for one repository, kept in memory. It answers like Forgejo:
// token authentication, a string body, closed_at set while an issue is
// closed, and no close reason.
type fakeForgejo struct {
	URL   string
	repo  string
	login string
	token string

	mu       sync.Mutex
	issues   map[int]*fakeIssue
	next     int
	comments []fakeComment
}

type fakeIssue struct {
	Number      int        `json:"number"`
	HTMLURL     string     `json:"html_url"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	State       string     `json:"state"`
	ClosedAt    *time.Time `json:"closed_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	PullRequest *struct{}  `json:"pull_request"`
	User        fakeUser   `json:"user"`
	Repository  fakeRepo   `json:"repository"`
}

type fakeRepo struct {
	FullName string `json:"full_name"`
}

type fakeUser struct {
	Login string `json:"login"`
}

type fakeComment struct {
	ID      int64    `json:"id"`
	Issue   int      `json:"-"`
	Body    string   `json:"body"`
	HTMLURL string   `json:"html_url"`
	User    fakeUser `json:"user"`
}

func startFakeForgejo(t *testing.T, repo, login, token string) *fakeForgejo {
	t.Helper()
	f := &fakeForgejo{repo: repo, login: login, token: token, issues: map[int]*fakeIssue{}, next: 1}
	mux := http.NewServeMux()
	prefix := "/api/v1/repos/" + repo + "/issues"
	mux.HandleFunc("GET /api/v1/user", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, fakeUser{Login: login})
	})
	mux.HandleFunc("GET "+prefix, func(w http.ResponseWriter, r *http.Request) {
		since, _ := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []*fakeIssue{}
		if page <= 1 {
			for n := 1; n < f.next; n++ {
				if is := f.issues[n]; is != nil && !is.UpdatedAt.Before(since) {
					out = append(out, is)
				}
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST "+prefix, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title  string `json:"title"`
			Body   string `json:"body"`
			Closed bool   `json:"closed"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "title is required"})
			return
		}
		is := f.Open(in.Title, in.Body, login)
		if in.Closed {
			is, _ = f.Edit(strconv.Itoa(is.Number), func(is *fakeIssue) { setState(is, "closed") })
		}
		writeJSON(w, http.StatusCreated, is)
	})
	mux.HandleFunc("GET "+prefix+"/{n}", func(w http.ResponseWriter, r *http.Request) {
		is, ok := f.Issue(r.PathValue("n"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "issue does not exist"})
			return
		}
		writeJSON(w, http.StatusOK, is)
	})
	mux.HandleFunc("PATCH "+prefix+"/{n}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title *string `json:"title"`
			Body  *string `json:"body"`
			State *string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON"})
			return
		}
		is, ok := f.Edit(r.PathValue("n"), func(is *fakeIssue) {
			if in.Title != nil {
				is.Title = *in.Title
			}
			if in.Body != nil {
				is.Body = *in.Body
			}
			if in.State != nil {
				setState(is, *in.State)
			}
		})
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "issue does not exist"})
			return
		}
		writeJSON(w, http.StatusCreated, is)
	})
	mux.HandleFunc("POST "+prefix+"/{n}/comments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Body == "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "body is required"})
			return
		}
		n, _ := strconv.Atoi(r.PathValue("n"))
		if _, ok := f.Issue(r.PathValue("n")); !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "issue does not exist"})
			return
		}
		writeJSON(w, http.StatusCreated, f.Comment(n, in.Body, login))
	})
	mux.HandleFunc("GET /api/v1/repos/"+repo+"/pulls/77", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"number": 77, "html_url": "https://forgejo.example/" + repo + "/pulls/77", "title": "Keep the session alive",
			"state": "open", "merged": false, "updated_at": time.Now().UTC(),
			"head": map[string]any{"ref": "session"}, "base": map[string]any{"repo": map[string]any{"full_name": repo}},
		})
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token "+token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "token is required"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// setState opens or closes an issue. Forgejo keeps closed_at only while an
// issue is closed and sets it again on every close.
func setState(is *fakeIssue, state string) {
	if state == is.State {
		return
	}
	is.State = state
	if state == "closed" {
		now := time.Now().UTC().Truncate(time.Second)
		is.ClosedAt = &now
	} else {
		is.ClosedAt = nil
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeForgejo) issueURL(n int) string {
	return fmt.Sprintf("https://forgejo.example/%s/issues/%d", f.repo, n)
}

// Open opens an issue, as login.
func (f *fakeForgejo) Open(title, body, login string) fakeIssue {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.next
	f.next++
	is := &fakeIssue{
		Number: n, HTMLURL: f.issueURL(n), Title: title, Body: body, State: "open",
		UpdatedAt: time.Now().UTC(), User: fakeUser{Login: login},
		Repository: fakeRepo{FullName: f.repo},
	}
	f.issues[n] = is
	return *is
}

// Issue returns a copy of issue n.
func (f *fakeForgejo) Issue(n string) (fakeIssue, bool) {
	num, err := strconv.Atoi(n)
	if err != nil {
		return fakeIssue{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	is := f.issues[num]
	if is == nil {
		return fakeIssue{}, false
	}
	return *is, true
}

// Edit changes issue n.
func (f *fakeForgejo) Edit(n string, change func(*fakeIssue)) (fakeIssue, bool) {
	num, err := strconv.Atoi(n)
	if err != nil {
		return fakeIssue{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	is := f.issues[num]
	if is == nil {
		return fakeIssue{}, false
	}
	change(is)
	is.UpdatedAt = time.Now().UTC()
	return *is, true
}

// Comment adds a comment to issue n, as login.
func (f *fakeForgejo) Comment(n int, body, login string) fakeComment {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := int64(1000 + len(f.comments))
	c := fakeComment{
		ID: id, Issue: n, Body: body, User: fakeUser{Login: login},
		HTMLURL: fmt.Sprintf("%s#issuecomment-%d", f.issueURL(n), id),
	}
	f.comments = append(f.comments, c)
	return c
}

// Comments returns the comments on issue n that contain text.
func (f *fakeForgejo) Comments(n int, text string) []fakeComment {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeComment
	for _, c := range f.comments {
		if c.Issue == n && strings.Contains(c.Body, text) {
			out = append(out, c)
		}
	}
	return out
}

// Count returns how many issues there are.
func (f *fakeForgejo) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.issues)
}

// HasTitle reports whether an issue has the title.
func (f *fakeForgejo) HasTitle(title string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, is := range f.issues {
		if is.Title == title {
			return true
		}
	}
	return false
}
