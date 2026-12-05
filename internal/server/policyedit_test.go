package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const familyPolicy = `{
  "groups": {
    "group:admins": ["anna@"], // the boss
  },
  "tagOwners": {"tag:server": ["group:admins"]},
  "acls": [
    // admins everywhere
    {"action": "accept", "src": ["group:admins"], "dst": ["*:*"]},
  ],
}
`

var revField = regexp.MustCompile(`name="rev" value="([^"]*)"`)

func rev(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := revField.FindStringSubmatch(w.Body.String())
	if m == nil {
		t.Fatalf("no rev field in\n%.1500s", w.Body)
	}
	return m[1]
}

func (e *testEnv) draftText() string { return e.s.DraftText() }

func TestPolicyTabsEditReviewSave(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	checkRedirect(t, "before setup", e.get(c, "/policy/rules"), "/setup")
	e.connect(c)
	e.hs.setPolicy(familyPolicy)

	w := e.get(c, "/policy/rules")
	checkPage(t, "rules", w, http.StatusOK, `href="/policy/groups"`, `class="active" aria-current="page">Rules`, "admins everywhere",
		`<span class="entry entry-group">group:admins</span>`, `<span class="entry entry-any">*<span class="entry-ports">:*</span></span>`, `value="up" disabled`)
	checkPage(t, "unknown tab", e.get(c, "/policy/nope"), http.StatusNotFound)

	// A new group, with a suggestion list of the server's users.
	w = e.get(c, "/policy/groups?edit=new")
	checkPage(t, "new group form", w, http.StatusOK, "New group", `data-value="anna@"`, `data-value="bob@"`, "the boss")
	r := rev(t, w)
	w = e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "name": {"kids"}, "list": {"bob@\r\n\r\nanna@\r\nbob@"}})
	checkRedirect(t, "add group", w, "/policy/groups?done=draft")
	if d := e.draftText(); !strings.Contains(d, `    "group:admins": ["anna@"], // the boss
    "group:kids": ["bob@", "anna@"],
`) {
		t.Fatalf("draft:\n%s", d)
	}
	if e.hs.policy().puts != 0 {
		t.Fatal("a structured change was saved without review")
	}
	w = e.get(c, "/policy/groups?done=draft")
	checkPage(t, "after add", w, http.StatusOK, "Change added.", "1 unsaved change", "Added group group:kids", `href="/policy?review=1"`)

	// A page from before the change is refused.
	w = e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "name": {"group:more"}, "list": {"anna@"}})
	checkPage(t, "stale page", w, http.StatusOK, "changed in the meantime", `value="group:more"`)
	r = rev(t, w)

	// Local checks keep the form and mark the field.
	w = e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "name": {"group:more"}, "list": {"group:kids"}})
	checkPage(t, "group in group", w, http.StatusOK, "Group members are users", `id="f-list" name="list" rows="5"`, "is-invalid", "group:kids</textarea>")
	w = e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "name": {"group:kids"}, "list": {"anna@"}})
	checkPage(t, "duplicate", w, http.StatusOK, "Group group:kids already exists")
	w = e.post(c, "/policy/rules", url.Values{"op": {"save"}, "rev": {r}, "rule": {"new"}, "src": {"group:kids"}, "dst": {"tag:server"}})
	checkPage(t, "no ports", w, http.StatusOK, "tag:server needs ports")

	// headscale's check refuses (the fake knows no group:x): nothing changes.
	before := e.draftText()
	w = e.post(c, "/policy/rules", url.Values{"op": {"save"}, "rev": {r}, "rule": {"new"}, "src": {"group:x"}, "dst": {"*:22"}})
	checkPage(t, "headscale refuses", w, http.StatusOK, "headscale does not accept this policy: group not defined", "group:x</textarea>")
	if e.draftText() != before {
		t.Fatal("refused change reached the draft")
	}

	// A rule for the kids, then the group cannot be deleted.
	w = e.post(c, "/policy/rules", url.Values{"op": {"save"}, "rev": {r}, "rule": {"new"}, "src": {"group:kids"}, "dst": {"tag:server:445\n192.168.1.0/24:80,443"}, "proto": {"tcp"}})
	checkRedirect(t, "add rule", w, "/policy/rules?done=draft")
	r = rev(t, e.get(c, "/policy/groups?edit=new"))
	w = e.post(c, "/policy/groups", url.Values{"op": {"delete"}, "rev": {r}, "name": {"group:kids"}})
	checkPage(t, "delete used group", w, http.StatusOK, "group:kids is still used in 1 place")

	// Renaming changes the rule too.
	w = e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "old": {"group:kids"}, "name": {"group:children"}, "list": {"bob@\nanna@"}})
	checkRedirect(t, "rename group", w, "/policy/groups?done=draft")
	if d := e.draftText(); strings.Contains(d, "group:kids") || strings.Count(d, "group:children") != 2 {
		t.Fatalf("rename:\n%s", d)
	}

	// Move the new rule up, edit it, then review and save everything.
	w = e.get(c, "/policy/rules?edit=2")
	checkPage(t, "edit rule form", w, http.StatusOK, "Change rule 2", `value="2"`, "tag:server:445\n192.168.1.0/24:80,443</textarea>", `value="tcp"`)
	r = rev(t, w)
	checkRedirect(t, "move up", e.post(c, "/policy/rules", url.Values{"op": {"up"}, "rev": {r}, "rule": {"2"}}), "/policy/rules?done=draft")
	w = e.get(c, "/policy/rules")
	checkPage(t, "moved", w, http.StatusOK, `<tr id="rule-1">`, "Moved rule 2 up", "4 unsaved changes")
	if strings.Index(w.Body.String(), "group:children") > strings.Index(w.Body.String(), "admins everywhere") {
		t.Error("rule not moved")
	}

	w = e.get(c, "/policy?review=1")
	checkPage(t, "review draft", w, http.StatusOK, "Changes to save", `name="draft" value="1"`, `value="save"`, "Renamed group group:kids to group:children")
	base, reviewed := fields(t, w)
	text := e.draftText()
	form := url.Values{"op": {"save"}, "policy": {text}, "base": {base}, "reviewed": {reviewed}, "draft": {"1"}}
	checkRedirect(t, "save draft", e.post(c, "/policy", form), "/policy?done=policy-saved")
	if p := e.hs.policy(); p.text != text || !strings.Contains(p.text, "// the boss") || !strings.Contains(p.text, "// admins everywhere") {
		t.Fatalf("saved:\n%s", p.text)
	}
	if e.s.currentDraft() != nil {
		t.Fatal("draft kept after saving it")
	}
	w = e.get(c, "/policy/rules")
	if strings.Contains(w.Body.String(), "unsaved change") {
		t.Error("draft bar after save")
	}
}

func TestPolicyDraftStaleUndoAndDiscard(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	e.connect(c)
	e.hs.setPolicy(familyPolicy)

	r := rev(t, e.get(c, "/policy/hosts?edit=new"))
	checkRedirect(t, "add host", e.post(c, "/policy/hosts", url.Values{"op": {"save"}, "rev": {r}, "name": {"nas"}, "addr": {"192.168.1.10/32"}}), "/policy/hosts?done=draft")
	w := e.get(c, "/policy")
	checkPage(t, "editor holds the draft", w, http.StatusOK, "your unsaved changes", `&#34;nas&#34;: &#34;192.168.1.10/32&#34;`, `name="draft" value="1"`, "Undo text edits")

	// Deleting the host again makes the draft equal to the server's policy.
	r = rev(t, e.get(c, "/policy/hosts?edit=new"))
	checkRedirect(t, "delete host", e.post(c, "/policy/hosts", url.Values{"op": {"delete"}, "rev": {r}, "name": {"nas"}}), "/policy/hosts?done=draft-undone")
	if e.s.currentDraft() != nil {
		t.Fatalf("draft kept:\n%s", e.draftText())
	}

	r = rev(t, e.get(c, "/policy/hosts?edit=new"))
	checkRedirect(t, "add host", e.post(c, "/policy/hosts", url.Values{"op": {"save"}, "rev": {r}, "name": {"nas"}, "addr": {"192.168.1.10"}}), "/policy/hosts?done=draft")
	e.hs.setPolicy(strings.Replace(familyPolicy, "the boss", "changed elsewhere", 1))
	w = e.get(c, "/policy/hosts")
	checkPage(t, "stale draft", w, http.StatusOK, "changed on the server after you started these changes")
	w = e.get(c, "/policy?review=1")
	checkPage(t, "stale review", w, http.StatusOK, "changed on the server after you opened it", `<td class="diff-text">    &#34;group:admins&#34;: [&#34;anna@&#34;], // changed elsewhere</td>`)

	checkRedirect(t, "discard", e.post(c, "/policy/draft", url.Values{"op": {"discard"}, "back": {"hosts"}}), "/policy/hosts?done=draft-discarded")
	if e.s.currentDraft() != nil {
		t.Fatal("draft not discarded")
	}
	checkPage(t, "after discard", e.get(c, "/policy/hosts?done=draft-discarded"), http.StatusOK, "were discarded", "No hosts yet.")
	checkRedirect(t, "discard back to text", e.post(c, "/policy/draft", url.Values{"op": {"discard"}, "back": {"text"}}), "/policy?done=draft-discarded")
	checkRedirect(t, "discard bad back", e.post(c, "/policy/draft", url.Values{"op": {"discard"}, "back": {"//evil"}}), "/policy/rules?done=draft-discarded")
}

func TestPolicyTabsFileModeAndWarnings(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	e.connect(c)

	// No policy yet: adding a group warns that there are no rules.
	r := rev(t, e.get(c, "/policy/groups?edit=new"))
	checkRedirect(t, "first group", e.post(c, "/policy/groups", url.Values{"op": {"save"}, "rev": {r}, "name": {"group:a"}, "list": {"nobody@"}}), "/policy/groups?done=draft")
	w := e.get(c, "/policy/groups")
	checkPage(t, "warnings", w, http.StatusOK, "no machine can reach another", "Not a user on this server: nobody@", `entry-unknown`)
	checkPage(t, "orphan tag", e.get(c, "/policy/tags"), http.StatusOK, "Machines carry tags that have no owner here: tag:server")
	e.s.setDraft(nil)

	e.hs.setPolicy(familyPolicy + "\n")
	e.hs.mu.Lock()
	e.hs.pol.file = true
	e.hs.mu.Unlock()
	w = e.get(c, "/policy/groups")
	checkPage(t, "file mode", w, http.StatusOK, "can be shown but not changed here", "group:admins")
	if strings.Contains(w.Body.String(), "New group") || strings.Contains(w.Body.String(), `value="delete"`) {
		t.Error("file mode offers changes")
	}
	w = e.post(c, "/policy/groups", url.Values{"op": {"delete"}, "rev": {"x"}, "name": {"group:admins"}})
	checkPage(t, "file mode change", w, http.StatusOK, "policy.mode: database")
}

func TestPolicyOnMachineAndUserPages(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	e.connect(c)
	checkPage(t, "machine without policy", e.get(c, "/machines/1"), http.StatusOK)

	e.hs.setPolicy(strings.Replace(familyPolicy, `{"tag:server": ["group:admins"]}`, `{"tag:server": ["group:admins"], "tag:web": ["anna@"]}`, 1))
	w := e.get(c, "/machines/2") // carries tag:server
	checkPage(t, "machine tags", w, http.StatusOK, `data-value="tag:web"`)
	if strings.Contains(w.Body.String(), `data-value="tag:server"`) {
		t.Error("offers a tag the machine already has")
	}
	checkPage(t, "anna", e.get(c, "/users/1"), http.StatusOK, "In the policy", `href="/policy/groups?edit=group%3aadmins"`, "in 1 place", "This user is in the policy")
	checkPage(t, "bob", e.get(c, "/users/2"), http.StatusOK, "Not in any group.", "No rule names")
}
