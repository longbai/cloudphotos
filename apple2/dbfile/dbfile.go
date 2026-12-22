// Package dbfile opens SQLite files with portable URI escaping and busy timeouts.
package dbfile

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

func uri(path string, writable bool) string {
	if len(path) > 2 && path[1] == ':' {
		path = "/" + strings.ReplaceAll(path, "\\", "/")
	}
	mode := "ro&_pragma=query_only(1)"
	if writable {
		mode = "rwc"
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(3000)&_pragma=trusted_schema(0)"}
	return u.String()
}

// Open uses read-only mode unless the caller opts into creating a writable database.
func Open(path string, writable bool) (*sql.DB, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", uri(filepath.ToSlash(p), writable))
}

// OpenSnapshotSource keeps the original read-only while allowing VACUUM INTO.
func OpenSnapshotSource(path string) (*sql.DB, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", strings.Replace(uri(filepath.ToSlash(p), false), "&_pragma=query_only(1)", "", 1))
}
