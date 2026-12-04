// Command hsadmin-desk is a desktop admin UI for headscale. It serves a local
// web UI on loopback and opens it in the default browser.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/nanosonde/hsadmin-desk/internal/config"
	"github.com/nanosonde/hsadmin-desk/internal/headscale"
	"github.com/nanosonde/hsadmin-desk/internal/launcher"
	"github.com/nanosonde/hsadmin-desk/internal/live"
	"github.com/nanosonde/hsadmin-desk/internal/secret"
	"github.com/nanosonde/hsadmin-desk/internal/server"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	listen := flag.String("listen", "127.0.0.1:47800", "loopback address to serve the UI on")
	configDir := flag.String("config-dir", "", "configuration directory (default: the user's config directory)")
	noBrowser := flag.Bool("no-browser", false, "do not open a browser; print the sign-in URL instead")
	poll := flag.Duration("poll", 5*time.Second, "how often to ask headscale for changes")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("hsadmin-desk %s (headscale %s.x, %s)\n", version, headscale.SupportedSeries, runtime.Version())
		return
	}
	if err := run(*listen, *configDir, *noBrowser, *poll); err != nil {
		launcher.Fatal(err)
	}
}

func run(listen, configDirFlag string, noBrowser bool, poll time.Duration) error {
	if poll < time.Second {
		return errors.New("-poll must be at least 1s")
	}
	if err := checkLoopback(listen); err != nil {
		return err
	}
	dir, err := config.Dir(configDirFlag)
	if err != nil {
		return err
	}
	if err := config.Ensure(dir); err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// A second start hands over to the running instance.
	ctx := context.Background()
	if u, err := launcher.AskRunning(ctx, dir); err == nil {
		fmt.Println("hsadmin-desk is already running:", u)
		if !noBrowser {
			return launcher.OpenBrowser(u)
		}
		return nil
	} else if !errors.Is(err, launcher.ErrNoInstance) {
		log.Warn("ignoring instance file", "err", err)
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("cannot listen on %s (is another program using the port? try -listen 127.0.0.1:47801): %w", listen, err)
	}
	addr := ln.Addr().String()

	var store secret.Store = secret.Keyring{}
	if k := os.Getenv("HSADMIN_DESK_API_KEY"); k != "" {
		store = secret.Env{Key: k}
		log.Info("using the API key from HSADMIN_DESK_API_KEY")
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	poller := live.New(poll)
	control := randomSecret()
	srv, err := server.New(server.Options{
		ListenAddr:    addr,
		ConfigDir:     dir,
		Secrets:       store,
		Poller:        poller,
		PollInterval:  poll,
		HTTPClient:    headscale.NewHTTPClient(),
		ControlSecret: control,
		Logger:        log,
	})
	if err != nil {
		return err
	}
	if err := srv.Connect(); err != nil {
		log.Warn("saved connection not usable; open setup", "err", err)
	}
	go poller.Run(ctx)

	if err := launcher.Write(dir, launcher.Instance{PID: os.Getpid(), URL: "http://" + addr, Control: control}); err != nil {
		return err
	}
	defer launcher.Remove(dir, control)

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()

	u := srv.LaunchURL()
	fmt.Printf("hsadmin-desk %s is running on http://%s\nSign-in link (valid once, for 2 minutes): %s\nPress Ctrl+C to stop.\n", version, addr, u)
	if !noBrowser {
		if err := launcher.OpenBrowser(u); err != nil {
			log.Warn("could not open the browser; open the link above yourself", "err", err)
		}
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdownCtx); err != nil {
		_ = hs.Close()
	}
	return nil
}

// checkLoopback refuses any listen address that is not loopback: the UI has
// full admin rights over the tailnet.
func checkLoopback(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("-listen %q: %w", listen, err)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("-listen %q refused: only loopback IP addresses such as 127.0.0.1 are allowed", listen)
	}
	return nil
}

func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", b)
}
