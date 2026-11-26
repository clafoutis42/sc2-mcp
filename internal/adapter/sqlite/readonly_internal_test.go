package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// The read-only connection refuses writes on its own, even when the
// statement check is bypassed and query_only is switched off.
func TestReadOnlyConnection_RefusesWrites(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	ctx := context.Background()
	conn, err := x.ro.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('k', 'v')`); err == nil {
		t.Fatal("write with query_only on: want error")
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA query_only = 0`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('k', 'v')`); err == nil {
		t.Fatal("write on a mode=ro connection: want error")
	}
	var n int
	if err := x.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM meta WHERE key = 'k'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("meta row written: n=%d err=%v", n, err)
	}
}
