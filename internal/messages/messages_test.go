package messages

import (
	"testing"

	"github.com/meadowboard/sdk-go/extsync"
)

func TestMessages(t *testing.T) {
	m, err := New("xx") // unknown locales fall back to en
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ got, want string }{
		{m.CommentToTracker("Ada", "Looking {now}"), "**Ada** commented in Meadowboard:\n\nLooking {now}"},
		{m.CommentToTracker("", "Looking"), "Comment from Meadowboard:\n\nLooking"},
		{m.CommentFromTracker(extsync.Comment{Author: "grace", URL: "https://code.example.org/c/1", Body: "Same"}),
			"**@grace** [commented on Forgejo](https://code.example.org/c/1):\n\nSame"},
		{m.Rationale(&extsync.Issue{Key: "octo/hello#1", URL: "https://code.example.org/octo/hello/issues/1"}),
			"Changed on Forgejo in [octo/hello#1](https://code.example.org/octo/hello/issues/1)."},
		{m.Format("no.such.key", nil), "no.such.key"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
}

func TestFormat_RejectsWhatItCannotFormat(t *testing.T) {
	for _, msg := range []string{"{", "}", "{}", "{n, plural, one {#} other {#}}"} {
		if _, err := format(msg, nil, false); err == nil {
			t.Errorf("format(%q) succeeded", msg)
		}
	}
}
