package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"

	"github.com/gin-gonic/gin"
)

// dbProxy stands between the store and Postgres, so that a test can make the
// database stop answering (freeze) or go away (stop).
type dbProxy struct {
	ln    net.Listener
	gate  sync.RWMutex // write-locked while frozen
	mu    sync.Mutex
	conns []net.Conn
}

// newDBProxy returns a proxy to the database at dbURL, and the URL through it.
func newDBProxy(t *testing.T, dbURL string) (*dbProxy, string) {
	t.Helper()
	u, err := url.Parse(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	upstream := u.Host
	if u.Port() == "" {
		upstream = net.JoinHostPort(u.Hostname(), "5432")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &dbProxy{ln: ln}
	t.Cleanup(p.stop)
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", upstream)
			if err != nil {
				client.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, client, server)
			p.mu.Unlock()
			go p.forward(server, client)
			go func() { _, _ = io.Copy(client, server) }()
		}
	}()
	u.Host = ln.Addr().String()
	return p, u.String()
}

func (p *dbProxy) forward(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		p.gate.RLock()
		_, werr := dst.Write(buf[:n])
		p.gate.RUnlock()
		if err != nil || werr != nil {
			return
		}
	}
}

func (p *dbProxy) freeze() { p.gate.Lock() }
func (p *dbProxy) thaw()   { p.gate.Unlock() }

func (p *dbProxy) stop() {
	p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.Close()
	}
}

// readyServer is a router whose store reaches the database through a dbProxy,
// with a clock the test moves and the log captured. Not parallel: it replaces
// the default logger.
func readyServer(t *testing.T) (h http.Handler, p *dbProxy, expire func(), logs *bytes.Buffer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	p, dbURL := newDBProxy(t, storetest.URL(t))
	st, err := store.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	logs = &bytes.Buffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	var ahead atomic.Int64
	start := time.Now()
	s := &Server{Store: st, Commit: "0123abc", Clock: func() time.Time { return start.Add(time.Duration(ahead.Load())) }}
	return s.Router(), p, func() { ahead.Add(int64(readyTTL)) }, logs
}

const (
	readyBody    = `{"status":"ok","commit":"0123abc"}`
	notReadyBody = `{"status":"unavailable","commit":"0123abc","error":"database unavailable"}`
)

func checkReady(t *testing.T, h http.Handler, req *http.Request, code int, body string) {
	t.Helper()
	if req == nil {
		req = httptest.NewRequest(http.MethodGet, "/api/readyz", nil)
	}
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	if rec.Code != code || rec.Body.String() != body {
		t.Errorf("readyz: %d %s, want %d %s", rec.Code, rec.Body, code, body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if d := time.Since(start); d > readyTimeout+3*time.Second {
		t.Errorf("readyz took %v", d)
	}
}

func TestReadyDatabaseGone(t *testing.T) {
	h, p, expire, logs := readyServer(t)
	checkReady(t, h, nil, http.StatusOK, readyBody)
	p.stop()
	checkReady(t, h, nil, http.StatusOK, readyBody) // the result is still fresh
	expire()
	checkReady(t, h, nil, http.StatusServiceUnavailable, notReadyBody)
	if !strings.Contains(logs.String(), "readiness check failed") || !strings.Contains(logs.String(), "error=") {
		t.Errorf("the failure is not logged: %q", logs)
	}
}

// A database that accepts connections but never answers: the check gives up
// after readyTimeout, everyone waiting shares that one check, and credentials
// aren't looked up (that would wait on the database without a limit).
func TestReadyDatabaseHangs(t *testing.T) {
	h, p, expire, logs := readyServer(t)
	checkReady(t, h, nil, http.StatusOK, readyBody)
	p.freeze()
	frozen := true
	defer func() {
		if frozen {
			p.thaw()
		}
	}()
	expire()

	start := time.Now()
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodGet, "/api/readyz", nil)
			req.Header.Set("Authorization", "Bearer ext_not-a-token")
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "not-a-session"})
			checkReady(t, h, req, http.StatusServiceUnavailable, notReadyBody)
		})
	}
	wg.Wait()
	if d := time.Since(start); d < readyTimeout || d > 5*readyTimeout {
		t.Errorf("30 requests took %v, want one check of %v", d, readyTimeout)
	}
	if n := strings.Count(logs.String(), "readiness check failed"); n != 1 {
		t.Errorf("%d checks ran, want 1: %s", n, logs)
	}

	p.thaw()
	frozen = false
	expire()
	checkReady(t, h, nil, http.StatusOK, readyBody)
}

// A caller that hangs up doesn't leave a failure behind for the others.
func TestReadyCallerGone(t *testing.T) {
	h, _, _, _ := readyServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/readyz", nil).WithContext(ctx)
	checkReady(t, h, req, http.StatusOK, readyBody)
}

// Wrong credentials don't matter, and HEAD answers like GET. (The recorder keeps
// the body that a real server drops from a HEAD response.)
func TestReadyIgnoresCredentials(t *testing.T) {
	h, _, _, _ := readyServer(t)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/api/readyz", nil)
		req.Header.Set("Authorization", "Bearer ext_not-a-token")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "not-a-session"})
		checkReady(t, h, req, http.StatusOK, readyBody)
	}
}

func TestReadyUnknownCommit(t *testing.T) {
	srv := newTestServer(t)
	rec, body := do(t, srv, "GET", "/api/readyz", "")
	if rec.Code != http.StatusOK || body["commit"] != "unknown" {
		t.Errorf("readyz: %d %s", rec.Code, rec.Body)
	}
}
