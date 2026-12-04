//go:build integration

// Package integration runs hsadmin-desk against a real headscale binary.
//
// Run with scripts/integration.sh, which provides the binary (HEADSCALE_BIN)
// and runs the test in a container without network access.
package integration

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/config"
	"github.com/nanosonde/hsadmin-desk/internal/headscale"
	"github.com/nanosonde/hsadmin-desk/internal/live"
	"github.com/nanosonde/hsadmin-desk/internal/secret"
	"github.com/nanosonde/hsadmin-desk/internal/server"
)

// authID is a registration ID: "hskey-authreq-" plus 24 characters (38 in all).
const authID = "hskey-authreq-integrationtest000000001"

type headscaleProc struct {
	bin, cfg string
	url      *url.URL
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// startHeadscale runs `headscale serve` with a throwaway config and database.
func startHeadscale(t *testing.T) *headscaleProc {
	t.Helper()
	bin := os.Getenv("HEADSCALE_BIN")
	if bin == "" {
		t.Skip("HEADSCALE_BIN not set; run scripts/integration.sh")
	}
	dir := t.TempDir()
	port := freePort(t)
	derp := `regions:
  900:
    regionid: 900
    regioncode: test
    regionname: Test
    nodes:
      - name: 900a
        regionid: 900
        hostname: derp.invalid
        stunport: -1
        derpport: 443
`
	cfg := fmt.Sprintf(`server_url: http://127.0.0.1:%[2]d
listen_addr: 127.0.0.1:%[2]d
metrics_listen_addr: 127.0.0.1:%[3]d
grpc_listen_addr: 127.0.0.1:%[4]d
noise:
  private_key_path: %[1]s/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
derp:
  server:
    enabled: false
  urls: []
  paths:
    - %[1]s/derp.yaml
  auto_update_enabled: false
database:
  type: sqlite
  sqlite:
    path: %[1]s/db.sqlite
dns:
  magic_dns: false
  override_local_dns: false
unix_socket: %[1]s/headscale.sock
unix_socket_permission: "0770"
policy:
  mode: database
log:
  level: warn
`, dir, port, freePort(t), freePort(t))
	for name, data := range map[string]string{"derp.yaml": derp, "config.yaml": cfg} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hp := &headscaleProc{bin: bin, cfg: filepath.Join(dir, "config.yaml")}
	hp.url, _ = url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))

	logf, err := os.Create(filepath.Join(dir, "serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-c", hp.cfg, "serve")
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			log, _ := os.ReadFile(logf.Name())
			t.Logf("headscale log:\n%s", log)
		}
	})

	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(hp.url.String() + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if _, err := os.Stat(filepath.Join(dir, "headscale.sock")); err == nil {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("headscale did not become healthy: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return hp
}

// cli runs a headscale CLI command and returns its trimmed output.
func (hp *headscaleProc) cli(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(hp.bin, append([]string{"-c", hp.cfg}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("headscale %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAgainstHeadscale(t *testing.T) {
	hp := startHeadscale(t)
	hp.cli(t, "users", "create", "anna")
	key := hp.cli(t, "apikeys", "create", "--expiration", "90d")
	if !strings.HasPrefix(key, "hskey-api-") {
		t.Fatalf("unexpected API key output %q", key)
	}
	hp.cli(t, "debug", "create-node", "--name", "laptop", "--user", "anna", "--key", authID)
	hp.cli(t, "auth", "register", "--auth-id", authID, "--user", "anna")

	ctx := context.Background()
	t.Run("client", func(t *testing.T) {
		c := headscale.New(hp.url, key, nil)
		if err := c.Health(ctx); err != nil {
			t.Fatal(err)
		}
		v, err := c.Version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := headscale.CheckSupported(v); err != nil {
			t.Fatal(err)
		}
		nodes, err := c.Nodes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes) != 1 || nodes[0].DisplayName() != "laptop" || nodes[0].User.Name != "anna" {
			t.Fatalf("nodes = %+v", nodes)
		}
		if nodes[0].ExpiresAt() != nil {
			t.Errorf("CLI-registered node should not expire, got %v", nodes[0].ExpiresAt())
		}
		users, err := c.Users(ctx)
		if err != nil || len(users) != 1 || users[0].Name != "anna" {
			t.Fatalf("users = %+v, %v", users, err)
		}
		keys, err := c.APIKeys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, k := range keys {
			if k.Matches(key) {
				found = true
				if k.Expiration == nil || time.Until(*k.Expiration) < 89*24*time.Hour {
					t.Errorf("key expiration = %v", k.Expiration)
				}
			}
		}
		if !found {
			t.Errorf("our key is not in %+v", keys)
		}
		bad := headscale.New(hp.url, "hskey-api-nope-nope", nil)
		if _, err := bad.Nodes(ctx); err != headscale.ErrUnauthorized {
			t.Errorf("wrong key: %v", err)
		}
	})

	t.Run("setup and machines", func(t *testing.T) {
		const addr = "127.0.0.1:47800"
		dir := t.TempDir()
		store := &secret.Memory{}
		poller := live.New(time.Second)
		s, err := server.New(server.Options{ListenAddr: addr, ConfigDir: dir, Secrets: store, Poller: poller})
		if err != nil {
			t.Fatal(err)
		}
		do := func(method, target string, body io.Reader, cookie *http.Cookie) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, target, body)
			r.Host = addr
			if method == http.MethodPost {
				r.Header.Set("Origin", "http://"+addr)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			if cookie != nil {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			return w
		}

		lu, _ := url.Parse(s.LaunchURL())
		w := do(http.MethodGet, lu.RequestURI(), nil, nil)
		cookies := w.Result().Cookies()
		if w.Code != http.StatusSeeOther || len(cookies) != 1 {
			t.Fatalf("auth: %d", w.Code)
		}
		cookie := cookies[0]

		form := url.Values{"server": {hp.url.String()}, "api_key": {key}}
		w = do(http.MethodPost, "/setup", strings.NewReader(form.Encode()), cookie)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("setup: %d\n%s", w.Code, w.Body)
		}
		if cfg, _ := config.Load(dir); cfg.Server != hp.url.String() {
			t.Errorf("saved server = %q", cfg.Server)
		}
		poller.Poll(ctx)
		snap := poller.Snapshot()
		if snap.Err != nil || snap.Version != "v0.29.8" || snap.APIKey == nil {
			t.Fatalf("snapshot: err=%v version=%q key=%v", snap.Err, snap.Version, snap.APIKey)
		}

		w = do(http.MethodGet, "/machines", nil, cookie)
		body := w.Body.String()
		for _, want := range []string{"laptop", "anna", "100.64.0.1", "1 machine · 0 online", "headscale v0.29.8 · live"} {
			if !strings.Contains(body, want) {
				t.Errorf("/machines lacks %q", want)
			}
		}

		// A node added on the server shows up after the next poll.
		hp.cli(t, "debug", "create-node", "--name", "phone", "--user", "anna", "--key", authID[:37]+"2")
		hp.cli(t, "auth", "register", "--auth-id", authID[:37]+"2", "--user", "anna")
		before := snap.Gen
		poller.Poll(ctx)
		if after := poller.Snapshot(); after.Gen == before || len(after.Nodes) != 2 {
			t.Fatalf("new node not noticed: gen %d→%d, %d nodes", before, after.Gen, len(after.Nodes))
		}
		w = do(http.MethodGet, "/machines/rows?q=phone", nil, cookie)
		if b := w.Body.String(); !strings.Contains(b, "phone") || strings.Contains(b, ">laptop<") {
			t.Errorf("filtered rows:\n%s", b)
		}
	})
}
