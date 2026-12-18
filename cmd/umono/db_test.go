package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/theme"
)

// syncBuffer is a bytes.Buffer that the job service goroutine and the test
// can use at the same time.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The first minutes of a new project log no errors: GORM does not log the
// expected "record not found" results of startup, of the first requests and
// of the polls of the empty job queue.
func TestOpenDBLogsNoErrorsInTheFirstMinutesOfANewProject(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}
	t.Setenv("SESSION_DRIVER", "")

	var out syncBuffer
	db, err := openDB("umono.db", &out)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	for _, path := range []string{"/", "/admin/login", "/favicon.ico"} {
		resp := serve(t, app, httptest.NewRequest("GET", path, nil))
		resp.Body.Close()
	}

	// The job service polls the empty queue once a minute.
	jobs := repository.NewJobRepository(db)
	for range 3 {
		if _, _, err := jobs.AcquireDue(context.Background(), time.Now()); err != nil {
			t.Fatalf("acquire due: %v", err)
		}
		if _, err := jobs.NextRunAt(context.Background()); err != nil {
			t.Fatalf("next run at: %v", err)
		}
	}

	if strings.Contains(out.String(), "record not found") {
		t.Fatalf("log has record not found errors:\n%s", out.String())
	}
}

// A real database error is still logged.
func TestOpenDBLogsDatabaseErrors(t *testing.T) {
	t.Chdir(t.TempDir())

	var out syncBuffer
	db, err := openDB("umono.db", &out)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if err := db.Exec("SELECT * FROM missing_table").Error; err == nil {
		t.Fatal("query a missing table: want an error")
	}

	if !strings.Contains(out.String(), "no such table: missing_table") {
		t.Fatalf("log = %q, want the database error", out.String())
	}
}

// mattnTimeFormat is the first format of mattn/go-sqlite3's
// SQLiteTimestampFormats. The driver before modernc.org/sqlite wrote dates in
// it.
const mattnTimeFormat = "2006-01-02 15:04:05.999999999-07:00"

// The dates that mattn/go-sqlite3 wrote are read as they were written, the
// job queue compares them with the dates of its queries, and new dates are
// written in the same format.
func TestOpenDBKeepsTheDatesOfMattnSQLite3(t *testing.T) {
	t.Chdir(t.TempDir())

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Job{}); err != nil {
		t.Fatalf("migrate jobs: %v", err)
	}

	zone := time.FixedZone("", 3*60*60)
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, zone)
	past := now.Add(-time.Hour - 123456789*time.Nanosecond)
	future := now.Add(time.Hour)
	finished := now.Add(-30 * time.Minute)
	created := now.Add(-2 * time.Hour)

	// The rows of mattn/go-sqlite3 are written with plain SQL. Their dates are
	// text in its format.
	insert := `INSERT INTO jobs (id, type, payload, status, attempts, max_retry, run_at, finished_at, created_at, updated_at)
		VALUES (?, 'test', CAST('{}' AS BLOB), 'pending', 0, 3, ?, ?, ?, ?)`
	if err := db.Exec(insert, "past", past.Format(mattnTimeFormat), finished.Format(mattnTimeFormat),
		created.Format(mattnTimeFormat), created.Format(mattnTimeFormat)).Error; err != nil {
		t.Fatalf("insert the past job: %v", err)
	}
	if err := db.Exec(insert, "future", future.Format(mattnTimeFormat), nil,
		created.Format(mattnTimeFormat), created.Format(mattnTimeFormat)).Error; err != nil {
		t.Fatalf("insert the future job: %v", err)
	}

	ctx := context.Background()
	jobs := repository.NewJobRepository(db)

	got, err := jobs.GetByID(ctx, "past")
	if err != nil {
		t.Fatalf("get the past job: %v", err)
	}
	if !got.RunAt.Equal(past) {
		t.Errorf("past job run_at = %v, want %v", got.RunAt, past)
	}
	if got.FinishedAt == nil || !got.FinishedAt.Equal(finished) {
		t.Errorf("past job finished_at = %v, want %v", got.FinishedAt, finished)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("past job created_at = %v, want %v", got.CreatedAt, created)
	}

	got, err = jobs.GetByID(ctx, "future")
	if err != nil {
		t.Fatalf("get the future job: %v", err)
	}
	if !got.RunAt.Equal(future) {
		t.Errorf("future job run_at = %v, want %v", got.RunAt, future)
	}
	if got.FinishedAt != nil {
		t.Errorf("future job finished_at = %v, want nil", got.FinishedAt)
	}

	job, ok, err := jobs.AcquireDue(ctx, now)
	if err != nil {
		t.Fatalf("acquire due: %v", err)
	}
	if !ok || job.ID != "past" {
		t.Fatalf("acquire due = %q, %v, want the past job", job.ID, ok)
	}
	job, ok, err = jobs.AcquireDue(ctx, now)
	if err != nil {
		t.Fatalf("acquire due: %v", err)
	}
	if ok {
		t.Fatalf("acquire due = %q, want no job before the future job is due", job.ID)
	}

	runAt := now.Add(time.Minute)
	job, err = jobs.Create(ctx, models.Job{
		ID:      "new",
		Type:    "test",
		Payload: []byte("{}"),
		Status:  models.JobStatusPending,
		RunAt:   runAt,
	})
	if err != nil {
		t.Fatalf("create a job: %v", err)
	}

	// The dates are read as the hex of their text, so that no driver setting
	// can turn them into a time.Time.
	var raw struct {
		CreatedAt string
		RunAt     string
	}
	if err := db.Raw(`SELECT hex(created_at) AS created_at, hex(run_at) AS run_at
		FROM jobs WHERE id = ?`, "new").Scan(&raw).Error; err != nil {
		t.Fatalf("read the new job: %v", err)
	}
	for _, s := range []*string{&raw.CreatedAt, &raw.RunAt} {
		text, err := hex.DecodeString(*s)
		if err != nil {
			t.Fatalf("decode %q: %v", *s, err)
		}
		*s = string(text)
	}
	if want := job.CreatedAt.Format(mattnTimeFormat); raw.CreatedAt != want {
		t.Errorf("new job created_at = %q, want %q", raw.CreatedAt, want)
	}
	if want := runAt.Format(mattnTimeFormat); raw.RunAt != want {
		t.Errorf("new job run_at = %q, want %q", raw.RunAt, want)
	}
}

// A binary refuses a database whose record has a migration it does not know,
// before a migration changes the database.
func TestNewAppRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}
	t.Setenv("SESSION_DRIVER", "")

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if err := db.Exec("CREATE TABLE migrations (name TEXT NOT NULL PRIMARY KEY)").Error; err != nil {
		t.Fatalf("create the migrations table: %v", err)
	}
	if err := db.Exec("INSERT INTO migrations (name) VALUES (?)", "v99.0.0/0-future").Error; err != nil {
		t.Fatalf("insert the future migration: %v", err)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err == nil {
		t.Fatal("new app: want an error")
	}
	if app != nil {
		t.Error("new app returned an app with an error")
	}
	text := err.Error()
	if !strings.Contains(text, "v99.0.0/0-future") {
		t.Errorf("new app error = %q, want the name of the unknown migration", text)
	}
	if !strings.Contains(text, "newer than the binary") {
		t.Errorf("new app error = %q, want the newer than the binary error", text)
	}

	var tables []struct{ Name string }
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table'").Scan(&tables).Error; err != nil {
		t.Fatalf("read the tables: %v", err)
	}
	if len(tables) != 1 || tables[0].Name != "migrations" {
		names := make([]string, 0, len(tables))
		for _, table := range tables {
			names = append(names, table.Name)
		}
		t.Errorf("tables = %v, want only the migrations table", names)
	}
}

// newApp sets up an empty database with the migrations: the record holds the
// baseline and the database has the 404 system page.
func TestNewAppSetsUpAnEmptyDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}
	t.Setenv("SESSION_DRIVER", "")

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if _, err := newApp(db, newTestSecret(t), "", theme.RegistryURL); err != nil {
		t.Fatalf("new app: %v", err)
	}

	var baseline int64
	if err := db.Raw("SELECT COUNT(*) FROM migrations WHERE name = ?", "v0.11.0/0-baseline").Scan(&baseline).Error; err != nil {
		t.Fatalf("read the migrations table: %v", err)
	}
	if baseline != 1 {
		t.Errorf("the record has the baseline %d times, want once", baseline)
	}

	var pages int64
	if err := db.Model(&models.SitePage{}).Where("system_key = ?", models.NotFoundSystemKey).Count(&pages).Error; err != nil {
		t.Fatalf("count the 404 pages: %v", err)
	}
	if pages != 1 {
		t.Errorf("404 pages = %d, want 1", pages)
	}
}

// newApp refuses a database of a version before v0.10 without changing it,
// and tells where the docs say how to move to v0.10.
func TestNewAppRefusesADatabaseBeforeV010(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}
	t.Setenv("SESSION_DRIVER", "")

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	// The tables of v0.5, the oldest version that the docs know.
	for _, statement := range []string{
		"CREATE TABLE components (id integer PRIMARY KEY AUTOINCREMENT, name text, content text, last_modified_at datetime)",
		"CREATE TABLE pages (id integer PRIMARY KEY AUTOINCREMENT, name text, slug text, content text, last_modified_at datetime, enabled numeric)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err == nil {
		t.Fatal("new app: want an error")
	}
	if app != nil {
		t.Error("new app returned an app with an error")
	}
	for _, want := range []string{"before v0.10", "https://docs.umono.dev/upgrading/before-v0-10/"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("new app error = %q, want it to contain %q", err, want)
		}
	}

	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite%' ORDER BY name").Scan(&tables).Error; err != nil {
		t.Fatalf("read the tables: %v", err)
	}
	if len(tables) != 2 || tables[0] != "components" || tables[1] != "pages" {
		t.Errorf("tables = %v, want only components and pages", tables)
	}
}
