package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/i18n"
)

const (
	sessionCookie = "hsd_session"
	tokenLifetime = 2 * time.Minute
	// ControlHeader carries the control secret from instance.json.
	ControlHeader = "X-HSD-Control"
)

// csp allows only our own files: no inline scripts or styles, no eval.
// Bootstrap's CSS draws some form controls with data: SVG images.
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// allowedHostsFor lists the Host header values a browser may use to reach
// listenAddr: the literal address, plus localhost on the same port.
func allowedHostsFor(listenAddr string) map[string]bool {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return map[string]bool{}
	}
	hosts := map[string]bool{
		strings.ToLower(net.JoinHostPort(host, port)): true,
		"localhost:" + port:                           true,
	}
	return hosts
}

// newLaunchToken returns a one-time token that /auth turns into a session.
func (s *Server) newLaunchToken() string {
	t := randomToken()
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.tokens {
		if now.After(exp) {
			delete(s.tokens, k)
		}
	}
	s.tokens[t] = now.Add(tokenLifetime)
	return t
}

// LaunchURL returns a URL that signs a browser in once.
func (s *Server) LaunchURL() string {
	return "http://" + s.listenAddr + "/auth?t=" + s.newLaunchToken()
}

func (s *Server) consumeToken(t string) bool {
	if t == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.tokens[t]
	delete(s.tokens, t)
	return ok && !s.now().After(exp)
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.sessions[c.Value]
	return ok
}

// handleAuth exchanges a one-time launch token for a session cookie.
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	if !s.consumeToken(r.URL.Query().Get("t")) {
		s.renderMessage(w, r, http.StatusForbidden, i18n.M("Link expired"),
			i18n.M("This sign-in link was already used or has expired. Start hsadmin-desk again to open a new window."))
		return
	}
	id := randomToken()
	s.mu.Lock()
	s.sessions[id] = struct{}{}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleLaunch lets a second start of the program ask this instance for a
// fresh sign-in URL. It is not meant for browsers.
func (s *Server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	given := r.Header.Get(ControlHeader)
	if r.Header.Get("Origin") != "" || s.controlSecret == "" ||
		subtle.ConstantTimeCompare([]byte(given), []byte(s.controlSecret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"url":"` + s.LaunchURL() + `"}`))
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"app":"hsadmin-desk"}`))
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// secure wraps every request: security headers, then the Host check against
// DNS rebinding, then cross-site checks against CSRF, then the session.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")

		if !s.allowedHosts[strings.ToLower(r.Host)] {
			http.Error(w, "unexpected Host header", http.StatusMisdirectedRequest)
			return
		}
		// Other sites, including other ports on localhost ("same-site"),
		// must not drive or embed this UI.
		switch r.Header.Get("Sec-Fetch-Site") {
		case "cross-site", "same-site":
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/__hsd/") {
			next.ServeHTTP(w, r) // launcher endpoints check their own secret
			return
		}
		if !isSafeMethod(r.Method) && r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/auth" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		if !s.validSession(r) {
			s.renderMessage(w, r, http.StatusForbidden, i18n.M("Not signed in"),
				i18n.M("Open hsadmin-desk from its program icon: it signs this browser in with a one-time link."))
			return
		}
		next.ServeHTTP(w, r)
	})
}
