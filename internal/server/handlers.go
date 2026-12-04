package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/config"
	"github.com/nanosonde/hsadmin-desk/internal/headscale"
	"github.com/nanosonde/hsadmin-desk/internal/secret"
)

// refreshEvery re-renders live fragments even without changes, so relative
// times such as "5 min ago" stay current.
const refreshEvery = 30 * time.Second

func (s *Server) handleMachines(w http.ResponseWriter, r *http.Request) {
	if s.configuredServer() == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	snap := s.poller.Snapshot()
	s.renderPage(w, http.StatusOK, "machines", pageData{
		Title:     "Machines",
		Nav:       "machines",
		Live:      true,
		Status:    s.statusView(snap),
		Machines:  s.machinesView(snap, filterFrom(r)),
		PollEvery: fmt.Sprintf("%d s", int(s.pollInterval.Seconds())),
	})
}

// handleMachineRows returns the table body for the current filter, plus the
// counts as an out-of-band swap.
func (s *Server) handleMachineRows(w http.ResponseWriter, r *http.Request) {
	v := s.machinesView(s.poller.Snapshot(), filterFrom(r))
	v.OOB = true
	s.renderPartial(w, "rows", v)
}

// handleEvents streams server-sent events: "status" carries the header's
// status fragment, "machines" tells the table to re-fetch its rows.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")

	updates, cancel := s.poller.Subscribe()
	defer cancel()

	send := func() error {
		snap := s.poller.Snapshot()
		status, err := s.partial("status", s.statusView(snap))
		if err != nil {
			return err
		}
		if err := writeEvent(w, "status", string(status)); err != nil {
			return err
		}
		if err := writeEvent(w, "machines", strconv.FormatUint(snap.Gen, 10)); err != nil {
			return err
		}
		return rc.Flush()
	}

	w.WriteHeader(http.StatusOK)
	if err := send(); err != nil {
		return
	}
	tick := time.NewTicker(refreshEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-updates:
		case <-tick.C:
		}
		if err := send(); err != nil {
			return
		}
	}
}

// writeEvent writes one SSE event; every line of data gets its own field.
func writeEvent(w io.Writer, name, data string) error {
	var b strings.Builder
	b.WriteString("event: ")
	b.WriteString(name)
	b.WriteByte('\n')
	data = strings.ReplaceAll(data, "\r", "")
	for _, line := range strings.Split(data, "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	_, err := io.WriteString(w, b.String())
	return err
}

// --- setup ---

// setupView is the connection form. The API key is never sent back.
type setupView struct {
	Server     string
	Error      string
	StoreName  string
	KeyFromEnv bool
	HasKey     bool
}

func (s *Server) setupView(server string) setupView {
	_, env := s.secrets.(secret.Env)
	v := setupView{Server: server, StoreName: s.secrets.Describe(), KeyFromEnv: env}
	if u := s.configuredServer(); u != nil {
		if v.Server == "" {
			v.Server = u.String()
		}
		v.HasKey = true
	}
	return v
}

func (s *Server) handleSetupForm(w http.ResponseWriter, r *http.Request) {
	s.renderSetup(w, http.StatusOK, s.setupView(""))
}

func (s *Server) renderSetup(w http.ResponseWriter, code int, v setupView) {
	s.renderPage(w, code, "setup", pageData{
		Title:  "Connect to headscale",
		Nav:    "setup",
		Status: s.statusView(s.poller.Snapshot()),
		Setup:  v,
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	serverIn := r.PostFormValue("server")
	key := strings.TrimSpace(r.PostFormValue("api_key"))
	v := s.setupView(serverIn)
	fail := func(msg string) {
		v.Error = msg
		// 200, not 422: htmx does not swap error responses by default.
		s.renderSetup(w, http.StatusOK, v)
	}

	u, err := headscale.NormalizeServerURL(serverIn)
	if err != nil {
		fail(err.Error())
		return
	}
	v.Server = u.String()
	old := s.configuredServer()
	if key == "" {
		// Keep the stored key when only re-checking the same server, or use
		// the key from the environment.
		if v.KeyFromEnv || (old != nil && old.String() == u.String()) {
			key, _ = s.secrets.Get(u.String())
		}
		if key == "" {
			fail("Enter the API key.")
			return
		}
	}
	if !strings.HasPrefix(key, "hskey-api-") || strings.ContainsAny(key, " \t\r\n") {
		fail("This does not look like a headscale API key (they start with hskey-api-).")
		return
	}

	ctx, cancel := checkCtx(r)
	defer cancel()
	c := headscale.New(u, key, s.hc)
	if err := c.Health(ctx); err != nil {
		fail(err.Error())
		return
	}
	ver, err := c.Version(ctx)
	if err == nil {
		err = headscale.CheckSupported(ver)
	}
	if err != nil {
		fail(err.Error())
		return
	}
	if _, err := c.Nodes(ctx); err != nil {
		fail(err.Error())
		return
	}

	if err := s.secrets.Set(u.String(), key); err != nil && !errors.Is(err, secret.ErrReadOnly) {
		fail(err.Error())
		return
	}
	if err := config.Save(s.configDir, config.Config{Server: u.String()}); err != nil {
		fail(err.Error())
		return
	}
	if old != nil && old.String() != u.String() {
		if err := s.secrets.Delete(old.String()); err != nil && !errors.Is(err, secret.ErrReadOnly) {
			s.log.Warn("could not remove the old server's API key", "server", old.String(), "err", err)
		}
	}
	s.log.Info("connected", "server", u.String(), "headscale", ver.Version)
	s.use(u, key)

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/machines")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/machines", http.StatusSeeOther)
}
