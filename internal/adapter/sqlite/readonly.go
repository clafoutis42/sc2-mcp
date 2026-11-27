package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/clafoutis/scii-mcp/internal/usecase"
	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	queryTimeout = 10 * time.Second
	maxQueryRows = 500
	// maxValueBytes is SQLITE_LIMIT_LENGTH on the read-only pool: no string
	// or blob (hence no result cell) can exceed it.
	maxValueBytes = 1_000_000
	// maxQueryBytes caps a result's approximate serialized size: rows stop
	// (Truncated) before the one that would exceed it.
	maxQueryBytes = 200_000
)

// The read-only pool is guarded in layers, each holding on its own:
//   - mode=ro (URI): the main database file is opened read-only, so no
//     write to it can succeed. It does not cover attached databases.
//   - query_only (pragma): every statement that SQLite does not consider
//     read-only fails. ATTACH counts as read-only and the pragma can be
//     switched off again, so it is not enough alone.
//   - readOnlyAuthorizer (installed on every connection by the pool's
//     driver): only SELECT, reads, recursive CTEs, functions other than
//     bannedFuncs and the infoPragmas compile; ATTACH, DETACH, every other
//     PRAGMA (so query_only cannot be turned off), writes, DDL and
//     transactions are denied.
//   - SQLITE_LIMIT_ATTACHED = 0 (set by roConn before each use): ATTACH
//     fails, so no other file can be created or written.
//   - SQLITE_LIMIT_LENGTH = maxValueBytes (also set by roConn): no value
//     can grow beyond 1 MB, so a query cannot build a huge cell.
//
// checkReadOnly adds a lexical check in front of all of these.

// infoPragmas are the schema-introspection pragmas allowed as table-valued
// functions (e.g. pragma_table_info('games')); none of them can set anything.
var infoPragmas = map[string]bool{
	"table_info": true, "table_xinfo": true, "table_list": true,
	"index_list": true, "index_info": true, "index_xinfo": true, "foreign_key_list": true,
}

// readOnlyAuthorizer allows only what a SELECT needs.
func readOnlyAuthorizer(action msqlite.AuthorizerActionCode, arg1, arg2, _, _ string) msqlite.AuthorizerReturnCode {
	switch action {
	case msqlite.AuthSelect, msqlite.AuthRead, msqlite.AuthRecursive:
		return msqlite.AuthorizerOK
	case msqlite.AuthFunction: // arg2 is the function name
		if !bannedFuncs[strings.ToLower(arg2)] {
			return msqlite.AuthorizerOK
		}
	case msqlite.AuthPragma: // arg1 is the pragma name
		if infoPragmas[strings.ToLower(arg1)] {
			return msqlite.AuthorizerOK
		}
	}
	return msqlite.AuthorizerDeny
}

// roConnector opens the read-only pool's connections through a private
// driver whose hook installs readOnlyAuthorizer on each of them.
type roConnector struct {
	d   *msqlite.Driver
	dsn string
}

func (c roConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.d.Open(c.dsn)
}

func (c roConnector) Driver() driver.Driver { return c.d }

// openReadOnly opens the pool Query runs on (see the layers above). It sees
// what the writer commits (WAL).
func openReadOnly(path string) (*sql.DB, error) {
	dsn, err := fileURI(path, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	d := &msqlite.Driver{}
	d.RegisterConnectionHook(func(c msqlite.ExecQuerierContext, _ string) error {
		r, ok := c.(msqlite.AuthorizerRegisterer)
		if !ok {
			return fmt.Errorf("sqlite driver connection %T has no authorizer", c)
		}
		return r.RegisterAuthorizer(readOnlyAuthorizer)
	})
	db := sql.OpenDB(roConnector{d: d, dsn: dsn})
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// limitAttached forbids ATTACH on conn (SQLITE_LIMIT_ATTACHED = 0).
func limitAttached(conn *sql.Conn) error {
	_, err := msqlite.Limit(conn, sqlite3.SQLITE_LIMIT_ATTACHED, 0)
	return err
}

// limitLength caps any string or blob on conn at maxValueBytes.
func limitLength(conn *sql.Conn) error {
	_, err := msqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, maxValueBytes)
	return err
}

// roConn returns a read-only pool connection with ATTACH forbidden and
// values capped at maxValueBytes. The caller closes it.
func (x *Index) roConn(ctx context.Context) (*sql.Conn, error) {
	conn, err := x.ro.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if err := limitAttached(conn); err != nil {
		conn.Close()
		return nil, err
	}
	if err := limitLength(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// fileURI returns the SQLite URI DSN of path with the given query. The path
// is percent-encoded so that '?', '#' and '%' in it survive.
func fileURI(path, query string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return "file:" + (&url.URL{Path: abs}).EscapedPath() + "?" + query, nil
}

// Query runs one read-only statement on the read-only pool, with a 10 s
// timeout, returning at most 500 rows and about 200 KB of values
// (Truncated when there were more); no value exceeds 1 MB (error).
// BLOBs are returned as strings. The statement must pass checkReadOnly.
func (x *Index) Query(ctx context.Context, q string) (usecase.QueryResult, error) {
	if err := checkReadOnly(q); err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query rejected: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	conn, err := x.roConn(ctx)
	if err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query: %w", err)
	}
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, q)
	if err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return usecase.QueryResult{}, err
	}
	res := usecase.QueryResult{Columns: cols, Rows: [][]any{}}
	size := 0
	for rows.Next() {
		if len(res.Rows) == maxQueryRows {
			res.Truncated = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return usecase.QueryResult{}, err
		}
		rowSize := 0
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
			if s, ok := vals[i].(string); ok {
				rowSize += len(s) + 2
			} else {
				rowSize += 16 // number, bool or null, generously
			}
		}
		if size+rowSize > maxQueryBytes {
			res.Truncated = true
			break
		}
		size += rowSize
		res.Rows = append(res.Rows, vals)
	}
	if err := rows.Err(); err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query: %w", err)
	}
	return res, nil
}

// Words rejected anywhere outside literals and quoted identifiers: they
// only appear in statements that change the database or its connection.
var bannedWords = map[string]bool{
	"ATTACH": true, "DETACH": true, "PRAGMA": true, "VACUUM": true,
	"INSERT": true, "UPDATE": true, "DELETE": true, "DROP": true, "CREATE": true,
	"ALTER": true, "REINDEX": true, "ANALYZE": true,
}

// Functions that load code or touch the filesystem; rejected when called.
var bannedFuncs = map[string]bool{
	"load_extension": true, "readfile": true, "writefile": true, "edit": true, "fts3_tokenizer": true,
}

type tokKind int

const (
	tokWord   tokKind = iota // bare identifier or keyword
	tokQuoted                // "quoted", `quoted` or [quoted] identifier (Text unquoted)
	tokString                // 'string literal'
	tokPunct                 // any other single character
)

type token struct {
	kind tokKind
	text string
}

// tokenize splits q into tokens, dropping whitespace and comments (an
// unterminated block comment runs to the end, as in SQLite).
func tokenize(q string) ([]token, error) {
	var toks []token
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case strings.HasPrefix(q[i:], "--"):
			if j := strings.IndexByte(q[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(q)
			}
		case strings.HasPrefix(q[i:], "/*"):
			if j := strings.Index(q[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(q)
			}
		case c == '\'' || c == '"' || c == '`' || c == '[':
			end := c
			if c == '[' {
				end = ']'
			}
			var b strings.Builder
			j := i + 1
			for {
				k := strings.IndexByte(q[j:], end)
				if k < 0 {
					return nil, fmt.Errorf("unterminated %c", c)
				}
				b.WriteString(q[j : j+k])
				j += k + 1
				// A doubled quote is an escaped quote ([...] has no escape).
				if c != '[' && j < len(q) && q[j] == end {
					b.WriteByte(end)
					j++
					continue
				}
				break
			}
			kind := tokQuoted
			if c == '\'' {
				kind = tokString
			}
			toks = append(toks, token{kind, b.String()})
			i = j
		case isWordByte(c):
			j := i
			for j < len(q) && isWordByte(q[j]) {
				j++
			}
			toks = append(toks, token{tokWord, q[i:j]})
			i = j
		default:
			toks = append(toks, token{tokPunct, string(c)})
			i++
		}
	}
	return toks, nil
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// checkReadOnly accepts a single SELECT or WITH statement (comments
// ignored, one trailing ';' allowed) that uses no banned word or function.
// It is the first layer only; see the read-only pool layers above.
func checkReadOnly(q string) error {
	toks, err := tokenize(q)
	if err != nil {
		return err
	}
	for i, t := range toks {
		if t.kind == tokPunct && t.text == ";" {
			if i != len(toks)-1 {
				return errors.New("only one statement is allowed")
			}
			toks = toks[:i]
		}
	}
	if len(toks) == 0 {
		return errors.New("empty statement")
	}
	if first := strings.ToUpper(toks[0].text); toks[0].kind != tokWord || first != "SELECT" && first != "WITH" {
		return errors.New("only SELECT or WITH statements are allowed")
	}
	for i, t := range toks {
		next := token{kind: tokPunct}
		if i+1 < len(toks) {
			next = toks[i+1]
		}
		up := strings.ToUpper(t.text)
		switch {
		case t.kind == tokWord && bannedWords[up]:
			return fmt.Errorf("%s is not allowed", up)
		case t.kind == tokWord && up == "REPLACE" && next.kind == tokWord && strings.EqualFold(next.text, "INTO"):
			return errors.New("REPLACE INTO is not allowed")
		case (t.kind == tokWord || t.kind == tokQuoted) && bannedFuncs[strings.ToLower(t.text)] && next.kind == tokPunct && next.text == "(":
			return fmt.Errorf("function %s is not allowed", strings.ToLower(t.text))
		}
	}
	return nil
}
