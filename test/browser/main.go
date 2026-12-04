// Command browser drives headless Chrome through hsadmin-desk against a real
// headscale: setup, live SSE updates, filters, boosted navigation, session
// checks and CSP violations. Run it with scripts/browser-check.sh.
//
// It is a separate Go module so chromedp never becomes a dependency of the
// shipped program.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

var failed bool

const countsJS = "document.querySelector('#counts').textContent"

func check(ok bool, format string, a ...any) {
	status := "PASS"
	if !ok {
		status, failed = "FAIL", true
	}
	fmt.Printf("%s  %s\n", status, fmt.Sprintf(format, a...))
}

func must(err error, what string) {
	if err != nil {
		fmt.Printf("FAIL  %s: %v\n", what, err)
		os.Exit(1)
	}
}

// waitJS polls a JS boolean expression.
func waitJS(ctx context.Context, expr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	var last error
	for time.Now().Before(deadline) {
		var ok bool
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		last = chromedp.Run(c, chromedp.Evaluate("!!("+expr+")", &ok))
		cancel()
		if last == nil && ok {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if last == nil {
		last = fmt.Errorf("timed out")
	}
	return last
}

func eval[T any](ctx context.Context, expr string) T {
	var v T
	must(chromedp.Run(ctx, chromedp.Evaluate(expr, &v)), "evaluate "+expr)
	return v
}

func main() {
	launch, err := os.ReadFile("/out/launch.url")
	must(err, "read launch URL")
	alloc, cancel := chromedp.NewRemoteAllocator(context.Background(), "ws://127.0.0.1:9222")
	defer cancel()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	var problems []string
	chromedp.ListenTarget(ctx, func(ev any) {
		switch e := ev.(type) {
		case *runtime.EventExceptionThrown:
			problems = append(problems, "exception: "+e.ExceptionDetails.Text)
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.APITypeError || e.Type == runtime.APITypeWarning {
				var parts []string
				for _, a := range e.Args {
					parts = append(parts, string(a.Value)+a.Description)
				}
				problems = append(problems, "console "+string(e.Type)+": "+strings.Join(parts, " "))
			}
		case *log.EventEntryAdded:
			problems = append(problems, fmt.Sprintf("log %s/%s: %s", e.Entry.Source, e.Entry.Level, e.Entry.Text))
		}
	})
	must(chromedp.Run(ctx, log.Enable(), runtime.Enable()), "enable domains")

	// 1. One-time link → setup page.
	must(chromedp.Run(ctx, chromedp.Navigate(strings.TrimSpace(string(launch))), chromedp.WaitVisible("#server", chromedp.ByID)), "open launch URL")
	check(eval[string](ctx, "location.pathname") == "/setup", "launch link lands on /setup")
	check(eval[bool](ctx, "typeof htmx === 'object' && htmx.config.allowEval === false && htmx.config.includeIndicatorStyles === false"), "htmx loaded with allowEval=false, includeIndicatorStyles=false (meta config read)")

	// 2. Setup with a bad address shows the error in place (boosted form, 200).
	must(chromedp.Run(ctx,
		chromedp.SetValue("#server", "http://hs.example.net", chromedp.ByID),
		chromedp.Evaluate("window.__marker = 42", nil),
		chromedp.Click("button[type=submit]", chromedp.ByQuery)), "submit bad setup")
	err = waitJS(ctx, "!!document.querySelector('.alert-danger')", 10*time.Second)
	check(err == nil, "invalid server shows an error")
	if err == nil {
		check(strings.Contains(eval[string](ctx, "document.querySelector('.alert-danger').textContent"), "only allowed for localhost"), "error text explains http:// rule")
		check(eval[int](ctx, "window.__marker || 0") == 42, "error page swapped by htmx (no full reload)")
	}

	// 3. Real setup (key from HSADMIN_DESK_API_KEY) → machines.
	must(chromedp.Run(ctx,
		chromedp.SetValue("#server", "http://127.0.0.1:18080", chromedp.ByID),
		chromedp.Click("button[type=submit]", chromedp.ByQuery)), "submit setup")
	err = waitJS(ctx, "location.pathname === '/machines' && !!document.querySelector('#node-1')", 15*time.Second)
	check(err == nil, "setup redirects to /machines showing node laptop")
	if err != nil {
		fmt.Println(eval[string](ctx, "document.body.innerText.slice(0, 800)"))
		os.Exit(1)
	}
	must(chromedp.Run(ctx, chromedp.Evaluate("window.__marker = 43", nil)), "set marker")
	check(strings.Contains(eval[string](ctx, countsJS), "1 machine · 0 online"), "counts: %q", eval[string](ctx, countsJS))
	err = waitJS(ctx, "document.querySelector('#status').textContent.includes('v0.29.8 · live')", 10*time.Second)
	check(err == nil, "status shows version and live: %q", eval[string](ctx, "document.querySelector('#status').textContent.trim()"))
	check(eval[string](ctx, "(document.querySelector('.key-warning')||{}).textContent||''") != "", "API key expiry warning shown (10-day key)")
	check(eval[string](ctx, "getComputedStyle(document.querySelector('.app-header')).backgroundColor") == "rgb(31, 35, 40)", "app.css applied (header colour)")
	check(eval[string](ctx, "getComputedStyle(document.querySelector('.btn-check')).position") == "absolute", "bootstrap.css applied")

	var shot []byte
	must(chromedp.Run(ctx, chromedp.EmulateViewport(1440, 900), chromedp.FullScreenshot(&shot, 90)), "screenshot")
	_ = os.WriteFile("/out/machines-1.png", shot, 0o644)

	// 4. Live: the stack adds node "phone" ~10 s after start; it must appear via SSE.
	fmt.Println("....  waiting for node phone (added on the server)")
	_ = os.WriteFile("/out/add-node", nil, 0o644)
	start := time.Now()
	err = waitJS(ctx, "!!document.querySelector('#node-2')", 40*time.Second)
	check(err == nil, "new node appears without reload (%.1fs)", time.Since(start).Seconds())
	if err == nil {
		check(eval[bool](ctx, "document.querySelector('#node-2').classList.contains('flash')"), "new row flashes")
		check(strings.Contains(eval[string](ctx, countsJS), "2 machines"), "counts updated out-of-band: %q", eval[string](ctx, countsJS))
		check(eval[int](ctx, "window.__marker || 0") == 43, "still the same page (no reload)")
	}
	must(chromedp.Run(ctx, chromedp.FullScreenshot(&shot, 90)), "screenshot")
	_ = os.WriteFile("/out/machines-2.png", shot, 0o644)

	// 5. Search and filter.
	must(chromedp.Run(ctx, chromedp.SendKeys("#q", "phone", chromedp.ByID)), "type search")
	err = waitJS(ctx, "document.querySelectorAll('#rows tr').length === 1 && !!document.querySelector('#node-2') && document.querySelector('#counts').textContent.includes('1 shown')", 5*time.Second)
	check(err == nil, "search filters rows and updates counts: %q", eval[string](ctx, countsJS))
	must(chromedp.Run(ctx, chromedp.Evaluate("document.querySelector('#q').value=''; document.querySelector('#q').dispatchEvent(new Event('input', {bubbles:true}))", nil)), "clear search")
	must(chromedp.Run(ctx, chromedp.Click("label[for=state-online]", chromedp.ByQuery)), "click Online")
	err = waitJS(ctx, "document.querySelector('#rows').textContent.includes('No machine matches')", 5*time.Second)
	check(err == nil, "Online filter shows no (offline) debug nodes")
	must(chromedp.Run(ctx, chromedp.Click("label[for=state-all]", chromedp.ByQuery)), "click All")
	err = waitJS(ctx, "document.querySelectorAll('#rows tr').length === 2", 5*time.Second)
	check(err == nil, "All filter shows both nodes")

	// 6. Boosted navigation keeps the window and reconnects SSE.
	must(chromedp.Run(ctx, chromedp.Click(`.app-nav a[href="/setup"]`, chromedp.ByQuery)), "nav Connection")
	err = waitJS(ctx, "location.pathname === '/setup' && !!document.querySelector('#server')", 5*time.Second)
	check(err == nil && eval[int](ctx, "window.__marker || 0") == 43, "nav to Connection is boosted (no reload)")
	check(eval[string](ctx, "document.querySelector('#server').value") == "http://127.0.0.1:18080", "setup form shows saved server")
	check(!eval[bool](ctx, "/hskey-api-[A-Za-z0-9_]{6,}/.test(document.documentElement.outerHTML)"), "page source has no API key")
	must(chromedp.Run(ctx, chromedp.Click(`.app-nav a[href="/machines"]`, chromedp.ByQuery)), "nav Machines")
	err = waitJS(ctx, "location.pathname === '/machines' && !!document.querySelector('#node-2')", 5*time.Second)
	check(err == nil, "back on Machines")
	must(chromedp.Run(ctx, chromedp.Evaluate("document.querySelector('#status').innerHTML = 'stale'", nil)), "blank status")
	err = waitJS(ctx, "document.querySelector('#status').textContent.includes('live')", 40*time.Second)
	check(err == nil, "SSE reconnected after navigation (status re-sent)")

	// 7. Phase 2 actions: forms are boosted, POST answers 303 to the page.
	must(chromedp.Run(ctx, chromedp.Click(`#node-1 a.row-link`, chromedp.ByQuery)), "open machine laptop")
	err = waitJS(ctx, "location.pathname === '/machines/1' && document.querySelector('h1').textContent === 'laptop'", 5*time.Second)
	check(err == nil && eval[int](ctx, "window.__marker || 0") == 43, "machine page opens boosted")
	must(chromedp.Run(ctx,
		chromedp.SetValue("#name", "laptop-2", chromedp.ByID),
		chromedp.Click("#name + button", chromedp.ByQuery)), "rename")
	err = waitJS(ctx, "location.search === '?done=renamed' && document.querySelector('h1').textContent === 'laptop-2'", 10*time.Second)
	check(err == nil, "rename redirects to the machine page with a notice (%s%s)", eval[string](ctx, "location.pathname"), eval[string](ctx, "location.search"))
	check(eval[int](ctx, "window.__marker || 0") == 43 && strings.Contains(eval[string](ctx, "(document.querySelector('.alert-success')||{}).textContent||''"), "Machine renamed"), "notice shown without reload")

	must(chromedp.Run(ctx,
		chromedp.SetValue("#name", "bad name!", chromedp.ByID),
		chromedp.Click("#name + button", chromedp.ByQuery)), "rename to an invalid name")
	err = waitJS(ctx, "!!document.querySelector('.alert-danger') && document.querySelector('#name').classList.contains('is-invalid')", 10*time.Second)
	check(err == nil, "invalid name shows the error at the field")
	check(eval[string](ctx, "location.pathname + location.search") == "/machines/1", "history holds the page URL after an error, not a POST target: %q", eval[string](ctx, "location.pathname + location.search"))
	check(eval[string](ctx, "document.querySelector('#name').value") == "bad name!", "typed value kept after the error")

	must(chromedp.Run(ctx, chromedp.Evaluate("document.querySelector('#overview').innerHTML = 'stale'", nil)), "blank overview")
	err = waitJS(ctx, "document.querySelector('#overview').textContent.includes('100.64.0.1')", 40*time.Second)
	check(err == nil, "machine overview refreshed over SSE")
	must(chromedp.Run(ctx, chromedp.FullScreenshot(&shot, 90)), "screenshot")
	_ = os.WriteFile("/out/machine.png", shot, 0o644)

	// A device waiting for registration, added by pasting its link.
	_ = os.WriteFile("/out/add-pending", nil, 0o644)
	for i := 0; i < 100; i++ {
		if _, err := os.Stat("/out/pending-ready"); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	must(chromedp.Run(ctx, chromedp.Click(`.app-nav a[href="/machines"]`, chromedp.ByQuery)), "nav Machines")
	must(chromedp.Run(ctx, chromedp.WaitVisible(`a[href="/machines/register"]`, chromedp.ByQuery), chromedp.Click(`a[href="/machines/register"]`, chromedp.ByQuery)), "open Add device")
	must(chromedp.Run(ctx, chromedp.WaitVisible("#link", chromedp.ByID),
		chromedp.SetValue("#link", "http://127.0.0.1:18080/register/hskey-authreq-browsertest0000000000003", chromedp.ByID),
		chromedp.SetValue("#user", "anna", chromedp.ByID),
		chromedp.Click("form button[type=submit]", chromedp.ByQuery)), "register device")
	err = waitJS(ctx, "location.search === '?done=registered' && document.querySelector('h1').textContent === 'tablet'", 10*time.Second)
	check(err == nil, "pasted link registers the waiting device (%s%s)", eval[string](ctx, "location.pathname"), eval[string](ctx, "location.search"))

	// Delete it again with the typed confirmation.
	must(chromedp.Run(ctx,
		chromedp.SetValue("#delete-confirm", "tablet", chromedp.ByID),
		chromedp.Click("#delete-confirm + button", chromedp.ByQuery)), "delete machine")
	err = waitJS(ctx, "location.pathname === '/machines' && location.search === '?done=deleted' && document.querySelectorAll('#rows tr').length === 2", 10*time.Second)
	check(err == nil, "delete returns to the list without the machine")

	// Users: create one.
	must(chromedp.Run(ctx, chromedp.Click(`.app-nav a[href="/users"]`, chromedp.ByQuery), chromedp.WaitVisible("#new-name", chromedp.ByID),
		chromedp.SetValue("#new-name", "bob", chromedp.ByID),
		chromedp.SetValue("#new-email", "bob@example.net", chromedp.ByID),
		chromedp.Click("form.create-user button", chromedp.ByQuery)), "create user")
	err = waitJS(ctx, "location.pathname.startsWith('/users/') && location.search === '?done=user-created' && document.querySelector('h1').textContent === 'bob'", 10*time.Second)
	check(err == nil, "new user page after create")

	// Pre-auth key: create, then copy.
	must(chromedp.Run(ctx, chromedp.Click(`.app-nav a[href="/keys"]`, chromedp.ByQuery), chromedp.WaitVisible("#key-user", chromedp.ByID),
		chromedp.SetValue("#key-user", "1", chromedp.ByID),
		chromedp.Click("#key-reusable", chromedp.ByID),
		chromedp.Click("form.create-key button", chromedp.ByQuery)), "create key")
	err = waitJS(ctx, "!!document.querySelector('#new-key') && document.querySelector('#new-key').value.startsWith('hskey-auth-')", 10*time.Second)
	if err != nil {
		fmt.Println(eval[string](ctx, "document.querySelector('main').innerText.slice(0, 600)"))
	}
	check(err == nil, "new pre-auth key shown once")
	must(chromedp.Run(ctx, chromedp.Click(`[data-copy="new-command"]`, chromedp.ByQuery)), "click copy")
	err = waitJS(ctx, "['Copied', 'Selected: copy it'].includes(document.querySelector('[data-copy=\"new-command\"]').textContent)", 5*time.Second)
	check(err == nil, "copy button reacts (app.js loaded): %q", eval[string](ctx, `document.querySelector('[data-copy="new-command"]').textContent`))
	check(strings.HasPrefix(eval[string](ctx, "document.querySelector('#new-command').value"), "tailscale up --login-server=http://127.0.0.1:18080 --auth-key=hskey-auth-"), "tailscale up command shown")
	check(eval[int](ctx, "document.querySelectorAll('tbody tr[id^=key-]').length") == 1, "new key listed")
	must(chromedp.Run(ctx, chromedp.FullScreenshot(&shot, 90)), "screenshot")
	_ = os.WriteFile("/out/keys.png", shot, 0o644)
	must(chromedp.Run(ctx, chromedp.Click(`tbody tr[id^=key-] button.btn-outline-secondary`, chromedp.ByQuery)), "expire key")
	err = waitJS(ctx, "location.search === '?done=key-expired' && document.querySelectorAll('tbody tr[id^=key-]').length === 0", 10*time.Second)
	check(err == nil, "expired key leaves the active list")

	// 8. A second browser profile without the cookie is refused.
	ctx2, cancel2 := chromedp.NewContext(ctx, chromedp.WithNewBrowserContext())
	defer cancel2()
	var body string
	must(chromedp.Run(ctx2, chromedp.Navigate("http://127.0.0.1:47800/machines"), chromedp.Text("main", &body, chromedp.ByQuery)), "open without cookie")
	check(strings.Contains(body, "Not signed in"), "no cookie → Not signed in")
	var body2 string
	must(chromedp.Run(ctx2, chromedp.Navigate(strings.TrimSpace(string(launch))), chromedp.Text("main", &body2, chromedp.ByQuery)), "reuse launch link")
	check(strings.Contains(body2, "already used"), "launch link works only once")

	// Prove the detector works: an inline style must be reported as a CSP violation.
	before := len(problems)
	must(chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('main').insertAdjacentHTML('beforeend', '<div style="color:red">x</div>')`, nil)), "inject inline style")
	_ = waitJS(ctx, "true", 1500*time.Millisecond)
	time.Sleep(time.Second)
	check(len(problems) > before, "CSP blocks an injected inline style and the check sees it (%d report)", len(problems)-before)
	for _, p := range problems[before:] {
		fmt.Println("      expected:", p)
	}
	problems = problems[:before]

	if len(problems) == 0 {
		check(true, "no console errors, exceptions or CSP violations")
	}
	for _, p := range problems {
		check(false, "browser reported %s", p)
	}
	if failed {
		os.Exit(1)
	}
}
