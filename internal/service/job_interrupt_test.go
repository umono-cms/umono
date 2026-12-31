package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

// startJobs starts Umono once: it recovers the jobs that were running when it
// stopped and leaves the service ready to run the next ones.
func startJobs(t *testing.T, db *gorm.DB) *JobService {
	t.Helper()

	svc := newJobTestService(db)
	svc.retryDelay = func(int) time.Duration { return 0 }
	if err := (&MediaService{}).RegisterVariantJobHandlers(svc); err != nil {
		t.Fatalf("register the variant job handlers: %v", err)
	}

	if err := svc.recoverInterrupted(context.Background()); err != nil {
		t.Fatalf("recover the interrupted jobs: %v", err)
	}

	return svc
}

// interrupt stops Umono while a job runs: it takes the next job and leaves it
// running.
func interrupt(t *testing.T, svc *JobService) models.Job {
	t.Helper()

	job, ok, err := svc.repo.AcquireDue(context.Background(), svc.now())
	if err != nil {
		t.Fatalf("acquire a job: %v", err)
	}
	if !ok {
		t.Fatal("expected a job to run")
	}

	return job
}

// enqueueVariant enqueues the job that makes the variant of the media.
func enqueueVariant(t *testing.T, svc *JobService, mediaID string, width int) models.Job {
	t.Helper()

	const mimeType = "image/webp"
	const configVersion = 1

	payload, err := json.Marshal(mediaVariantGeneratePayload{
		MediaID:       mediaID,
		Width:         width,
		MimeType:      mimeType,
		ConfigVersion: configVersion,
	})
	if err != nil {
		t.Fatalf("marshal the payload: %v", err)
	}

	job, err := svc.Enqueue(context.Background(), EnqueueJobInput{
		Type:      JobTypeMediaVariantGenerate,
		UniqueKey: variantGenerateUniqueKey(mediaID, width, mimeType, configVersion),
		Payload:   payload,
	})
	if err != nil {
		t.Fatalf("enqueue the variant job: %v", err)
	}

	return job
}

// drainJobs runs the jobs until there is none left.
func drainJobs(t *testing.T, svc *JobService) {
	t.Helper()

	for i := 0; i < 100; i++ {
		processed, err := svc.processNext(context.Background())
		if err != nil {
			t.Fatalf("process the next job: %v", err)
		}
		if !processed {
			return
		}
	}

	t.Fatal("the jobs did not end")
}

// TestJobInterruptedThreeTimesIsGivenUp checks that a job that Umono stopped
// three times in a row is given up, and that a retry of it starts over.
func TestJobInterruptedThreeTimesIsGivenUp(t *testing.T) {
	db := newJobTestDB(t)
	enqueuer := newJobTestService(db)

	created, err := enqueuer.Enqueue(context.Background(), EnqueueJobInput{Type: "test.job"})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}

	for i := 0; i < 3; i++ {
		svc := startJobs(t, db)
		job := interrupt(t, svc)
		if job.ID != created.ID {
			t.Fatalf("expected the job %q to run, got %q", created.ID, job.ID)
		}
	}

	svc := startJobs(t, db)
	processed, err := svc.processNext(context.Background())
	if err != nil {
		t.Fatalf("process the next job: %v", err)
	}
	if processed {
		t.Fatal("expected no job to run")
	}

	assertJobGivenUp(t, svc, created.ID, ErrJobInterrupted.Error())

	if err := svc.RetryFailed(context.Background(), created.ID); err != nil {
		t.Fatalf("retry the failed job: %v", err)
	}

	for i := 0; i < 3; i++ {
		retry := startJobs(t, db)
		job := interrupt(t, retry)
		if job.ID != created.ID {
			t.Fatalf("expected the job %q to run, got %q", created.ID, job.ID)
		}
	}

	retry := startJobs(t, db)
	processed, err = retry.processNext(context.Background())
	if err != nil {
		t.Fatalf("process the next job: %v", err)
	}
	if processed {
		t.Fatal("expected no job to run")
	}

	assertJobGivenUp(t, retry, created.ID, ErrJobInterrupted.Error())
}

// TestImageThatStopsUmonoIsGivenUpWithAllItsJobs checks that the jobs of the
// image that stops Umono are given up with it, and that the jobs of the other
// images keep running.
func TestImageThatStopsUmonoIsGivenUpWithAllItsJobs(t *testing.T) {
	db := newJobTestDB(t)
	enqueuer := newJobTestService(db)

	enqueueVariant(t, enqueuer, "before", 1)
	for width := 1; width <= 13; width++ {
		enqueueVariant(t, enqueuer, "big", width)
	}

	planPayload, err := json.Marshal(mediaVariantPlanPayload{MediaID: "big"})
	if err != nil {
		t.Fatalf("marshal the payload: %v", err)
	}
	if _, err := enqueuer.Enqueue(context.Background(), EnqueueJobInput{
		Type:      JobTypeMediaVariantPlan,
		UniqueKey: fmt.Sprintf("%s:%s", JobTypeMediaVariantPlan, "big"),
		Payload:   planPayload,
	}); err != nil {
		t.Fatalf("enqueue the plan job: %v", err)
	}

	enqueueVariant(t, enqueuer, "after", 1)
	enqueueVariant(t, enqueuer, "after", 2)

	crashes := 0
	for start := 0; start < 50; start++ {
		svc := startJobs(t, db)

		crashed := false
		for {
			job, ok, err := svc.repo.AcquireDue(context.Background(), svc.now())
			if err != nil {
				t.Fatalf("acquire a job: %v", err)
			}
			if !ok {
				break
			}

			if variantJobMediaID(job) == "big" {
				crashes++
				crashed = true
				break
			}

			if err := svc.repo.MarkDone(context.Background(), job.ID, svc.now()); err != nil {
				t.Fatalf("mark the job done: %v", err)
			}
		}

		if !crashed {
			break
		}
	}

	if crashes != 3 {
		t.Fatalf("expected three crashes, got %d", crashes)
	}

	jobs, err := enqueuer.ListAll(context.Background())
	if err != nil {
		t.Fatalf("list the jobs: %v", err)
	}

	var interrupted, groupInterrupted, done, other int
	for _, job := range jobs {
		switch {
		case job.Status == models.JobStatusFailed && job.LastError != nil && *job.LastError == ErrJobInterrupted.Error():
			interrupted++
		case job.Status == models.JobStatusFailed && job.LastError != nil && *job.LastError == ErrJobGroupInterrupted.Error():
			groupInterrupted++
		case job.Status == models.JobStatusDone:
			done++
		default:
			other++
		}
	}

	if interrupted != 1 {
		t.Fatalf("expected one interrupted job, got %d", interrupted)
	}
	if groupInterrupted != 13 {
		t.Fatalf("expected thirteen group interrupted jobs, got %d", groupInterrupted)
	}
	if done != 3 {
		t.Fatalf("expected three done jobs, got %d", done)
	}
	if other != 0 {
		t.Fatalf("expected no other jobs, got %d", other)
	}
}

// TestJobGivenUpForAnErrorLeavesTheOthers checks that a job that fails is given
// up after its tries, whether it fails with an error or with a panic, and that
// the other jobs keep running.
func TestJobGivenUpForAnErrorLeavesTheOthers(t *testing.T) {
	tests := []struct {
		name      string
		wantError string
		fail      func() error
	}{
		{
			name:      "error",
			wantError: "boom",
			fail:      func() error { return errors.New("boom") },
		},
		{
			name:      "panic",
			wantError: "panic: boom",
			fail:      func() error { panic("boom") },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newJobTestDB(t)
			enqueuer := newJobTestService(db)

			for width := 1; width <= 4; width++ {
				enqueueVariant(t, enqueuer, "media-1", width)
			}

			svc := startJobs(t, db)
			if err := svc.RegisterHandler(JobTypeMediaVariantGenerate, func(_ context.Context, job models.Job, _ JobEnqueuer) error {
				var payload mediaVariantGeneratePayload
				if err := json.Unmarshal(job.Payload, &payload); err != nil {
					return err
				}
				if payload.Width == 1 {
					return test.fail()
				}
				return nil
			}); err != nil {
				t.Fatalf("register the handler: %v", err)
			}

			drainJobs(t, svc)

			jobs, err := enqueuer.ListAll(context.Background())
			if err != nil {
				t.Fatalf("list the jobs: %v", err)
			}
			if len(jobs) != 4 {
				t.Fatalf("expected four jobs, got %d", len(jobs))
			}

			for _, job := range jobs {
				var payload mediaVariantGeneratePayload
				if err := json.Unmarshal(job.Payload, &payload); err != nil {
					t.Fatalf("unmarshal the payload: %v", err)
				}

				if payload.Width == 1 {
					if job.Status != models.JobStatusFailed {
						t.Fatalf("expected the job to be failed, got %q", job.Status)
					}
					if job.Attempts != DefaultJobMaxRetry {
						t.Fatalf("expected %d attempts, got %d", DefaultJobMaxRetry, job.Attempts)
					}
					if job.FinishedAt == nil {
						t.Fatal("expected finished_at")
					}
					if job.LastError == nil || *job.LastError != test.wantError {
						t.Fatalf("expected the last error %q, got %v", test.wantError, job.LastError)
					}
					continue
				}

				if job.Status != models.JobStatusDone {
					t.Fatalf("expected the job %q to be done, got %q", job.ID, job.Status)
				}
			}
		})
	}
}

// TestInterruptedJobRunsFirst checks that a job that was running when Umono
// stopped runs before the jobs that were waiting behind it.
func TestInterruptedJobRunsFirst(t *testing.T) {
	for _, interruptions := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d", interruptions), func(t *testing.T) {
			db := newJobTestDB(t)
			enqueuer := newJobTestService(db)

			for width := 1; width <= 4; width++ {
				enqueueVariant(t, enqueuer, "media-1", width)
			}

			var interrupted models.Job
			for i := 0; i < interruptions; i++ {
				svc := startJobs(t, db)
				interrupted = interrupt(t, svc)
			}

			svc := startJobs(t, db)

			var ran []string
			if err := svc.RegisterHandler(JobTypeMediaVariantGenerate, func(_ context.Context, job models.Job, _ JobEnqueuer) error {
				ran = append(ran, job.ID)
				return nil
			}); err != nil {
				t.Fatalf("register the handler: %v", err)
			}

			drainJobs(t, svc)

			if len(ran) != 4 {
				t.Fatalf("expected four jobs to run, got %d", len(ran))
			}
			if ran[0] != interrupted.ID {
				t.Fatalf("expected the interrupted job %q first, got %q", interrupted.ID, ran[0])
			}

			jobs, err := enqueuer.ListAll(context.Background())
			if err != nil {
				t.Fatalf("list the jobs: %v", err)
			}
			if len(jobs) != 4 {
				t.Fatalf("expected four jobs, got %d", len(jobs))
			}
			for _, job := range jobs {
				if job.Status != models.JobStatusDone {
					t.Fatalf("expected the job %q to be done, got %q", job.ID, job.Status)
				}
			}
		})
	}
}

// assertJobGivenUp checks that the job is failed after its tries, with the
// given error.
func assertJobGivenUp(t *testing.T, svc *JobService, id, wantError string) {
	t.Helper()

	job, err := svc.GetByID(context.Background(), id)
	if err != nil {
		t.Fatalf("get the job: %v", err)
	}
	if job.Status != models.JobStatusFailed {
		t.Fatalf("expected the job to be failed, got %q", job.Status)
	}
	if job.Attempts != DefaultJobMaxRetry {
		t.Fatalf("expected %d attempts, got %d", DefaultJobMaxRetry, job.Attempts)
	}
	if job.FinishedAt == nil {
		t.Fatal("expected finished_at")
	}
	if job.LastError == nil || *job.LastError != wantError {
		t.Fatalf("expected the last error %q, got %v", wantError, job.LastError)
	}
}

// newJobFileDB opens a database in a file, so that another connection can
// hold it while the service writes.
func newJobFileDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "jobs.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Job{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get the sql db: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	return db
}

// TestRecoverInterruptedWaitsForAnotherWriter checks that the recovery waits
// for the writer that holds the database instead of failing at once.
func TestRecoverInterruptedWaitsForAnotherWriter(t *testing.T) {
	db := newJobFileDB(t)
	enqueuer := newJobTestService(db)

	created, err := enqueuer.Enqueue(context.Background(), EnqueueJobInput{Type: "test.job"})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}

	svc := newJobTestService(db)
	interrupt(t, svc)

	ctx := context.Background()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get the sql db: %v", err)
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatalf("get a connection: %v", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("begin the transaction: %v", err)
	}

	rolled := make(chan error, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, err := conn.ExecContext(ctx, "ROLLBACK")
		rolled <- err
	}()

	recovered := newJobTestService(db)
	if err := recovered.recoverInterrupted(ctx); err != nil {
		t.Fatalf("recover the interrupted jobs: %v", err)
	}

	if err := <-rolled; err != nil {
		t.Fatalf("roll the transaction back: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close the connection: %v", err)
	}

	job, err := recovered.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("get the job: %v", err)
	}
	if job.Status != models.JobStatusPending {
		t.Fatalf("expected the job to be pending, got %q", job.Status)
	}
	if job.Attempts != 1 {
		t.Fatalf("expected one attempt, got %d", job.Attempts)
	}
}

// TestNoJobRunsBeforeTheInterruptedOnesAreRecovered checks that no job runs
// while the interrupted ones are not recovered yet.
func TestNoJobRunsBeforeTheInterruptedOnesAreRecovered(t *testing.T) {
	db := newJobFileDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get the sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	enqueuer := newJobTestService(db)

	first, err := enqueuer.Enqueue(context.Background(), EnqueueJobInput{Type: "test.job"})
	if err != nil {
		t.Fatalf("enqueue the first job: %v", err)
	}
	second, err := enqueuer.Enqueue(context.Background(), EnqueueJobInput{Type: "test.job"})
	if err != nil {
		t.Fatalf("enqueue the second job: %v", err)
	}

	for i := 0; i < 3; i++ {
		svc := newJobTestService(db)
		if err := svc.recoverInterrupted(context.Background()); err != nil {
			t.Fatalf("recover the interrupted jobs: %v", err)
		}
		interrupt(t, svc)
	}

	if err := db.Exec("CREATE TRIGGER block_recover BEFORE UPDATE ON jobs WHEN OLD.status = 'processing' BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error; err != nil {
		t.Fatalf("create the trigger: %v", err)
	}

	ran := make(chan string, 10)
	svc := newJobTestService(db)
	svc.recoverDelay = 20 * time.Millisecond
	if err := svc.RegisterHandler("test.job", func(_ context.Context, job models.Job, _ JobEnqueuer) error {
		ran <- job.ID
		return nil
	}); err != nil {
		t.Fatalf("register the handler: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("start the service: %v", err)
	}

	select {
	case id := <-ran:
		t.Fatalf("expected no job to run, got %q", id)
	case <-time.After(200 * time.Millisecond):
	}

	if err := db.Exec("DROP TRIGGER block_recover").Error; err != nil {
		t.Fatalf("drop the trigger: %v", err)
	}

	select {
	case id := <-ran:
		if id != second.ID {
			t.Fatalf("expected the job %q to run, got %q", second.ID, id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected the job to run")
	}

	assertJobGivenUp(t, svc, first.ID, ErrJobInterrupted.Error())
}
