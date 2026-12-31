package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
)

// TestJobQueueStartsAfterTheConfirmation checks that the job queue starts
// only after the confirmation of the update: a job that is enqueued before
// the confirmation runs only after it, so that a job that kills Umono cannot
// roll back an update that works.
//
// The check is done with two subtests: one where the confirmation succeeds
// and one where it fails. The job must not run while the confirmation waits,
// and it must run once the confirmation is done.
func TestJobQueueStartsAfterTheConfirmation(t *testing.T) {
	tests := []struct {
		name    string
		confirm func() error
	}{
		{
			name:    "confirmed",
			confirm: func() error { return nil },
		},
		{
			name:    "confirmation fails",
			confirm: func() error { return errors.New("the marker cannot be removed") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			app, db := newRestartTestApp(t)

			// The goroutines of serveUntilRestart use the database until the
			// test ends. Close closes only the idle connections: one that is in
			// use is closed when its goroutine releases it, and writes files
			// until then. The temporary directory is removed only after every
			// connection is closed.
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("the database of the app: %v", err)
			}
			t.Cleanup(func() {
				_ = sqlDB.Close()

				deadline := time.Now().Add(10 * time.Second)
				for sqlDB.Stats().OpenConnections > 0 {
					if time.Now().After(deadline) {
						t.Error("the connections of the database were not closed")
						return
					}
					time.Sleep(time.Millisecond)
				}
			})

			ran := make(chan struct{})

			if err := app.jobs.RegisterHandler("test.job", func(context.Context, models.Job, service.JobEnqueuer) error {
				close(ran)
				return nil
			}); err != nil {
				t.Fatalf("register the handler of the job: %v", err)
			}

			if _, err := app.jobs.Enqueue(context.Background(), service.EnqueueJobInput{
				Type: "test.job",
			}); err != nil {
				t.Fatalf("enqueue the job: %v", err)
			}

			// The queue is not started yet: the job does not run.
			select {
			case <-ran:
				t.Fatal("the job ran before the confirmation")
			case <-time.After(300 * time.Millisecond):
			}

			ln := localListener(t)
			srv := newServer(ln.Addr().String(), app)

			done := make(chan error, 1)
			go func() {
				done <- serveUntilRestart(srv, ln, app, db, nil, func() error {
					select {
					case <-ran:
						t.Error("the job ran while the confirmation waited")
					case <-time.After(300 * time.Millisecond):
					}

					return tt.confirm()
				})
			}()

			// The job runs after the confirmation.
			select {
			case <-ran:
			case err := <-done:
				t.Fatalf("serveUntilRestart returned %v before the job ran", err)
			case <-time.After(10 * time.Second):
				t.Fatal("the job did not run")
			}

			if err := srv.Close(); err != nil {
				t.Fatalf("close the server: %v", err)
			}
		})
	}
}

// waitForJob waits until the job of the database of dir has the status
// processing and the given number of attempts. It reads the row of the job
// every 50 milliseconds, for at most 60 seconds.
//
// The database is opened read only: the helper process writes to it, and a
// read write connection would take locks that make its writes fail. The
// errors of a locked database are ignored: the helper process holds the
// database while it writes.
//
// out is the output of the helper process: it is shown with every failure.
func waitForJob(t *testing.T, dir string, attempts int, out *syncBuffer) {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, sqlite.WithMattnDefaults("file:"+filepath.Join(dir, "umono.db")+"?mode=ro"))
	if err != nil {
		t.Fatalf("open umono.db: %v\n%s", err, out.String())
	}
	defer db.Close()

	deadline := time.Now().Add(60 * time.Second)

	for {
		var status string
		var got int

		row := db.QueryRow("SELECT status, attempts FROM jobs WHERE id = ?", "job")
		rowErr := row.Scan(&status, &got)

		if rowErr == nil && status == "processing" && got == attempts {
			return
		}

		if rowErr != nil && !errors.Is(rowErr, sql.ErrNoRows) && !strings.Contains(rowErr.Error(), "locked") {
			t.Fatalf("read the job: %v\n%s", rowErr, out.String())
		}

		if time.Now().After(deadline) {
			t.Fatalf("the job did not get the status processing and the attempts %d\n%s", attempts, out.String())
		}

		time.Sleep(50 * time.Millisecond)
	}
}

// TestJobThatKillsUmonoDoesNotRollBackTheUpdate checks that a job that kills
// Umono while it runs does not roll back an update that works: the update is
// confirmed before the job queue starts, so the next start does not roll the
// update back.
//
// The job of the test reads a named pipe, whose opening blocks: the job
// never ends. The process is killed while the job runs.
func TestJobThatKillsUmonoDoesNotRollBackTheUpdate(t *testing.T) {
	dir := newStartupProject(t)

	// The image of the media of the job is a named pipe: opening it blocks,
	// so the job runs forever.
	if err := os.MkdirAll(filepath.Join(dir, "uploads"), 0o755); err != nil {
		t.Fatalf("create the directory uploads: %v", err)
	}

	if err := syscall.Mkfifo(filepath.Join(dir, "uploads", "image.png"), 0o644); err != nil {
		t.Fatalf("create the named pipe: %v", err)
	}

	// The media and the job of the test.
	db, err := openDB(filepath.Join(dir, "umono.db"), io.Discard)
	if err != nil {
		t.Fatalf("open umono.db: %v", err)
	}

	media := models.Media{
		ID:           "image",
		StorageID:    service.DefaultLocalStorageID,
		OriginalName: "image.png",
		PathKey:      "uploads/image.png",
		MimeType:     "image/png",
		Size:         1,
		Hash:         "hash",
		Metadata:     models.JSONMap{},
	}

	if err := db.Omit("Storage", "Variants").Create(&media).Error; err != nil {
		t.Fatalf("create the media: %v", err)
	}

	payload, err := json.Marshal(map[string]string{"media_id": "image"})
	if err != nil {
		t.Fatalf("marshal the payload of the job: %v", err)
	}

	job := models.Job{
		ID:       "job",
		Type:     service.JobTypeMediaVariantPlan,
		Payload:  payload,
		Status:   models.JobStatusPending,
		MaxRetry: 3,
		RunAt:    time.Now(),
	}

	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("create the job: %v", err)
	}

	if sqlDB, err := db.DB(); err == nil {
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close umono.db: %v", err)
		}
	}

	// The new version starts: it confirms the update and the job runs.
	cmd, out := startStartupHelper(t, dir, "0.11.3", "")

	waitForJob(t, dir, 1, out)

	// The update was confirmed before the job ran: the marker of the
	// pending update is gone.
	if _, err := os.Stat(filepath.Join(dir, service.UpdatePendingFile)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdatePendingFile, err, out.String())
	}

	// The process is killed while the job runs.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The site is started again: the update is not rolled back, for it was
	// confirmed.
	cmd, out = startStartupHelper(t, dir, "0.11.3", "")

	waitForOutput(t, out, "", "listening on")

	// The job runs again.
	waitForJob(t, dir, 2, out)

	// The previous version did not start: the update was not rolled back.
	if strings.Contains(out.String(), "helper 0.11.2 started") {
		t.Errorf("the previous version started\n%s", out.String())
	}

	// The update was not rolled back.
	if _, err := os.Stat(filepath.Join(dir, service.UpdateRolledBackFile)); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v\n%s", service.UpdateRolledBackFile, err, out.String())
	}

	// The new binary is in place.
	got, err := os.ReadFile(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("read umono: %v\n%s", err, out.String())
	}
	if string(got) != "new binary" {
		t.Errorf("umono holds %q, want %q\n%s", got, "new binary", out.String())
	}

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}
