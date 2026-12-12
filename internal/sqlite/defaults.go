package sqlite

import (
	"net/url"
	"strings"
)

// mattnDefaults are the settings that mattn/go-sqlite3 used when a DSN did
// not set them, as modernc.org/sqlite DSN parameters.
//
//   - _time_format=sqlite writes a time.Time as
//     "2006-01-02 15:04:05.999999999-07:00", the first format of
//     mattn/go-sqlite3's SQLiteTimestampFormats. Without it,
//     modernc.org/sqlite writes the format of time.Time.String. SQLite
//     compares and orders dates as text, so the dates in an existing
//     database and the dates of a query must have the same format.
//   - _busy_timeout=5000 waits up to 5 seconds for a locked database instead
//     of failing at once with SQLITE_BUSY.
var mattnDefaults = []struct{ key, value string }{
	{"_time_format", "sqlite"},
	{"_busy_timeout", "5000"},
}

// withMattnDefaults adds to dsn the settings of mattnDefaults that it does
// not set. A DSN whose parameters cannot be parsed is returned unchanged, and
// modernc.org/sqlite reports the error when it opens it.
func withMattnDefaults(dsn string) string {
	_, query, hasQuery := strings.Cut(dsn, "?")
	values, err := url.ParseQuery(query)
	if err != nil {
		return dsn
	}

	var added []string
	for _, d := range mattnDefaults {
		if !values.Has(d.key) {
			added = append(added, d.key+"="+d.value)
		}
	}
	if len(added) == 0 {
		return dsn
	}

	sep := "?"
	if hasQuery {
		sep = "&"
	}
	return dsn + sep + strings.Join(added, "&")
}
