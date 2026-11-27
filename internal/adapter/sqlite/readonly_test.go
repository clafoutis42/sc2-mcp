package sqlite_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

func queryFixture(t *testing.T) (*sqlite.Index, string) {
	t.Helper()
	idx, path := open(t)
	ms, snaps, sigs, eng := children()
	if err := idx.Upsert(context.Background(), game("g1", day(1), "A", domain.RaceZerg, "B", domain.RaceTerran), ms, snaps, sigs, eng); err != nil {
		t.Fatal(err)
	}
	return idx, path
}

func query(t *testing.T, idx *sqlite.Index, q string) usecase.QueryResult {
	t.Helper()
	res, err := idx.Query(context.Background(), q)
	if err != nil {
		t.Fatalf("Query(%q): %v", q, err)
	}
	return res
}

// dbFiles returns the content of the database file and its WAL.
func dbFiles(t *testing.T, path string) [][]byte {
	t.Helper()
	var out [][]byte
	for _, p := range []string{path, path + "-wal"} {
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}

func TestQuery_RejectsWrites(t *testing.T) {
	idx, path := queryFixture(t)
	before := dbFiles(t, path)
	attached := path + ".attached"
	for _, q := range []string{
		"DELETE FROM games",
		"delete from games;",
		"UPDATE games SET map = 'x'",
		"INSERT INTO meta VALUES ('k', 'v')",
		"DROP TABLE games",
		"CREATE TABLE t (x)",
		"SELECT 1; DROP TABLE games",
		"SELECT 1; DROP TABLE games;",
		"SELECT 1;;",
		"SELECT ';'; DELETE FROM games",
		`SELECT "a;b"; DELETE FROM games`,
		"SELECT 1 -- comment\n; DELETE FROM games",
		"/* SELECT */ DELETE FROM games",
		"-- SELECT\nDELETE FROM games",
		"PRAGMA writable_schema=1",
		"pragma query_only = 0",
		"SELECT * FROM games WHERE 1 = 1 AND pragma",
		"VACUUM",
		"VACUUM INTO '" + attached + "'",
		"ATTACH DATABASE '" + attached + "' AS x",
		"DETACH DATABASE main",
		"WITH x AS (ATTACH DATABASE '" + attached + "' AS y) SELECT 1",
		"WITH x AS (SELECT 1) ATTACH '" + attached + "' AS y",
		"WITH x AS (SELECT 1) DELETE FROM games",
		"WITH x AS (SELECT 1) INSERT INTO meta VALUES ('k', 'v')",
		"WITH x AS (SELECT 1) REPLACE INTO meta VALUES ('k', 'v')",
		"SELECT load_extension('/tmp/evil')",
		"SELECT LOAD_EXTENSION ( '/tmp/evil' )",
		`SELECT "load_extension"('/tmp/evil')`,
		"SELECT load_extension/**/('/tmp/evil')",
		"SELECT readfile('/etc/passwd')",
		"SELECT writefile('" + attached + "', 'x')",
		"SELECT edit('x')",
		"SELECT fts3_tokenizer('simple')",
		"EXPLAIN SELECT 1",
		"VALUES (1)",
		"",
		"   ;  ",
		"-- only a comment",
		"SELECT 'unterminated",
	} {
		// Rejected by the statement check, before reaching SQLite.
		if res, err := idx.Query(context.Background(), q); err == nil || !strings.Contains(err.Error(), "query rejected") {
			t.Errorf("Query(%q) = %+v, %v; want a rejection", q, res, err)
		}
	}
	if _, err := os.Stat(attached); !os.IsNotExist(err) {
		t.Fatalf("attached/written file exists: %v", err)
	}
	if after := dbFiles(t, path); !reflect.DeepEqual(before, after) {
		t.Fatal("database files changed after rejected queries")
	}
	if res := query(t, idx, "SELECT COUNT(*) FROM games"); res.Rows[0][0] != int64(1) {
		t.Fatalf("games count = %v", res.Rows[0][0])
	}
}

func TestQuery_AllowsSelects(t *testing.T) {
	idx, _ := queryFixture(t)
	for _, q := range []string{
		"SELECT 1",
		"select 1;",
		"  -- leading comment\n /* block */ SELECT 1 ; -- trailing comment",
		"SELECT 'DROP TABLE games; ATTACH x' AS s",
		`SELECT 1 AS "pragma; delete"`,
		"SELECT replace(map, 'LE', '') FROM games",
		"SELECT * FROM pragma_table_info('games')",
		"SELECT [update] FROM (SELECT 1 AS [update])",
	} {
		query(t, idx, q)
	}
	for _, q := range idx.Schema().Examples {
		query(t, idx, q)
	}
}

func TestQuery_AllowsCTE(t *testing.T) {
	idx, _ := queryFixture(t)
	res := query(t, idx, `WITH mine AS (SELECT game_id, name FROM players WHERE player_id = 1)
		SELECT g.id, m.name, g.duration_s FROM games g JOIN mine m ON m.game_id = g.id`)
	want := usecase.QueryResult{Columns: []string{"id", "name", "duration_s"}, Rows: [][]any{{"g1", "A", 600.0}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("got %+v, want %+v", res, want)
	}
}

func TestQuery_RowCap(t *testing.T) {
	idx, _ := queryFixture(t)
	res := query(t, idx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 600) SELECT i FROM n`)
	if len(res.Rows) != 500 || !res.Truncated || res.Rows[499][0] != int64(500) {
		t.Fatalf("%d rows, truncated %v", len(res.Rows), res.Truncated)
	}
	res = query(t, idx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) SELECT i FROM n`)
	if len(res.Rows) != 500 || res.Truncated {
		t.Fatalf("exactly 500: %d rows, truncated %v", len(res.Rows), res.Truncated)
	}
}

func TestQuery_SemicolonInString(t *testing.T) {
	idx, _ := queryFixture(t)
	res := query(t, idx, "SELECT ';' AS s, 'it''s; fine' AS t;")
	if !reflect.DeepEqual(res.Rows, [][]any{{";", "it's; fine"}}) {
		t.Fatalf("rows = %v", res.Rows)
	}
}

func TestQuery_ValueTypes(t *testing.T) {
	idx, _ := queryFixture(t)
	res := query(t, idx, "SELECT x'414243' AS b, NULL AS n, 1.5 AS f, 2 AS i, 'txt' AS s")
	want := [][]any{{"ABC", nil, 1.5, int64(2), "txt"}}
	if !reflect.DeepEqual(res.Rows, want) || !reflect.DeepEqual(res.Columns, []string{"b", "n", "f", "i", "s"}) {
		t.Fatalf("got %#v %v", res.Rows, res.Columns)
	}
}

func TestQuery_ReportsSQLErrors(t *testing.T) {
	idx, _ := queryFixture(t)
	_, err := idx.Query(context.Background(), "SELECT nope FROM games")
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
}

func TestQuery_SeesCommittedWrites(t *testing.T) {
	idx, _ := open(t)
	ctx := context.Background()
	if res := query(t, idx, "SELECT COUNT(*) FROM games"); res.Rows[0][0] != int64(0) {
		t.Fatalf("empty index count = %v", res.Rows[0][0])
	}
	if err := idx.Upsert(ctx, game("g1", day(1), "A", domain.RaceZerg, "B", domain.RaceTerran), nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if res := query(t, idx, "SELECT id FROM games"); !reflect.DeepEqual(res.Rows, [][]any{{"g1"}}) {
		t.Fatalf("after upsert rows = %v", res.Rows)
	}
}

func TestQuery_Timeout(t *testing.T) {
	idx, _ := queryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := idx.Query(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT COUNT(*) FROM n`)
	if err == nil {
		t.Fatal("endless query: want error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("cancellation took %v", d)
	}
}

func TestQuery_PathWithSpecialChars(t *testing.T) {
	path := t.TempDir() + "/we?ird #dir%20/index.db"
	idx, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if res := query(t, idx, "SELECT COUNT(*) FROM games"); res.Rows[0][0] != int64(0) {
		t.Fatalf("count = %v", res.Rows[0][0])
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// Oversized values never come back whole: a cell beyond SQLITE_LIMIT_LENGTH
// fails, and rows stop (truncated) once the response reaches its size cap.
func TestQuery_SizeLimits(t *testing.T) {
	idx, _ := queryFixture(t)
	res, err := idx.Query(context.Background(), "SELECT hex(randomblob(2000000))")
	if err == nil {
		size := 0
		for _, r := range res.Rows {
			for _, v := range r {
				if s, ok := v.(string); ok {
					size += len(s)
				}
			}
		}
		if size > 1_000_000 || !res.Truncated {
			t.Fatalf("4 MB cell: got %d bytes, truncated=%v; want an error or truncated", size, res.Truncated)
		}
	}
	// 100 rows of 10 KB: ~1 MB total, cut near 200 KB.
	res = query(t, idx, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 100) SELECT i, hex(randomblob(5000)) FROM n")
	size := 0
	for _, r := range res.Rows {
		size += len(r[1].(string))
	}
	if !res.Truncated || size > 200_000 || len(res.Rows) < 10 {
		t.Fatalf("got %d rows, %d bytes, truncated=%v; want truncated near 200 KB", len(res.Rows), size, res.Truncated)
	}
}
