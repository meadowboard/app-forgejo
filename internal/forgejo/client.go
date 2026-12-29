// Package forgejo is the Forgejo side of the app: a REST client that
// implements extsync.Tracker for Forgejo issues, the webhook receiver and a
// poller that catches up on missed deliveries.
package forgejo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/sdk-go/devlinks"
	"github.com/meadowboard/sdk-go/extsync"
)

// Client calls a Forgejo instance's REST API (/api/v1) with a token. It
// implements extsync.Tracker; issue keys look like "owner/repo#12" and
// containers like "owner/repo".
type Client struct {
	// BaseURL is the instance's URL, such as https://codeberg.org.
	BaseURL string
	// Token is an access token that may read and write the repositories'
	// issues.
	Token string
	// Reasons remembers which issues the app closed as not planned. Forgejo
	// has no close reason of its own, so without it every closed issue reads
	// as completed.
	Reasons Reasons
	// HTTPClient defaults to a client with a 30 second timeout.
	HTTPClient *http.Client
	// UserAgent identifies the app to Forgejo.
	UserAgent string
}

// Reasons remembers the issues the app closed as not planned, with the time
// Forgejo recorded for that close. An issue that was reopened or closed again
// since has another close time, so it reads as closed as completed.
type Reasons interface {
	// NotPlanned returns when the app closed the issue as not planned, or
	// false when it didn't.
	NotPlanned(ctx context.Context, issueKey string) (closedAt time.Time, ok bool, err error)
	// SetNotPlanned records that the app closed the issue as not planned at
	// closedAt.
	SetNotPlanned(ctx context.Context, issueKey string, closedAt time.Time) error
	// ClearNotPlanned forgets the issue.
	ClearNotPlanned(ctx context.Context, issueKey string) error
}

var _ extsync.Tracker = (*Client)(nil)

// IssueKey is the key of issue number n in owner/repo.
func IssueKey(repo string, n int) string { return repo + "#" + strconv.Itoa(n) }

// ParseIssueKey splits "owner/repo#12".
func ParseIssueKey(key string) (repo string, n int, err error) {
	repo, num, ok := strings.Cut(key, "#")
	if ok {
		n, err = strconv.Atoi(num)
	}
	if !ok || err != nil || n <= 0 || !ValidRepo(repo) {
		return "", 0, fmt.Errorf("forgejo: invalid issue key %q", key)
	}
	return repo, n, nil
}

// ValidRepo reports whether repo is "owner/name" with names Forgejo allows.
func ValidRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && validName(owner) && validName(name)
}

func validName(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 100 {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.'
	}) < 0
}

// issue is the part of Forgejo's issue resource the app uses.
type issue struct {
	Number      int        `json:"number"`
	HTMLURL     string     `json:"html_url"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	State       string     `json:"state"`
	ClosedAt    *time.Time `json:"closed_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	PullRequest *struct{}  `json:"pull_request"`
	User        *user      `json:"user"`
	Repository  struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

type user struct {
	Login string `json:"login"`
}

func (c *Client) toIssue(ctx context.Context, repo string, is *issue) (*extsync.Issue, error) {
	out := &extsync.Issue{
		Key:       IssueKey(repo, is.Number),
		Container: repo,
		URL:       is.HTMLURL,
		State: extsync.State{
			Title:  is.Title,
			Body:   is.Body,
			Closed: is.State == "closed",
		},
		UpdatedAt: is.UpdatedAt,
	}
	if out.Closed && is.ClosedAt != nil && c.Reasons != nil {
		at, ok, err := c.Reasons.NotPlanned(ctx, out.Key)
		if err != nil {
			return nil, err
		}
		out.NotPlanned = ok && sameTime(at, *is.ClosedAt)
	}
	return out, nil
}

// sameTime compares close times to the second, the precision Forgejo keeps.
func sameTime(a, b time.Time) bool {
	return a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

// remember records or forgets an issue's not-planned close after the app
// wrote state s to it.
func (c *Client) remember(ctx context.Context, key string, s extsync.State, is *issue) error {
	if c.Reasons == nil {
		return nil
	}
	if s.Closed && s.NotPlanned && is.State == "closed" && is.ClosedAt != nil {
		return c.Reasons.SetNotPlanned(ctx, key, *is.ClosedAt)
	}
	return c.Reasons.ClearNotPlanned(ctx, key)
}

// Issue reads an issue. Pull requests are reported as not found: only
// issues are synced.
func (c *Client) Issue(ctx context.Context, key string) (*extsync.Issue, error) {
	repo, n, err := ParseIssueKey(key)
	if err != nil {
		return nil, err
	}
	var is issue
	if err := c.do(ctx, http.MethodGet, repoPath(repo, "issues", strconv.Itoa(n)), nil, &is); err != nil {
		return nil, err
	}
	if is.PullRequest != nil {
		return nil, extsync.ErrIssueNotFound
	}
	return c.toIssue(ctx, repo, &is)
}

// IssueRepository returns the repository an issue is in now. It differs from
// the key's when the repository was renamed or moved.
func (c *Client) IssueRepository(ctx context.Context, key string) (string, error) {
	repo, n, err := ParseIssueKey(key)
	if err != nil {
		return "", err
	}
	var is issue
	if err := c.do(ctx, http.MethodGet, repoPath(repo, "issues", strconv.Itoa(n)), nil, &is); err != nil {
		return "", err
	}
	if !ValidRepo(is.Repository.FullName) {
		return "", fmt.Errorf("forgejo: issue %s has no repository", key)
	}
	return is.Repository.FullName, nil
}

// PullRequest reads a pull request. It returns extsync.ErrIssueNotFound when
// there is none.
func (c *Client) PullRequest(ctx context.Context, repo string, n int) (*devlinks.PullRequestEvent, error) {
	if !ValidRepo(repo) {
		return nil, fmt.Errorf("forgejo: invalid repository %q", repo)
	}
	var pr struct {
		Number    int       `json:"number"`
		HTMLURL   string    `json:"html_url"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		State     string    `json:"state"`
		Merged    bool      `json:"merged"`
		UpdatedAt time.Time `json:"updated_at"`
		Head      struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := c.do(ctx, http.MethodGet, repoPath(repo, "pulls", strconv.Itoa(n)), nil, &pr); err != nil {
		return nil, err
	}
	out := &devlinks.PullRequestEvent{
		Repository: pr.Base.Repo.FullName,
		Number:     pr.Number,
		URL:        pr.HTMLURL,
		Title:      pr.Title,
		Body:       pr.Body,
		Branch:     pr.Head.Ref,
		State:      pr.State,
		UpdatedAt:  pr.UpdatedAt,
	}
	if pr.Merged {
		out.State = "merged"
	}
	return out, nil
}

// CreateIssue creates an issue in repo, closed if s is closed.
func (c *Client) CreateIssue(ctx context.Context, repo string, s extsync.State) (*extsync.Issue, error) {
	if !ValidRepo(repo) {
		return nil, fmt.Errorf("forgejo: invalid repository %q", repo)
	}
	req := struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Closed bool   `json:"closed"`
	}{s.Title, s.Body, s.Closed}
	var is issue
	if err := c.do(ctx, http.MethodPost, repoPath(repo, "issues"), req, &is); err != nil {
		return nil, err
	}
	key := IssueKey(repo, is.Number)
	if err := c.remember(ctx, key, s, &is); err != nil {
		return nil, err
	}
	return c.toIssue(ctx, repo, &is)
}

// UpdateIssue sets an issue's title, body and state.
func (c *Client) UpdateIssue(ctx context.Context, key string, s extsync.State) (*extsync.Issue, error) {
	repo, n, err := ParseIssueKey(key)
	if err != nil {
		return nil, err
	}
	state := "open"
	if s.Closed {
		state = "closed"
	}
	req := struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		State string `json:"state"`
	}{s.Title, s.Body, state}
	var is issue
	if err := c.do(ctx, http.MethodPatch, repoPath(repo, "issues", strconv.Itoa(n)), req, &is); err != nil {
		return nil, err
	}
	if err := c.remember(ctx, key, s, &is); err != nil {
		return nil, err
	}
	return c.toIssue(ctx, repo, &is)
}

// AddComment comments on an issue and returns the comment's id.
func (c *Client) AddComment(ctx context.Context, key, body string) (string, error) {
	repo, n, err := ParseIssueKey(key)
	if err != nil {
		return "", err
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, repoPath(repo, "issues", strconv.Itoa(n), "comments"), map[string]string{"body": body}, &out); err != nil {
		return "", err
	}
	return strconv.FormatInt(out.ID, 10), nil
}

// Login returns the login of the token's user, so the app can recognise its
// own writes in webhooks.
func (c *Client) Login(ctx context.Context) (string, error) {
	var u user
	if err := c.do(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// pageSize is the page size of list requests. Forgejo caps it at its
// MAX_RESPONSE_ITEMS setting, 50 by default.
const pageSize = 50

// UpdatedIssues returns the keys of the issues in repo updated at or after
// since, without pull requests. It reads at most maxPages pages.
func (c *Client) UpdatedIssues(ctx context.Context, repo string, since time.Time, maxPages int) ([]string, error) {
	if !ValidRepo(repo) {
		return nil, fmt.Errorf("forgejo: invalid repository %q", repo)
	}
	var keys []string
	for page := 1; page <= maxPages; page++ {
		q := url.Values{
			"state": {"all"},
			"type":  {"issues"},
			"since": {since.UTC().Format(time.RFC3339)},
			"limit": {strconv.Itoa(pageSize)},
			"page":  {strconv.Itoa(page)},
		}
		var issues []issue
		if err := c.do(ctx, http.MethodGet, repoPath(repo, "issues")+"?"+q.Encode(), nil, &issues); err != nil {
			return nil, err
		}
		for _, is := range issues {
			if is.PullRequest == nil {
				keys = append(keys, IssueKey(repo, is.Number))
			}
		}
		if len(issues) < pageSize {
			break
		}
	}
	return keys, nil
}

func repoPath(repo string, parts ...string) string {
	owner, name, _ := strings.Cut(repo, "/")
	p := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
	for _, part := range parts {
		p += "/" + url.PathEscape(part)
	}
	return p
}

// Error is an error response from Forgejo.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("forgejo: %d %s", e.Status, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	if c.BaseURL == "" {
		return fmt.Errorf("forgejo: no instance URL")
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.BaseURL, "/")+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "token "+c.Token)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return extsync.Temporary(err, 0)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return extsync.Temporary(err, 0)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if out == nil {
			return nil
		}
		return json.Unmarshal(data, out)
	}
	var msg struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &msg)
	e := &Error{Status: res.StatusCode, Message: msg.Message}
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return fmt.Errorf("%w: %w", extsync.ErrIssueNotFound, e)
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return extsync.Temporary(e, retryAfter(res))
	}
	return e
}

func retryAfter(res *http.Response) time.Duration {
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return 0
}
