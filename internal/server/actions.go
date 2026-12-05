package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/headscale"
)

// Actions change state on headscale. Every page posts to its own URL with an
// "op" field: on success the handler redirects (303) to the page with a
// "done" code, on failure it renders the page again with the error (200, so
// htmx swaps it). htmx then records only real page URLs in the history.

// notices are the texts for "done" codes. Only fixed texts are shown, never
// anything taken from the URL.
var notices = map[string]string{
	"renamed":                "Machine renamed.",
	"tags":                   "Tags saved.",
	"routes":                 "Routes saved.",
	"expired":                "The machine's key has expired: the device must log in again.",
	"expiry":                 "Key expiry set.",
	"never":                  "The machine's key no longer expires.",
	"deleted":                "Machine deleted.",
	"registered":             "Device registered.",
	"user-created":           "User created.",
	"user-renamed":           "User renamed.",
	"user-deleted":           "User deleted.",
	"key-expired":            "Pre-auth key expired.",
	"key-deleted":            "Pre-auth key deleted.",
	"policy-saved":           "Policy saved. headscale applies it to all machines at once.",
	"policy-saved-nohistory": "Policy saved, but it could not be added to the local history (see the log).",
	"nothing":                "Nothing changed.",
	"draft":                  "Change added. It is not saved yet: review and save the policy when you are done.",
	"draft-undone":           "Your changes now match the saved policy: there is nothing left to save.",
	"draft-discarded":        "Your unsaved policy changes were discarded.",
	"missing-node":           "This machine no longer exists.",
	"missing-user":           "This user no longer exists.",
}

func noticeFrom(r *http.Request) string { return notices[r.URL.Query().Get("done")] }

// redirectDone sends the browser to path with a "done" notice.
func redirectDone(w http.ResponseWriter, r *http.Request, path, done string) {
	u := url.URL{Path: path, RawQuery: url.Values{"done": {done}}.Encode()}
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// client returns the headscale client in use, or nil before setup.
func (s *Server) client() *headscale.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hsClient
}

// needClient returns the client, or redirects to setup and returns nil.
func (s *Server) needClient(w http.ResponseWriter, r *http.Request) *headscale.Client {
	c := s.client()
	if c == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
	}
	return c
}

// actionCtx bounds one action, including the poll that follows it.
func actionCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 30*time.Second)
}

// refreshed polls at once, so the page the browser is sent to next shows
// the change.
func (s *Server) refreshed(ctx context.Context) { s.poller.Poll(ctx) }

func readForm(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_ = r.ParseForm()
}

// explanations turn headscale's messages (measured on 0.29.8) into advice.
var explanations = []struct{ match, text string }{
	{"user not empty", "This user still owns machines. Delete those machines first."},
	{"node not found in registration cache", "headscale has no pending registration with this ID. An ID is valid for a few minutes only: run tailscale up on the device again and use the new link."},
	{"invalid or not permitted", "headscale refused these tags. A tag must have an owner in the policy's tagOwners before machines can use it."},
	{"cannot remove all tags", "A tagged machine must keep at least one tag: it no longer belongs to a user."},
	{"UNIQUE constraint failed: users.name", "A user with this name already exists."},
	{"not a valid DNS label", "headscale refused the name: use letters, digits and hyphens only (at most 63), starting and ending with a letter or digit."},
	{"user not found", "This user does not exist (any more)."},
	{"node not found", "This machine does not exist (any more)."},
	{"no longer exists in NodeStore", "This machine does not exist (any more)."},
	{"tag must start with", "Tags must start with tag:, for example tag:server."},
}

// explain turns an action's error into a sentence for the page.
func explain(err error) string {
	var se *headscale.StatusError
	if errors.As(err, &se) {
		for _, e := range explanations {
			if strings.Contains(se.Message, e.match) {
				return e.text
			}
		}
		if se.Message != "" {
			return "headscale refused: " + se.Message
		}
	}
	return err.Error()
}

var dnsLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// checkUserName refuses names that cannot travel in an API path.
func checkUserName(name string) string {
	switch {
	case name == "":
		return "Enter a name."
	case len(name) > 100:
		return "The name is too long (at most 100 characters)."
	case strings.ContainsAny(name, "/?#%\\"):
		return "The name must not contain / ? # % or \\."
	}
	for _, r := range name {
		if r < ' ' || r == 0x7f {
			return "The name must not contain control characters."
		}
	}
	return ""
}

// parseTags reads tags separated by spaces or commas and adds a missing
// "tag:" prefix.
func parseTags(in string) ([]string, string) {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(in, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		if !strings.HasPrefix(f, "tag:") {
			f = "tag:" + f
		}
		name := strings.TrimPrefix(f, "tag:")
		if !dnsLabelLoose.MatchString(name) {
			return nil, "\"" + f + "\" is not a valid tag: use letters, digits and hyphens after tag:."
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out, ""
}

var dnsLabelLoose = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)
