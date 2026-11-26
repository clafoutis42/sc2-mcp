package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	msqlite "modernc.org/sqlite"
)

// rawROConn opens a fresh index and returns one raw connection of its
// read-only pool, without the attach limit (the statement check of Query
// is bypassed), plus the directory holding the index.
func rawROConn(t *testing.T) (*Index, *sql.Conn, string) {
	t.Helper()
	dir := t.TempDir()
	x, err := Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	conn, err := x.ro.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return x, conn, dir
}

// noNewFiles fails if dir holds anything but the index and its WAL files.
func noNewFiles(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if !slices.Contains([]string{"index.db", "index.db-wal", "index.db-shm"}, e.Name()) {
			t.Errorf("unexpected file %s created", e.Name())
		}
	}
}

func mustFail(t *testing.T, conn *sql.Conn, q string) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), q); err == nil {
		t.Errorf("%s: want error", q)
	}
}

func metaWritten(t *testing.T, x *Index) {
	t.Helper()
	var n int
	if err := x.db.QueryRow(`SELECT COUNT(*) FROM meta WHERE key = 'k'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("meta row written: n=%d err=%v", n, err)
	}
}

// A connection as Query gets it refuses the attach-then-write escape: with
// every layer but the statement check, nothing is created or written.
func TestReadOnlyPool_AttachEscapeBlocked(t *testing.T) {
	x, raw, dir := rawROConn(t)
	raw.Close()
	conn, err := x.roConn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	evil := filepath.Join(dir, "evil.db")
	for _, q := range []string{
		`PRAGMA query_only = 0`,
		`ATTACH DATABASE '` + evil + `' AS x`,
		`CREATE TABLE x.t (a)`,
		`INSERT INTO x.t VALUES (1)`,
		`VACUUM INTO '` + evil + `'`,
		`INSERT INTO meta(key, value) VALUES ('k', 'v')`,
		`SELECT * FROM pragma_query_only(0)`,
		`SELECT load_extension('/nonexistent')`,
		`SELECT readfile('/etc/hosts')`,
	} {
		mustFail(t, conn, q)
	}
	noNewFiles(t, dir)
	metaWritten(t, x)
	// The authorizer leaves reads alone.
	var n int
	if err := conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM pragma_table_info('games')`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("pragma_table_info: n=%d err=%v", n, err)
	}
}

// Each layer holds on its own.
func TestReadOnlyPool_LayersIndependently(t *testing.T) {
	ctx := context.Background()
	dropAuthorizer := func(t *testing.T, conn *sql.Conn) {
		t.Helper()
		if err := conn.Raw(func(dc any) error { return dc.(msqlite.AuthorizerRegisterer).RegisterAuthorizer(nil) }); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("authorizer", func(t *testing.T) {
		x, conn, dir := rawROConn(t) // no attach limit applied yet
		mustFail(t, conn, `ATTACH DATABASE '`+filepath.Join(dir, "evil.db")+`' AS x`)
		mustFail(t, conn, `PRAGMA query_only = 0`)
		mustFail(t, conn, `INSERT INTO meta(key, value) VALUES ('k', 'v')`)
		noNewFiles(t, dir)
		metaWritten(t, x)
	})
	t.Run("attach limit", func(t *testing.T) {
		_, conn, dir := rawROConn(t)
		dropAuthorizer(t, conn)
		if err := limitAttached(conn); err != nil {
			t.Fatal(err)
		}
		mustFail(t, conn, `ATTACH DATABASE '`+filepath.Join(dir, "evil.db")+`' AS x`)
		noNewFiles(t, dir)
	})
	t.Run("query_only and mode=ro", func(t *testing.T) {
		x, conn, _ := rawROConn(t)
		dropAuthorizer(t, conn)
		mustFail(t, conn, `INSERT INTO meta(key, value) VALUES ('k', 'v')`) // query_only
		if _, err := conn.ExecContext(ctx, `PRAGMA query_only = 0`); err != nil {
			t.Fatal(err)
		}
		mustFail(t, conn, `INSERT INTO meta(key, value) VALUES ('k', 'v')`) // mode=ro
		metaWritten(t, x)
	})
}
