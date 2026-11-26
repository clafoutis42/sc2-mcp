package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/clafoutis/scii-mcp/internal/usecase"
)

const (
	queryTimeout = 10 * time.Second
	maxQueryRows = 500
)

// openReadOnly opens the pool Query runs on: read-only at the file level
// (mode=ro) and at the connection level (query_only). It sees what the
// writer commits (WAL).
func openReadOnly(path string) (*sql.DB, error) {
	dsn, err := fileURI(path, "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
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
// timeout, returning at most 500 rows (Truncated when there were more).
// BLOBs are returned as strings. The statement must pass checkReadOnly.
func (x *Index) Query(ctx context.Context, q string) (usecase.QueryResult, error) {
	if err := checkReadOnly(q); err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query rejected: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	rows, err := x.ro.QueryContext(ctx, q)
	if err != nil {
		return usecase.QueryResult{}, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return usecase.QueryResult{}, err
	}
	res := usecase.QueryResult{Columns: cols, Rows: [][]any{}}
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
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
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
// It is one layer only: Query also runs on a mode=ro, query_only pool.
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
