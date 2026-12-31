// Command server runs the expense-logging web service.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/nutmos/expensetrackr/pkg/api"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/posting"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/web"
)

// shutdownTimeout bounds how long in-flight requests get to finish on SIGINT/SIGTERM.
const shutdownTimeout = 5 * time.Second

// HTTP server timeouts (issue #83), so slow or idle clients can't hold
// connections and goroutines forever.
const (
	// readHeaderTimeout: time to send the request headers.
	readHeaderTimeout = 10 * time.Second
	// readTimeout: time to send the whole request, including a bulk import
	// body (up to 2 MiB).
	readTimeout = time.Minute
	// writeTimeout: time from the end of the request headers to the end of
	// the response. It must stay well above api.DefaultBulkFXTimeout, since a
	// bulk import first fetches rates and then writes up to 500 rows.
	writeTimeout = 2 * time.Minute
	// idleTimeout: how long a keep-alive connection may wait for its next request.
	idleTimeout = 2 * time.Minute
)

// newHTTPServer returns the server for addr with the timeouts above.
func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// startBackground runs run in its own goroutine. stop cancels its context and
// waits for it to return.
func startBackground(run func(context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == resetPasswordCmd {
		os.Exit(runResetPassword(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	addr := flag.String("addr", helper.EnvOr("EXPENSE_ADDR", "127.0.0.1:8080"), "listen address (env EXPENSE_ADDR); use :8080 to listen on all interfaces")
	dbURL := flag.String("database-url", helper.EnvOr("EXPENSE_DATABASE_URL", ""), "Postgres connection URL, e.g. postgres://user:pass@host:5432/db?sslmode=disable (env EXPENSE_DATABASE_URL; required)")
	fxURL := flag.String("fx-url", helper.EnvOr("EXPENSE_FX_URL", fx.DefaultBaseURL), "Frankfurter exchange-rate API base URL (env EXPENSE_FX_URL)")
	fxFallbackURL := flag.String("fx-fallback-url", helper.EnvOr("EXPENSE_FX_FALLBACK_URL", fx.DefaultFallbackURL), "currency-api base URL, asked for currencies Frankfurter (ECB) has no rate for (env EXPENSE_FX_FALLBACK_URL; empty = off)")
	trusted := flag.String("trusted-proxies", helper.EnvOr("EXPENSE_TRUSTED_PROXIES", ""), "comma-separated IPs/CIDR ranges of reverse proxies whose X-Real-IP/X-Forwarded-For and X-Forwarded-Proto headers are trusted, e.g. the Docker network Caddy runs on (env EXPENSE_TRUSTED_PROXIES; empty = none)")
	flag.Parse()

	proxies, err := api.ParseTrustedProxies(*trusted)
	if err != nil {
		// deploy/lightsail/deploy.sh looks for the start of this message and of the
		// ones below ("no database", "open store", "listen"): change them together.
		log.Fatalf("-trusted-proxies: %v", err)
	}

	if *dbURL == "" {
		log.Fatal("no database: set -database-url or EXPENSE_DATABASE_URL (make db-up starts a local Postgres; see docs/getting-started.md)")
	}
	st, err := store.Open(*dbURL)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	commit := buildCommit(revision, debug.ReadBuildInfo)
	rates := &fx.Client{BaseURL: *fxURL, FallbackURL: *fxFallbackURL, Cache: st}
	srv := newHTTPServer(*addr, (&api.Server{Store: st, Static: web.Static(), FX: rates, TrustedProxies: proxies, Commit: commit}).Router())

	go func() {
		log.Printf("expense-service (commit %s) listening on http://%s", cmp.Or(commit, "unknown"), *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	// Posts due planned transactions; stopped before st is closed.
	stopPosting := startBackground((&posting.Job{Poster: posting.Poster{Store: st, FX: rates}}).Run)
	defer stopPosting()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Print("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
