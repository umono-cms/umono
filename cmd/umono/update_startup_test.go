package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
)

// The environment variables that tell the helper process what it has to do.
const (
	// startupDirEnv names the directory the helper process works in: the
	// project directory of the update.
	startupDirEnv = "UMONO_TEST_STARTUP_DIR"

	// startupVersionEnv holds the version of the helper: the version of the
	// binary that starts.
	startupVersionEnv = "UMONO_TEST_STARTUP_VERSION"

	// startupMigrationsEnv holds the migrations of the helper, see
	// startupTestMigrations.
	startupMigrationsEnv = "UMONO_TEST_STARTUP_MIGRATIONS"

	// startupPortWaitEnv holds the portWait of the helper as a duration,
	// the one of Umono when it is not set.
	startupPortWaitEnv = "UMONO_TEST_STARTUP_PORT_WAIT"

	// startupContinueFile is the file in the project directory that the
	// migration of the mode "wait" waits for.
	startupContinueFile = "migration-continue"
)

// TestHelperStartupProcess runs the real main() of Umono in a project
// directory that waits for an update. It does nothing when the environment
// variable UMONO_TEST_STARTUP_DIR is not set: the test binary runs it in
// every round, so it must be quiet then.
//
// The test binary is the running Umono: it starts the site, confirms or rolls
// back the update that waits for the start and runs the previous binary when
// it rolls the update back.
func TestHelperStartupProcess(t *testing.T) {
	dir := os.Getenv(startupDirEnv)
	if dir == "" {
		t.Skip("the environment variable " + startupDirEnv + " is not set")
	}

	t.Chdir(dir)

	umono.Version = os.Getenv(startupVersionEnv)

	// The update checks must not reach the network.
	latestReleaseURL = "http://127.0.0.1:1/latest"

	runMigrations = startupTestMigrations(os.Getenv(startupMigrationsEnv))

	if value := os.Getenv(startupPortWaitEnv); value != "" {
		wait, err := time.ParseDuration(value)
		if err != nil {
			t.Fatalf("parse %s: %v", startupPortWaitEnv, err)
		}
		portWait = wait
	}

	log.Printf("helper %s started", umono.Version)

	main()
}

// startupTestMigrations returns the migrations of the helper for the given
// mode:
//
//	""           the migrations of Umono,
//	"fail-after-migrations" a migration that fails after the migrations of
//	              Umono, which take the backup of the update,
//	"fail"       a migration that fails after the backup of the update,
//	"fail-second" a migration that fails after a migration that changed the
//	              database,
//	"apply"      a migration that succeeds,
//	"panic"      a migration that panics,
//	"wait"       a migration that waits for the file startupContinueFile,
//	             after the backup of the update,
//	"hang"       a migration that hangs in a transaction, after the backup
//	             of the update,
//	"hang-before-backup" a migration that hangs in a transaction, before the
//	             backup of the update.
//
// The modes that fail or panic take the backup of the update first, so the
// rollback of the update has a database to restore.
//
// The modes that hang never end: the process is killed while it is in the
// transaction, so that the journal of the database is left behind.
func startupTestMigrations(mode string) func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
	switch mode {
	case "":
		return migration.RunBackedUp

	case "fail-after-migrations":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := migration.RunBackedUp(ctx, db, backup); err != nil {
				return err
			}

			if _, err := db.ExecContext(ctx, "CREATE TABLE startup_test (id INTEGER)"); err != nil {
				return err
			}

			return &migration.FailedError{Name: "v0.11.3/0-test", Err: errors.New("boom")}
		}

	case "fail":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			return &migration.FailedError{Name: "v0.11.3/0-test", Err: errors.New("boom")}
		}

	case "fail-second":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			if _, err := db.ExecContext(ctx, "CREATE TABLE startup_test (id INTEGER)"); err != nil {
				return err
			}

			return &migration.FailedError{Name: "v0.11.3/1-second", Err: errors.New("boom")}
		}

	case "apply":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			if _, err := db.ExecContext(ctx, "CREATE TABLE startup_test (id INTEGER)"); err != nil {
				return err
			}

			return nil
		}

	case "panic":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			if _, err := db.ExecContext(ctx, "CREATE TABLE startup_test (id INTEGER)"); err != nil {
				return err
			}

			panic("startup test")
		}

	case "wait":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			log.Printf("in the migration")

			for {
				if _, err := os.Stat(startupContinueFile); err == nil {
					return nil
				}
				time.Sleep(20 * time.Millisecond)
			}
		}

	case "hang":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			if err := startupTestBackup(ctx, backup); err != nil {
				return err
			}

			return startupTestHang(ctx, db)
		}

	case "hang-before-backup":
		return func(ctx context.Context, db *sql.DB, backup func(context.Context) error) error {
			return startupTestHang(ctx, db)
		}

	default:
		panic("unknown migrations mode: " + mode)
	}
}

// startupTestHang opens a transaction, writes more rows than the page cache
// holds, so that SQLite writes the pages of the database file and keeps their
// old content in the journal of the database, and blocks forever.
//
// The process is killed while it hangs: the journal is left behind, and the
// transaction is rolled back by SQLite when the database is opened again.
func startupTestHang(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "CREATE TABLE startup_test (id INTEGER, data BLOB)"); err != nil {
		return err
	}

	for i := 0; i < 3000; i++ {
		if _, err := tx.ExecContext(ctx, "INSERT INTO startup_test (id, data) VALUES (?, randomblob(8192))", i); err != nil {
			return err
		}
	}

	log.Printf("in the transaction")

	select {}
}

// startupTestBackup calls the backup of the update, when there is one, and
// returns its error.
func startupTestBackup(ctx context.Context, backup func(context.Context) error) error {
	if backup == nil {
		return nil
	}

	return backup(ctx)
}

// startupPreviousScript returns the script of the previous binary of a
// project: it runs the test binary as the version 0.11.2, so that the
// rollback of an update starts the previous version of Umono.
func startupPreviousScript() string {
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		binary = os.Args[0]
	}

	return "#!/bin/sh\nexec env " +
		startupVersionEnv + "=0.11.2 " +
		startupMigrationsEnv + "= PORT=0 '" + binary + "' -test.run='^TestHelperStartupProcess$'\n"
}

// newStartupProject returns a project directory in t.TempDir() with:
//
//   - .env, empty;
//   - umono.db, set up with the migrations of Umono and with the option
//     startup_test;
//   - umono, the new binary;
//   - umono.json, the new manifest;
//   - umono.json.previous, the manifest of the previous version;
//   - umono.previous, the previous binary, a script that runs the test
//     binary as the version 0.11.2;
//   - .update-pending, the marker of the update that waits for a start.
func newStartupProject(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte{}, 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	// The database of the project: the migrations of Umono and an option
	// with the data of the site.
	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}

	if err := migration.Run(context.Background(), db); err != nil {
		db.Close()
		t.Fatalf("run the migrations: %v", err)
	}

	if _, err := db.Exec("INSERT INTO options (key, value) VALUES ('startup_test', 'site data')"); err != nil {
		db.Close()
		t.Fatalf("insert the option startup_test: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("close umono.db: %v", err)
	}

	files := []struct {
		name    string
		content []byte
		mode    os.FileMode
	}{
		{"umono", []byte("new binary"), 0o755},
		{"umono.json", []byte("new json"), 0o644},
		{"umono.json.previous", []byte("old json"), 0o644},
		{"umono.previous", []byte(startupPreviousScript()), 0o755},
		{".update-pending", []byte(`{"version":"0.11.3"}`), 0o644},
	}

	for _, file := range files {
		if err := os.WriteFile(filepath.Join(dir, file.name), file.content, file.mode); err != nil {
			t.Fatalf("write %s: %v", file.name, err)
		}
	}

	return dir
}

// writeStartupMarker writes the marker of the update that waits for a start
// in dir: .update-pending holds the fields of marker as JSON.
func writeStartupMarker(t *testing.T, dir string, marker map[string]any) {
	t.Helper()

	data, err := json.Marshal(marker)
	if err != nil {
		t.Fatalf("marshal %s: %v", service.UpdatePendingFile, err)
	}

	if err := os.WriteFile(filepath.Join(dir, service.UpdatePendingFile), data, 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdatePendingFile, err)
	}
}

// startupDBWithTable creates a database at path with the migrations of Umono,
// the table startup_test and the option startup_test, which holds the value
// "migrated".
//
// It is the database of a project whose update was applied: the table is
// there and the data of the site was changed by the migration.
//
// A file that is already at path is removed first, so that the database is
// always a new one.
func startupDBWithTable(t *testing.T, path string) {
	t.Helper()

	for _, name := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove %s: %v", name, err)
		}
	}

	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()

	if err := migration.Run(context.Background(), db); err != nil {
		t.Fatalf("run the migrations of %s: %v", path, err)
	}

	if _, err := db.Exec("CREATE TABLE startup_test (id INTEGER)"); err != nil {
		t.Fatalf("create the table startup_test of %s: %v", path, err)
	}

	if _, err := db.Exec("INSERT INTO options (key, value) VALUES ('startup_test', 'migrated')"); err != nil {
		t.Fatalf("insert the option startup_test of %s: %v", path, err)
	}
}

// startupHelperEnv returns the environment of the helper process: the
// environment of the test process without the variables that would change
// the start of the helper, followed by the variables of the helper and the
// extra ones.
//
// The variables are removed because the other tests of the package load
// .env files into the environment of the test process, for example
// UMONO_THEME_DEV=/srv/theme, and the helper inherits them. The start of the
// helper would fail then, when the whole package runs. The variables of the
// helper are the ones the start of Umono reads: the ones that name the
// theme project and the registry, the secret and the credentials.
func startupHelperEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra))

	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")

		if strings.HasPrefix(key, "UMONO_") {
			continue
		}

		switch key {
		case "PORT", "SESSION_DRIVER", "APP_ENV", "USERNAME", "PASSWORD",
			"HASHED_USERNAME", "HASHED_PASSWORD":
			continue
		}

		env = append(env, entry)
	}

	env = append(env,
		"PORT=0",
		"SESSION_DRIVER=",
		"UMONO_SECRET="+testUmonoSecret,
	)

	return append(env, extra...)
}

// startStartupHelper starts the helper process in dir as the version with the
// migrations of the given mode. It returns the command and the buffer of its
// output.
//
// The process is killed and waited for when the test ends.
func startStartupHelper(t *testing.T, dir, version, migrations string, extra ...string) (*exec.Cmd, *syncBuffer) {
	t.Helper()

	env := startupHelperEnv(
		startupDirEnv+"="+dir,
		startupVersionEnv+"="+version,
		startupMigrationsEnv+"="+migrations,
	)

	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		env = append(env, kv.key+"="+credentials.Encode(h))
	}

	env = append(env, extra...)

	out := &syncBuffer{}

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperStartupProcess$")
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper process: %v\n%s", err, out.String())
	}

	t.Cleanup(func() {
		if cmd.ProcessState != nil {
			return
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	return cmd, out
}

// waitForOutput waits until out holds want after the first occurrence of
// after. An empty after means the start of the output. It fails the test
// with the output of the process when want does not come in 60 seconds.
func waitForOutput(t *testing.T, out *syncBuffer, after, want string) {
	t.Helper()

	deadline := time.Now().Add(60 * time.Second)

	for {
		output := out.String()

		start := 0
		if after != "" {
			index := strings.Index(output, after)
			if index < 0 {
				if time.Now().After(deadline) {
					t.Fatalf("the output does not hold %q after %q\n%s", want, after, output)
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			start = index + len(after)
		}

		if strings.Contains(output[start:], want) {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("the output does not hold %q after %q\n%s", want, after, output)
		}

		time.Sleep(50 * time.Millisecond)
	}
}

// startupStateOf returns the state of the update checks of the database of
// dir. It is the zero state when the database has no such option.
func startupStateOf(t *testing.T, dir string) service.UpdateCheckState {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}
	defer db.Close()

	var value string
	err = db.QueryRow("SELECT value FROM options WHERE key = ?", service.UpdateCheckStateOptionKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return service.UpdateCheckState{}
	}
	if err != nil {
		t.Fatalf("read the option %s: %v", service.UpdateCheckStateOptionKey, err)
	}

	var state service.UpdateCheckState
	if err := json.Unmarshal([]byte(value), &state); err != nil {
		t.Fatalf("unmarshal the option %s: %v", service.UpdateCheckStateOptionKey, err)
	}

	return state
}

// hasStartupTable reports whether the database of dir has the table
// startup_test.
func hasStartupTable(t *testing.T, dir string) bool {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}
	defer db.Close()

	var name string
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'startup_test'").Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatalf("read the tables of umono.db: %v", err)
	}

	return name == "startup_test"
}

// appliedUpdatesOf returns the versions of the history of the applied
// updates of the database of dir, the newest first.
func appliedUpdatesOf(t *testing.T, dir string) []string {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}
	defer db.Close()

	rows, err := db.Query("SELECT version FROM applied_updates ORDER BY applied_at DESC, id DESC")
	if err != nil {
		t.Fatalf("read the history of the applied updates: %v", err)
	}
	defer rows.Close()

	versions := []string{}

	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("read a version of the history of the applied updates: %v", err)
		}

		versions = append(versions, version)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("read the history of the applied updates: %v", err)
	}

	return versions
}

// startupOptionOf returns the value of the option key of the database of
// dir.
func startupOptionOf(t *testing.T, dir, key string) string {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}
	defer db.Close()

	var value string
	if err := db.QueryRow("SELECT value FROM options WHERE key = ?", key).Scan(&value); err != nil {
		t.Fatalf("read the option %s: %v", key, err)
	}

	return value
}

// activateMissingTheme writes the option active_themes of the database of dir:
// it names the theme acme/minimal/0.1.0, which is not installed, so the
// checks of startup fail for it.
func activateMissingTheme(t *testing.T, dir string) {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}
	defer db.Close()

	value := `[{"path":"acme/minimal/0.1.0","contract_id":"acme/minimal@v0.1"}]`

	if _, err := db.Exec("INSERT INTO options (key, value) VALUES ('active_themes', ?)", value); err != nil {
		t.Fatalf("insert the option active_themes: %v", err)
	}
}

// readRolledBack returns the fields of .update-rolled-back in dir. It fails
// the test when the file does not exist or does not hold JSON.
func readRolledBack(t *testing.T, dir string) map[string]string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, service.UpdateRolledBackFile))
	if err != nil {
		t.Fatalf("read %s: %v", service.UpdateRolledBackFile, err)
	}

	var record map[string]string
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("unmarshal %s: %v", service.UpdateRolledBackFile, err)
	}

	return record
}

// assertRolledBack checks that the update of dir was rolled back: the marker
// of the pending update is gone, so that the update is not tried again, the
// manifest of the previous version is in place, the rollback is recorded with
// the version 0.11.3, the reason and a detail that starts with detailPrefix,
// and the state of the update checks shows the update as blocked at the
// rollback stage with the same reason and detail.
//
// out is the output of the helper process: it is shown with every failure.
func assertRolledBack(t *testing.T, dir string, out *syncBuffer, reason, detailPrefix string) {
	t.Helper()

	// The update is not tried again.
	if _, err := os.Stat(filepath.Join(dir, service.UpdatePendingFile)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	// The manifest of the previous version is in place again.
	got, err := os.ReadFile(filepath.Join(dir, "umono.json"))
	if err != nil {
		t.Fatalf("read umono.json: %v\n%s", err, out.String())
	}
	if string(got) != "old json" {
		t.Errorf("umono.json holds %q, want %q\n%s", got, "old json", out.String())
	}

	// The rollback is recorded.
	record := readRolledBack(t, dir)

	if record["version"] != "0.11.3" {
		t.Errorf("%s holds the version %q, want %q\n%s", service.UpdateRolledBackFile, record["version"], "0.11.3", out.String())
	}
	if record["reason"] != reason {
		t.Errorf("%s holds the reason %q, want %q\n%s", service.UpdateRolledBackFile, record["reason"], reason, out.String())
	}

	detail := record["detail"]
	if !strings.HasPrefix(detail, detailPrefix) {
		t.Errorf("%s holds the detail %q, want a detail that starts with %q\n%s", service.UpdateRolledBackFile, detail, detailPrefix, out.String())
	}

	// The update is shown as blocked at the rollback stage.
	state := startupStateOf(t, dir)
	if state.Blocked == nil {
		t.Fatalf("the state of the update checks has no blocked update: %+v\n%s", state, out.String())
	}

	want := service.UpdateBlocked{
		Version: "0.11.3",
		Stage:   service.UpdateStageRollback,
		Reason:  reason,
		Detail:  detail,
	}

	if *state.Blocked != want {
		t.Errorf("the blocked update is %+v, want %+v\n%s", *state.Blocked, want, out.String())
	}
}

// TestStartupRollsBackAFailedMigration: a migration of the new version fails:
// the new version restores the backup, umono.json and the previous binary and
// runs it, which shows the update as blocked at the rollback stage.
func TestStartupRollsBackAFailedMigration(t *testing.T) {
	dir := newStartupProject(t)

	previousScript := startupPreviousScript()

	cmd, out := startStartupHelper(t, dir, "0.11.3", "fail")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The binary of the previous version is in place again.
	got, err := os.ReadFile(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("read umono: %v\n%s", err, out.String())
	}
	if string(got) != previousScript {
		t.Errorf("umono holds %q, want the script of the previous version\n%s", got, out.String())
	}

	if _, err := os.Stat(filepath.Join(dir, "umono.previous")); !os.IsNotExist(err) {
		t.Errorf("umono.previous exists: %v\n%s", err, out.String())
	}

	// The manifest of the previous version is in place again.
	for _, tt := range []struct{ name, want string }{
		{"umono.json", "old json"},
		{"umono.json.previous", "old json"},
	} {
		got, err := os.ReadFile(filepath.Join(dir, tt.name))
		if err != nil {
			t.Fatalf("read %s: %v\n%s", tt.name, err, out.String())
		}
		if string(got) != tt.want {
			t.Errorf("%s holds %q, want %q\n%s", tt.name, got, tt.want, out.String())
		}
	}

	// The backup of the update is kept.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateBackupName)); err != nil {
		t.Errorf("%s does not exist: %v\n%s", service.UpdateBackupName, err, out.String())
	}

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonMigration, "v0.11.3/0-test: boom")

	// The data of the site is in place again: the failed migration changed
	// nothing.
	if got, want := startupOptionOf(t, dir, "startup_test"), "site data"; got != want {
		t.Errorf("the option startup_test holds %q, want %q\n%s", got, want, out.String())
	}

	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}

	// A rolled back update is not in the history.
	if got := appliedUpdatesOf(t, dir); len(got) != 0 {
		t.Errorf("the history of the applied updates holds %v, want it to be empty\n%s", got, out.String())
	}
}

// TestStartupRollsBackTheSecondOfTwoMigrations: the first migration of the
// new version changes the database and the second one fails: the rollback
// restores the backup of the update, so that the change of the first
// migration is gone, and the previous version runs.
func TestStartupRollsBackTheSecondOfTwoMigrations(t *testing.T) {
	dir := newStartupProject(t)

	cmd, out := startStartupHelper(t, dir, "0.11.3", "fail-second")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonMigration, "v0.11.3/1-second: boom")

	// The database of the backup is in place again: the table of the
	// migration that succeeded is gone.
	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}
}

// TestStartupRollsBackWhenThePortFails: the new version cannot listen on the
// port for another reason than a port in use: the update is rolled back
// before a migration runs, and the previous version runs.
func TestStartupRollsBackWhenThePortFails(t *testing.T) {
	dir := newStartupProject(t)

	// The port is not valid. The script of the previous version sets PORT=0,
	// so that the previous version serves the site.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "apply", "PORT=99999")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded. The detail names the listener
	// that failed.
	assertRolledBack(t, dir, out, service.UpdateReasonStartup, "listen tcp")

	// The port comes before the migrations: no backup was taken and the
	// table of the migration was never created.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateBackupName)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdateBackupName, err, out.String())
	}

	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}
}

// TestStartupRollsBackAfterACrash: the new version dies before it can report
// an error, so that the next start rolls the update back.
func TestStartupRollsBackAfterACrash(t *testing.T) {
	dir := newStartupProject(t)

	cmd, out := startStartupHelper(t, dir, "0.11.3", "panic")

	// The helper dies by itself: the migration panics.
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("the helper process ended with the code 0, want an error\n%s", out.String())
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("the helper process did not end in 60 seconds\n%s", out.String())
	}

	// The marker of the pending update records the attempt and the backup
	// of the update.
	data, err := os.ReadFile(filepath.Join(dir, service.UpdatePendingFile))
	if err != nil {
		t.Fatalf("read %s: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	var marker struct {
		Attempted   bool `json:"attempted"`
		BackupTaken bool `json:"backup_taken"`
	}

	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatalf("unmarshal %s: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	if !marker.Attempted {
		t.Errorf("%s holds the attempted %v, want true\n%s", service.UpdatePendingFile, marker.Attempted, out.String())
	}
	if !marker.BackupTaken {
		t.Errorf("%s holds the backup_taken %v, want true\n%s", service.UpdatePendingFile, marker.BackupTaken, out.String())
	}

	// The previous version did not start: the new version died before it
	// could report an error.
	if strings.Contains(out.String(), "helper 0.11.2 started") {
		t.Errorf("the previous version started\n%s", out.String())
	}

	// The site is started again: the start of the new version rolls the
	// update back.
	cmd, out = startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonCrash,
		"the new version ended without reporting an error, after it took the update backup")

	// The database of the backup is in place again: the table of the
	// migration is gone.
	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}
}

// TestStartupRestoresTheBackupAfterAKillInAMigration: the new version is
// killed while its migration is in a transaction, after it took the update
// backup: the next start rolls the update back, and the rollback restores the
// database of the backup.
//
// The journal of the database is left behind by the kill: the rollback
// restores the database of the backup, so the journal of the transaction that
// was killed does not belong to it any more.
func TestStartupRestoresTheBackupAfterAKillInAMigration(t *testing.T) {
	dir := newStartupProject(t)

	// The new version hangs in a transaction, after the backup of the
	// update.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "hang")

	waitForOutput(t, out, "", "in the transaction")

	// The process is killed in the transaction: the journal of the database
	// is left behind.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if _, err := os.Stat(filepath.Join(dir, "umono.db-journal")); err != nil {
		t.Fatalf("stat umono.db-journal: %v\n%s", err, out.String())
	}

	// The site is started again: the start of the new version rolls the
	// update back.
	cmd, out = startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonCrash,
		"the new version ended without reporting an error, after it took the update backup")

	// The database of the backup is in place again: the table of the
	// migration is gone.
	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v\n%s", err, out.String())
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		t.Fatalf("the integrity check of umono.db: %v\n%s", err, out.String())
	}
	if integrity != "ok" {
		t.Errorf("the integrity check of umono.db holds %q, want %q\n%s", integrity, "ok", out.String())
	}

	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}

	if got, want := startupOptionOf(t, dir, "startup_test"), "site data"; got != want {
		t.Errorf("the option startup_test holds %q, want %q\n%s", got, want, out.String())
	}
}

// TestStartupKeepsTheJournalOfADatabaseWithoutABackup: the new version is
// killed while its migration is in a transaction, before it took the update
// backup: the next start rolls the update back, and the rollback restores no
// database, for there was no backup.
//
// The journal of the database is left behind by the kill: the rollback keeps
// it, so the previous version opens the database with it, and SQLite rolls the
// transaction of the killed migration back.
func TestStartupKeepsTheJournalOfADatabaseWithoutABackup(t *testing.T) {
	dir := newStartupProject(t)

	// The new version hangs in a transaction, before the backup of the
	// update.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "hang-before-backup")

	waitForOutput(t, out, "", "in the transaction")

	// The process is killed in the transaction: the journal of the database
	// is left behind.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if _, err := os.Stat(filepath.Join(dir, "umono.db-journal")); err != nil {
		t.Fatalf("stat umono.db-journal: %v\n%s", err, out.String())
	}

	// The marker of the pending update records the attempt and no backup.
	data, err := os.ReadFile(filepath.Join(dir, service.UpdatePendingFile))
	if err != nil {
		t.Fatalf("read %s: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	var marker struct {
		Attempted   bool `json:"attempted"`
		BackupTaken bool `json:"backup_taken"`
	}

	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatalf("unmarshal %s: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	if !marker.Attempted {
		t.Errorf("%s holds the attempted %v, want true\n%s", service.UpdatePendingFile, marker.Attempted, out.String())
	}
	if marker.BackupTaken {
		t.Errorf("%s holds the backup_taken %v, want false\n%s", service.UpdatePendingFile, marker.BackupTaken, out.String())
	}

	// The site is started again: the start of the new version rolls the
	// update back.
	cmd, out = startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonCrash,
		"the new version ended without reporting an error, before it took an update backup")

	// The database of the project was not replaced: the update took no
	// backup, so there was no database to restore. The journal of the
	// transaction that was killed is still there, and SQLite rolls it back
	// when the database is opened.
	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
	if err != nil {
		t.Fatalf("open umono.db: %v\n%s", err, out.String())
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		t.Fatalf("the integrity check of umono.db: %v\n%s", err, out.String())
	}
	if integrity != "ok" {
		t.Errorf("the integrity check of umono.db holds %q, want %q\n%s", integrity, "ok", out.String())
	}

	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}

	if got, want := startupOptionOf(t, dir, "startup_test"), "site data"; got != want {
		t.Errorf("the option startup_test holds %q, want %q\n%s", got, want, out.String())
	}
}

// TestStartupConfirmsAnUpdate: the migration of the new version succeeds and
// the port listens: the update is confirmed, so that the previous version
// does not run and the files of the update stay in place.
func TestStartupConfirmsAnUpdate(t *testing.T) {
	dir := newStartupProject(t)

	cmd, out := startStartupHelper(t, dir, "0.11.3", "apply")

	waitForOutput(t, out, "", "listening on")

	// The marker of the pending update is gone: the update is confirmed.
	waitForPendingGone(t, dir, out)

	// The previous version did not start: the update was confirmed.
	if strings.Contains(out.String(), "helper 0.11.2 started") {
		t.Errorf("the previous version started\n%s", out.String())
	}

	// The backup of the update is kept.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateBackupName)); err != nil {
		t.Errorf("%s does not exist: %v\n%s", service.UpdateBackupName, err, out.String())
	}

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The migration is in place: the table it created is in the database.
	if !hasStartupTable(t, dir) {
		t.Errorf("the table startup_test does not exist\n%s", out.String())
	}

	// The history of the applied updates holds the confirmed update.
	if got, want := appliedUpdatesOf(t, dir), []string{"0.11.3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the history of the applied updates holds %v, want %v\n%s", got, want, out.String())
	}

	// The new binary is in place: the update was not rolled back.
	got, err := os.ReadFile(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("read umono: %v\n%s", err, out.String())
	}
	if string(got) != "new binary" {
		t.Errorf("umono holds %q, want %q\n%s", got, "new binary", out.String())
	}
}

// TestStartupConfirmationRemovesAnOlderRolledBackRecord: the record of a
// rollback of this version is gone when the update is confirmed.
func TestStartupConfirmationRemovesAnOlderRolledBackRecord(t *testing.T) {
	dir := newStartupProject(t)

	// The record of an earlier rollback of this version.
	record := `{"version":"0.11.3","reason":"migration","detail":"d"}`
	if err := os.WriteFile(filepath.Join(dir, service.UpdateRolledBackFile), []byte(record), 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdateRolledBackFile, err)
	}

	cmd, out := startStartupHelper(t, dir, "0.11.3", "apply")

	waitForOutput(t, out, "", "listening on")

	// The marker of the pending update is gone: the update is confirmed.
	waitForPendingGone(t, dir, out)

	// The record of the rollback of this version is gone as well.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateRolledBackFile)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdateRolledBackFile, err, out.String())
	}

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// waitForPendingGone waits until the marker of the pending update of dir is
// gone. It fails the test when the marker is there after 10 seconds.
//
// out is the output of the helper process: it is shown with every failure.
func waitForPendingGone(t *testing.T, dir string, out *syncBuffer) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)

	for {
		_, err := os.Stat(filepath.Join(dir, service.UpdatePendingFile))

		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Fatalf("stat %s: %v\n%s", service.UpdatePendingFile, err, out.String())
		}

		if time.Now().After(deadline) {
			t.Fatalf("%s exists after 10 seconds\n%s", service.UpdatePendingFile, out.String())
		}

		time.Sleep(50 * time.Millisecond)
	}
}

// TestStartupRepeatsARollbackWithTheNewBinaryInPlace: a rollback that was
// interrupted while the new binary was in place is done again by the next
// start of the new binary.
//
// The state of the disk is that of an interrupted rollback: the marker holds
// the rollback with its reason and its detail, the binary of the previous
// version is in place again or not, the database was restored or not, and the
// manifest of the previous version is in place or not.
func TestStartupRepeatsARollbackWithTheNewBinaryInPlace(t *testing.T) {
	tests := []struct {
		name         string
		dbRestored   bool
		jsonRestored bool
	}{
		{name: "nothing was restored", dbRestored: false, jsonRestored: false},
		{name: "the database was restored", dbRestored: true, jsonRestored: false},
		{name: "the manifest was restored", dbRestored: false, jsonRestored: true},
		{name: "the database and the manifest were restored", dbRestored: true, jsonRestored: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newStartupProject(t)

			// The backup of the update: a copy of the database of the
			// project before the update.
			db, err := os.ReadFile(filepath.Join(dir, "umono.db"))
			if err != nil {
				t.Fatalf("read umono.db: %v", err)
			}

			if err := os.WriteFile(filepath.Join(dir, service.UpdateBackupName), db, 0o644); err != nil {
				t.Fatalf("write %s: %v", service.UpdateBackupName, err)
			}

			if !tt.dbRestored {
				// The database of the migrated project is in place
				// again: the rollback was interrupted before it
				// restored the database.
				startupDBWithTable(t, filepath.Join(dir, "umono.db"))

				// The journal of the database is in place as well:
				// it belongs to the database that was in place.
				if err := os.WriteFile(filepath.Join(dir, "umono.db-journal"), []byte("stale journal"), 0o644); err != nil {
					t.Fatalf("write umono.db-journal: %v", err)
				}
			}

			if tt.jsonRestored {
				// The manifest of the previous version is in place
				// again: the rollback was interrupted after it
				// restored the manifest.
				if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte("old json"), 0o644); err != nil {
					t.Fatalf("write umono.json: %v", err)
				}
			}

			// The marker of the interrupted rollback.
			writeStartupMarker(t, dir, map[string]any{
				"version":      "0.11.3",
				"attempted":    true,
				"backup_taken": true,
				"rollback": map[string]any{
					"reason": "migration",
					"detail": "v0.11.3/0-test: boom",
				},
			})

			// The new binary starts: it does the rollback again.
			cmd, out := startStartupHelper(t, dir, "0.11.3", "")

			waitForOutput(t, out, "helper 0.11.2 started", "listening on")

			// The process serves the site now: it is stopped.
			_ = cmd.Process.Kill()
			_ = cmd.Wait()

			// The rollback is done and recorded: the update is not tried
			// again, the manifest of the previous version is in place
			// and the state of the update checks shows the update as
			// blocked at the rollback stage.
			assertRolledBack(t, dir, out, service.UpdateReasonMigration, "v0.11.3/0-test: boom")

			// The database of the backup is in place again: the table of
			// the migration is gone.
			if hasStartupTable(t, dir) {
				t.Errorf("the table startup_test exists\n%s", out.String())
			}

			// The data of the site is in place again.
			if got, want := startupOptionOf(t, dir, "startup_test"), "site data"; got != want {
				t.Errorf("the option startup_test holds %q, want %q\n%s", got, want, out.String())
			}
		})
	}
}

// TestStartupFinishesARollbackWithThePreviousBinaryInPlace: a rollback that
// was interrupted while the previous binary was in place is finished by the
// next start of the previous binary: the record of the rollback is written and
// the update is not tried again.
//
// The state of the disk is that of an interrupted rollback with the previous
// binary in place: the marker holds the rollback, the binary of the previous
// version is in place and the manifest of the previous version is in place.
func TestStartupFinishesARollbackWithThePreviousBinaryInPlace(t *testing.T) {
	dir := newStartupProject(t)

	// The binary of the previous version is in place again: the rollback
	// was interrupted after it restored the binary.
	previous, err := os.ReadFile(filepath.Join(dir, "umono.previous"))
	if err != nil {
		t.Fatalf("read umono.previous: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "umono"), previous, 0o755); err != nil {
		t.Fatalf("write umono: %v", err)
	}

	if err := os.Remove(filepath.Join(dir, "umono.previous")); err != nil {
		t.Fatalf("remove umono.previous: %v", err)
	}

	// The manifest of the previous version is in place again.
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte("old json"), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}

	// The marker of the interrupted rollback.
	writeStartupMarker(t, dir, map[string]any{
		"version":      "0.11.3",
		"attempted":    true,
		"backup_taken": true,
		"rollback": map[string]any{
			"reason": "migration",
			"detail": "v0.11.3/0-test: boom",
		},
	})

	// The previous binary starts: it finishes the rollback.
	cmd, out := startStartupHelper(t, dir, "0.11.2", "")

	waitForOutput(t, out, "", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The rollback is done and recorded: the update is not tried again, the
	// manifest of the previous version is in place and the state of the
	// update checks shows the update as blocked at the rollback stage.
	assertRolledBack(t, dir, out, service.UpdateReasonMigration, "v0.11.3/0-test: boom")

	// The new version did not start: the rollback was already in place.
	if strings.Contains(out.String(), "helper 0.11.3 started") {
		t.Errorf("the new version started\n%s", out.String())
	}
}

// TestStartupKeepsAnOlderBackupAfterADeathBeforeTheBackup: the new version
// died before it took the update backup, so that the next start rolls the
// update back. The backup of an earlier update is kept: the rollback of this
// update does not restore a database, for it took no backup.
//
// The state of the disk is that of a new version that died before it took the
// update backup: the marker holds the attempt and the backup of an earlier
// update is in place.
func TestStartupKeepsAnOlderBackupAfterADeathBeforeTheBackup(t *testing.T) {
	dir := newStartupProject(t)

	// The backup of an earlier update: a database with the table of a
	// migration.
	startupDBWithTable(t, filepath.Join(dir, service.UpdateBackupName))

	// The marker of the update that waits for the start: the new version
	// died after it was attempted and before it took the backup.
	writeStartupMarker(t, dir, map[string]any{
		"version":   "0.11.3",
		"attempted": true,
	})

	// The new binary starts: it rolls the update back.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The rollback is done and recorded: the update is not tried again, the
	// manifest of the previous version is in place and the state of the
	// update checks shows the update as blocked at the rollback stage.
	assertRolledBack(t, dir, out, service.UpdateReasonCrash,
		"the new version ended without reporting an error, before it took an update backup")

	// The database of the project was not replaced: the update took no
	// backup, so there was no database to restore.
	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}

	// The data of the site is in place.
	if got, want := startupOptionOf(t, dir, "startup_test"), "site data"; got != want {
		t.Errorf("the option startup_test holds %q, want %q\n%s", got, want, out.String())
	}

	// The backup of the earlier update is kept: the rollback of this
	// update did not touch it.
	if !startupBackupHasTable(t, dir) {
		t.Errorf("the backup does not hold the table startup_test\n%s", out.String())
	}
}

// TestStartupRemovesAHalfWrittenBackup: a backup that was written half by a
// process that died is of no use: it is removed, so that it is never taken
// for the backup of an update. The backup of an earlier update is kept until
// the next update takes a new one.
func TestStartupRemovesAHalfWrittenBackup(t *testing.T) {
	dir := newStartupProject(t)

	// The backup of an earlier update: a database with the table of a
	// migration.
	startupDBWithTable(t, filepath.Join(dir, service.UpdateBackupName))

	// The backup that was written half by a process that died.
	if err := os.WriteFile(filepath.Join(dir, service.UpdateBackupTempName), []byte("half written"), 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdateBackupTempName, err)
	}

	if err := os.WriteFile(filepath.Join(dir, service.UpdateBackupTempName+"-journal"), []byte("j"), 0o644); err != nil {
		t.Fatalf("write %s-journal: %v", service.UpdateBackupTempName, err)
	}

	// The marker of the update that waits for the start.
	writeStartupMarker(t, dir, map[string]any{
		"version":   "0.11.3",
		"attempted": true,
	})

	// The new binary starts: it rolls the update back.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The half written backup is gone: only the rename of the backup makes
	// it the backup.
	for _, name := range []string{service.UpdateBackupTempName, service.UpdateBackupTempName + "-journal"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists: %v\n%s", name, err, out.String())
		}
	}

	// The backup of the earlier update is kept.
	if !startupBackupHasTable(t, dir) {
		t.Errorf("the backup does not hold the table startup_test\n%s", out.String())
	}

	// The marker of the update that waits for the start.
	writeStartupMarker(t, dir, map[string]any{
		"version": "0.11.4",
	})

	// The new binary starts: the update is applied and confirmed.
	cmd, out = startStartupHelper(t, dir, "0.11.4", "apply")

	waitForOutput(t, out, "helper 0.11.4 started", "listening on")

	// The marker of the pending update is gone: the update is confirmed.
	waitForPendingGone(t, dir, out)

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The new backup replaced the backup of the earlier update: it does not
	// hold the table of the migration of the earlier update.
	if startupBackupHasTable(t, dir) {
		t.Errorf("the backup holds the table startup_test\n%s", out.String())
	}

	// The database of the project has the table of the migration of this
	// update.
	if !hasStartupTable(t, dir) {
		t.Errorf("the table startup_test does not exist\n%s", out.String())
	}
}

// startupBackupHasTable reports whether the backup of the update of dir holds
// the table startup_test. It reads the backup only, so that the backup of an
// earlier update is not changed by the test.
func startupBackupHasTable(t *testing.T, dir string) bool {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, service.UpdateBackupName))
	if err != nil {
		t.Fatalf("open %s: %v", service.UpdateBackupName, err)
	}
	defer db.Close()

	var name string
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'startup_test'").Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatalf("read the tables of %s: %v", service.UpdateBackupName, err)
	}

	return name == "startup_test"
}

// TestStartupRollsBackAThemeThatFails: an active theme is not installed, so
// the check of the active themes at the start of the new version fails: the
// update is rolled back and the previous version runs.
func TestStartupRollsBackAThemeThatFails(t *testing.T) {
	dir := newStartupProject(t)

	// The active theme is not installed: the checks of startup fail for it.
	activateMissingTheme(t, dir)

	cmd, out := startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded: the detail names the theme that
	// fails.
	assertRolledBack(t, dir, out, service.UpdateReasonTheme, "acme/minimal/0.1.0: ")
}

// TestStartupAllowsAThemeBreak: the marker of the update allows the update to
// break the active themes: the check of the active themes at the start of the
// new version does not fail the start, the theme is broken and its group
// renders with the fallback, and the update is confirmed.
func TestStartupAllowsAThemeBreak(t *testing.T) {
	dir := newStartupProject(t)

	// The active theme is not installed: the checks of startup fail for it.
	activateMissingTheme(t, dir)

	// The marker of the update allows the update to break the active
	// themes.
	writeStartupMarker(t, dir, map[string]any{
		"version":           "0.11.3",
		"allow_theme_break": true,
	})

	cmd, out := startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "", "listening on")

	// The marker of the pending update is gone: the update is confirmed.
	waitForPendingGone(t, dir, out)

	// The theme is broken: it is logged, and its group renders with the
	// fallback.
	if !strings.Contains(out.String(), "error: active theme acme/minimal/0.1.0") {
		t.Errorf("the output does not hold the broken theme\n%s", out.String())
	}

	// The previous version did not start: the update was confirmed.
	if strings.Contains(out.String(), "helper 0.11.2 started") {
		t.Errorf("the previous version started\n%s", out.String())
	}

	// The update was not rolled back.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateRolledBackFile)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdateRolledBackFile, err, out.String())
	}

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}
