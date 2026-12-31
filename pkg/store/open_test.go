package store

import (
	"database/sql"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortOpenTimeout stands in for openTimeout: long enough to connect, short
// enough for a test to outlast.
const shortOpenTimeout = time.Second

// logLines collects what open logs.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logLines) has(prefix string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.lines, func(s string) bool { return strings.HasPrefix(s, prefix) })
}

// openInBackground runs open with a short timeout; the result arrives on the
// returned channel.
func openInBackground(url string, logs *logLines) <-chan error {
	done := make(chan error, 1)
	go func() {
		st, err := open(url, shortOpenTimeout, 100*time.Millisecond, logs.logf)
		if err == nil {
			err = st.Close()
		}
		done <- err
	}()
	return done
}

// waitForWaiters waits until n sessions are blocked by the transaction holder.
func waitForWaiters(t *testing.T, db *sql.DB, holder *sql.Tx, n int) {
	t.Helper()
	var pid int
	if err := holder.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got int
		if err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sessions blocked, want %d", got, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// holdLock starts a transaction that runs stmt and keeps its locks until it
// is rolled back (at the latest when the test ends).
func holdLock(t *testing.T, db *sql.DB, stmt string) *sql.Tx {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.Exec(stmt); err != nil {
		t.Fatal(err)
	}
	return tx
}

// TestOpenWaitsForLocks: migrating outlasts the connect timeout, whether it
// waits for a table (held as by a backup or an older server) or for another
// server's migration, and says so in the log (issue #352).
func TestOpenWaitsForLocks(t *testing.T) {
	for name, tc := range map[string]struct{ lock, log string }{
		"table": {
			lock: `LOCK TABLE transactions IN ACCESS SHARE MODE`,
			log:  "store: migrating schema from version 1 to ",
		},
		"another migration": {
			lock: `SELECT pg_advisory_xact_lock(hashtext('expensetrackr.migrate.' || current_schema()))`,
			log:  "store: waiting for another server",
		},
	} {
		t.Run(name, func(t *testing.T) {
			url := testURL(t)
			buildV1(t, url)
			db := rawDB(t, url)
			holder := holdLock(t, db, tc.lock)

			logs := &logLines{}
			done := openInBackground(url, logs)
			waitForWaiters(t, db, holder, 1)
			select {
			case err := <-done:
				t.Fatalf("open returned while the lock was held: %v", err)
			case <-time.After(shortOpenTimeout + 200*time.Millisecond):
			}
			for _, want := range []string{tc.log, "store: still migrating after "} {
				if !logs.has(want) {
					t.Errorf("no log line starting %q in %q", want, logs.lines)
				}
			}
			if err := holder.Rollback(); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("open: %v", err)
			}
			if v := schemaVersion(t, url); v != SchemaVersion {
				t.Errorf("schema version = %d, want %d", v, SchemaVersion)
			}
		})
	}
}

// TestKilledMigrationLetsGo: when the server goes away while its migration
// waits for a lock, Postgres ends the session, so the migration does not stay
// queued ahead of the next server.
func TestKilledMigrationLetsGo(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	holder := holdLock(t, db, `LOCK TABLE transactions IN ACCESS SHARE MODE`)

	proxied, cut := cuttableProxy(t, url)
	done := openInBackground(proxied, &logLines{})
	waitForWaiters(t, db, holder, 1)
	cut()
	if err := <-done; err == nil {
		t.Fatal("open succeeded without a connection")
	}
	waitForWaiters(t, db, holder, 0)
}

// cuttableProxy forwards connections to the database at url. cut closes them
// all without telling Postgres anything first, as when a server is killed.
func cuttableProxy(t *testing.T, url string) (proxied string, cut func()) {
	t.Helper()
	u, err := neturl.Parse(url)
	if err != nil || u.Host == "" {
		t.Skip("the test database URL has no host to proxy")
	}
	target := u.Host
	if u.Port() == "" {
		target = net.JoinHostPort(u.Hostname(), "5432")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	closed := false
	cut = func() {
		mu.Lock()
		defer mu.Unlock()
		closed = true
		l.Close()
		for _, c := range conns {
			c.Close()
		}
	}
	t.Cleanup(cut)
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				client.Close()
				continue
			}
			mu.Lock()
			if closed {
				client.Close()
				server.Close()
			}
			conns = append(conns, client, server)
			mu.Unlock()
			go func() { _, _ = io.Copy(server, client) }()
			go func() { _, _ = io.Copy(client, server) }()
		}
	}()
	u.Host = l.Addr().String()
	return u.String(), cut
}
