package sqlite

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestWithMattnDefaults(t *testing.T) {
	tests := []struct{ dsn, want string }{
		{"umono.db", "umono.db?_time_format=sqlite&_busy_timeout=5000"},
		{":memory:", ":memory:?_time_format=sqlite&_busy_timeout=5000"},
		{"umono.db?_txlock=immediate", "umono.db?_txlock=immediate&_time_format=sqlite&_busy_timeout=5000"},
		{"umono.db?_time_format=datetime", "umono.db?_time_format=datetime&_busy_timeout=5000"},
		{"umono.db?_busy_timeout=100&_time_format=sqlite", "umono.db?_busy_timeout=100&_time_format=sqlite"},
		{"umono.db?%zz", "umono.db?%zz"},
	}
	for _, tt := range tests {
		if got := WithMattnDefaults(tt.dsn); got != tt.want {
			t.Errorf("WithMattnDefaults(%q) = %q, want %q", tt.dsn, got, tt.want)
		}
	}
}

// openMemory opens an in-memory database. Every connection to ":memory:" is
// a new database, so the pool keeps one connection.
func openMemory(t *testing.T, config *gorm.Config) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(Open(":memory:"), config)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	return db
}

// Open waits for a locked database and writes dates as mattn/go-sqlite3 did.
func TestOpenUsesTheDefaultsOfMattnSQLite3(t *testing.T) {
	db := openMemory(t, &gorm.Config{})

	var busyTimeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&busyTimeout).Error; err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}

	if err := db.Exec("CREATE TABLE events (at datetime)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	at := time.Date(2026, 12, 12, 13, 0, 0, 5, time.FixedZone("", 3*60*60))
	if err := db.Exec("INSERT INTO events (at) VALUES (?)", at).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}

	// The date is compared as text, so the row matches only the text that
	// mattn/go-sqlite3 would have written.
	var n int64
	if err := db.Raw("SELECT count(*) FROM events WHERE at = ?",
		"2026-12-12 13:00:00.000000005+03:00").Scan(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Errorf("rows with the text of mattn/go-sqlite3 = %d, want 1", n)
	}
}

// Translate turns the error of a duplicate key into gorm.ErrDuplicatedKey.
func TestTranslateDuplicatedKey(t *testing.T) {
	db := openMemory(t, &gorm.Config{TranslateError: true})

	type item struct {
		ID   int
		Name string `gorm:"uniqueIndex"`
	}
	if err := db.AutoMigrate(&item{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&item{ID: 1, Name: "a"}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	err := db.Create(&item{ID: 2, Name: "a"}).Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Errorf("create a duplicate = %v, want gorm.ErrDuplicatedKey", err)
	}
}
