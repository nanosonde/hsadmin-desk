package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/headscale"
	"github.com/nanosonde/hsadmin-desk/internal/live"
)

const (
	// flashFor is how long a changed row stays highlighted.
	flashFor = 8 * time.Second
	// warnBefore is when an upcoming key expiry starts to be highlighted.
	warnBefore = 14 * 24 * time.Hour
)

// statusView is the header's connection status.
type statusView struct {
	Configured bool
	Server     string
	Version    string
	Err        string
	KeyWarning string
}

func (s *Server) statusView(snap live.Snapshot) statusView {
	v := statusView{Configured: snap.Configured, Version: snap.Version}
	if u := s.configuredServer(); u != nil {
		v.Server = u.Host
	}
	if snap.Err != nil {
		v.Err = snap.Err.Error()
	}
	if k := snap.APIKey; k != nil && k.Expiration != nil && !k.Expiration.IsZero() {
		left := k.Expiration.Sub(s.now())
		switch {
		case left <= 0:
			v.KeyWarning = "API key expired"
		case left < warnBefore:
			v.KeyWarning = "API key expires " + inDuration(left)
		}
	}
	return v
}

// filter is the machine list's search form.
type filter struct {
	Q     string
	State string // "", "online" or "offline"
}

func filterFrom(r *http.Request) filter {
	f := filter{Q: strings.TrimSpace(r.URL.Query().Get("q")), State: r.URL.Query().Get("state")}
	if f.State != "online" && f.State != "offline" {
		f.State = ""
	}
	if len(f.Q) > 200 {
		f.Q = f.Q[:200]
	}
	return f
}

func (f filter) match(n headscale.Node) bool {
	switch f.State {
	case "online":
		if !n.Online {
			return false
		}
	case "offline":
		if n.Online {
			return false
		}
	}
	if f.Q == "" {
		return true
	}
	q := strings.ToLower(f.Q)
	fields := []string{n.GivenName, n.Name, n.User.Name, n.User.DisplayName, n.User.Email}
	fields = append(fields, n.IPAddresses...)
	fields = append(fields, n.Tags...)
	for _, s := range fields {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

type routeView struct {
	Label    string
	Approved bool
}

type machineRow struct {
	ID          string
	Name        string
	HostName    string
	User        string
	IPv4, IPv6  string
	Tags        []string
	Routes      []routeView
	Online      bool
	Status      string
	Expiry      string
	ExpiryClass string
	Flash       bool
}

type machinesView struct {
	Filter     filter
	Rows       []machineRow
	Configured bool
	Total      int
	Online     int
	// OOB adds the out-of-band count update to a rows response.
	OOB bool
}

func (s *Server) machinesView(snap live.Snapshot, f filter) machinesView {
	now := s.now()
	v := machinesView{Filter: f, Configured: snap.Configured, Total: len(snap.Nodes)}
	for _, n := range snap.Nodes {
		if n.Online {
			v.Online++
		}
		if !f.match(n) {
			continue
		}
		row := machineRow{
			ID:       n.ID,
			Name:     n.DisplayName(),
			HostName: n.Name,
			User:     ownerName(n),
			Tags:     n.Tags,
			Online:   n.Online,
			Routes:   routes(n),
		}
		for _, ip := range n.IPAddresses {
			if strings.Contains(ip, ":") {
				row.IPv6 = ip
			} else {
				row.IPv4 = ip
			}
		}
		switch {
		case n.Online:
			row.Status = "Online"
		case n.LastSeen == nil || n.LastSeen.IsZero():
			row.Status = "Never seen"
		default:
			row.Status = "Last seen " + agoDuration(now.Sub(*n.LastSeen))
		}
		if exp := n.ExpiresAt(); exp == nil {
			row.Expiry = "never"
			row.ExpiryClass = "text-body-secondary"
		} else if left := exp.Sub(now); left <= 0 {
			row.Expiry = "expired"
			row.ExpiryClass = "text-danger"
		} else {
			row.Expiry = inDuration(left)
			if left < warnBefore {
				row.ExpiryClass = "text-warning-emphasis"
			}
		}
		if t, ok := snap.Changed[n.ID]; ok && now.Sub(t) < flashFor {
			row.Flash = true
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}

// ownerName is the user a machine belongs to, "" for tagged machines.
// headscale 0.29 lists those with a pseudo user "tagged-devices".
func ownerName(n headscale.Node) string {
	if len(n.Tags) > 0 {
		return ""
	}
	return n.User.Name
}

// routes lists the routes a node announces, marking which are approved. The
// two default routes together are shown as one "exit node" entry.
func routes(n headscale.Node) []routeView {
	var out []routeView
	exit := false
	for _, r := range n.AvailableRoutes {
		ok := slices.Contains(n.ApprovedRoutes, r)
		if r == "0.0.0.0/0" || r == "::/0" {
			if !exit {
				exit = true
				out = append(out, routeView{Label: "exit node", Approved: ok})
			}
			continue
		}
		out = append(out, routeView{Label: r, Approved: ok})
	}
	return out
}

func agoDuration(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return humanDuration(d) + " ago"
}

func inDuration(d time.Duration) string {
	if d < time.Minute {
		return "in under a minute"
	}
	return "in " + humanDuration(d)
}

func humanDuration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return plural(int(d/time.Minute), "min", "min")
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour", "hours")
	default:
		return plural(int(d/(24*time.Hour)), "day", "days")
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
