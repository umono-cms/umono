package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"gorm.io/gorm"
)

const (
	DefaultJobMaxRetry      = 3
	DefaultJobPollInterval  = time.Minute
	DefaultJobRecoverDelay  = 5 * time.Second
	DefaultJobDoneRetention = 14 * 24 * time.Hour
	DefaultJobCleanupEvery  = 24 * time.Hour
)

var (
	ErrJobNotFound         = errors.New("job not found")
	ErrJobTypeRequired     = errors.New("job type required")
	ErrJobPayloadInvalid   = errors.New("job payload invalid")
	ErrJobHandlerRequired  = errors.New("job handler required")
	ErrJobHandlerNotFound  = errors.New("job handler not found")
	ErrJobAlreadyStarted   = errors.New("job service already started")
	ErrJobMaxRetryInvalid  = errors.New("job max retry invalid")
	ErrJobRetentionInvalid = errors.New("job retention invalid")
	ErrJobRetryNotAllowed  = errors.New("job retry not allowed")
	// ErrJobInterrupted is the error of a job that is given up because Umono
	// stopped while it was running, as often as the job may be tried.
	ErrJobInterrupted = errors.New("Umono stopped while this job was running")
	// ErrJobGroupInterrupted is the error of the jobs that are given up with
	// such a job.
	ErrJobGroupInterrupted = errors.New("given up because Umono stopped while another job of the same image was running")
)

type JobEnqueuer interface {
	Enqueue(context.Context, EnqueueJobInput) (models.Job, error)
}

type JobHandler func(context.Context, models.Job, JobEnqueuer) error

var _ JobEnqueuer = jobEnqueuer{}

type JobService struct {
	repo *repository.JobRepository

	mu       sync.RWMutex
	handlers map[string]JobHandler
	group    func(models.Job) string

	started bool
	wake    chan struct{}

	pollInterval    time.Duration
	recoverDelay    time.Duration
	doneRetention   time.Duration
	cleanupInterval time.Duration
	retryDelay      func(int) time.Duration
	now             func() time.Time
}

type EnqueueJobInput struct {
	Type      string
	UniqueKey string
	Payload   []byte
	RunAt     *time.Time
	MaxRetry  int
}

type jobEnqueuer struct {
	service *JobService
}

func (e jobEnqueuer) Enqueue(ctx context.Context, input EnqueueJobInput) (models.Job, error) {
	return e.service.Enqueue(ctx, input)
}

func NewJobService(repo *repository.JobRepository) *JobService {
	return &JobService{
		repo:            repo,
		handlers:        map[string]JobHandler{},
		group:           func(models.Job) string { return "" },
		wake:            make(chan struct{}, 1),
		pollInterval:    DefaultJobPollInterval,
		recoverDelay:    DefaultJobRecoverDelay,
		doneRetention:   DefaultJobDoneRetention,
		cleanupInterval: DefaultJobCleanupEvery,
		retryDelay:      defaultJobRetryDelay,
		now:             time.Now,
	}
}

func (s *JobService) RegisterHandler(jobType string, handler JobHandler) error {
	jobType = strings.TrimSpace(jobType)
	if jobType == "" {
		return ErrJobTypeRequired
	}
	if handler == nil {
		return ErrJobHandlerRequired
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.handlers[jobType] = handler
	s.notify()
	return nil
}

// SetGroup sets the function that returns the group of a job, "" for a job
// without one. When a job is given up because Umono stopped while it was
// running, the waiting jobs of its group are given up with it. It is called
// before Start.
func (s *JobService) SetGroup(group func(models.Job) string) {
	s.group = group
}

func (s *JobService) Enqueue(ctx context.Context, input EnqueueJobInput) (models.Job, error) {
	jobType := strings.TrimSpace(input.Type)
	if jobType == "" {
		return models.Job{}, ErrJobTypeRequired
	}

	var uniqueKey *string
	trimmedUniqueKey := strings.TrimSpace(input.UniqueKey)
	if trimmedUniqueKey != "" {
		existing, err := s.repo.GetByUniqueKey(ctx, trimmedUniqueKey)
		if err == nil {
			return existing, nil
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return models.Job{}, err
		}
		uniqueKey = &trimmedUniqueKey
	}

	payload := input.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if !json.Valid(payload) {
		return models.Job{}, ErrJobPayloadInvalid
	}

	maxRetry := input.MaxRetry
	if maxRetry == 0 {
		maxRetry = DefaultJobMaxRetry
	}
	if maxRetry < 0 {
		return models.Job{}, ErrJobMaxRetryInvalid
	}

	runAt := s.now()
	if input.RunAt != nil {
		runAt = *input.RunAt
	}

	id, err := uuid.NewV7()
	if err != nil {
		return models.Job{}, err
	}

	job := models.Job{
		ID:        id.String(),
		Type:      jobType,
		UniqueKey: uniqueKey,
		Payload:   payload,
		Status:    models.JobStatusPending,
		MaxRetry:  maxRetry,
		RunAt:     runAt,
	}

	job, err = s.repo.Create(ctx, job)
	if err != nil {
		if uniqueKey != nil {
			existing, getErr := s.repo.GetByUniqueKey(ctx, *uniqueKey)
			if getErr == nil {
				return existing, nil
			}
		}
		return models.Job{}, err
	}

	s.notify()
	return job, nil
}

func (s *JobService) GetByID(ctx context.Context, id string) (models.Job, error) {
	job, err := s.repo.GetByID(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Job{}, ErrJobNotFound
	}
	if err != nil {
		return models.Job{}, err
	}

	return job, nil
}

func (s *JobService) ListAll(ctx context.Context) ([]models.Job, error) {
	return s.repo.ListAll(ctx)
}

func (s *JobService) RetryFailed(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrJobNotFound
	}

	job, err := s.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if job.Status != models.JobStatusFailed {
		return ErrJobRetryNotAllowed
	}

	updated, err := s.repo.RetryFailed(ctx, id, s.now())
	if err != nil {
		return err
	}
	if !updated {
		return ErrJobRetryNotAllowed
	}

	s.notify()
	return nil
}

func (s *JobService) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return ErrJobAlreadyStarted
	}
	s.started = true
	s.mu.Unlock()

	go s.run(ctx)
	go s.cleanupLoop(ctx)

	return nil
}

func (s *JobService) CleanupDone(ctx context.Context) (int64, error) {
	if s.doneRetention <= 0 {
		return 0, ErrJobRetentionInvalid
	}

	return s.repo.DeleteDoneBefore(ctx, s.now().Add(-s.doneRetention))
}

// recoverInterrupted deals with the jobs that were running when Umono stopped.
// A restart, a power cut and a crash leave the same trace, so all of them
// count as an attempt.
func (s *JobService) recoverInterrupted(ctx context.Context) error {
	return s.repo.RecoverInterrupted(ctx, s.group, ErrJobInterrupted.Error(), ErrJobGroupInterrupted.Error(), s.now())
}

func (s *JobService) run(ctx context.Context) {
	// No job runs before the interrupted ones are dealt with: it could be one
	// that has to be given up.
	for {
		err := s.recoverInterrupted(ctx)
		if err == nil {
			break
		}
		log.Printf("error: recover the interrupted jobs: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.recoverDelay):
		}
	}

	for {
		for {
			processed, err := s.processNext(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil || !processed {
				break
			}
		}

		wait := s.nextWait(ctx)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}

func (s *JobService) cleanupLoop(ctx context.Context) {
	_, _ = s.CleanupDone(ctx)

	ticker := time.NewTicker(s.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.CleanupDone(ctx)
		}
	}
}

func (s *JobService) processNext(ctx context.Context) (bool, error) {
	now := s.now()
	job, ok, err := s.repo.AcquireDue(ctx, now)
	if err != nil || !ok {
		return ok, err
	}

	handler := s.handler(job.Type)
	if handler == nil {
		err = ErrJobHandlerNotFound
	} else {
		err = runJob(ctx, handler, job, jobEnqueuer{service: s})
	}

	finishedAt := s.now()
	if err == nil {
		return true, s.repo.MarkDone(ctx, job.ID, finishedAt)
	}

	message := err.Error()
	if job.Attempts >= job.MaxRetry {
		return true, s.repo.MarkFailed(ctx, job.ID, message, finishedAt)
	}

	return true, s.repo.MarkRetry(ctx, job.ID, message, finishedAt.Add(s.retryDelay(job.Attempts)), finishedAt)
}

// runJob runs handler and returns a panic in it as an error, so a bug in the
// code of a job counts as a failed attempt and does not end Umono.
func runJob(ctx context.Context, handler JobHandler, job models.Job, enqueuer JobEnqueuer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("error: job %s (%s): panic: %v\n%s", job.ID, job.Type, r, debug.Stack())
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	return handler(ctx, job, enqueuer)
}

func (s *JobService) handler(jobType string) JobHandler {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.handlers[jobType]
}

func (s *JobService) nextWait(ctx context.Context) time.Duration {
	next, err := s.repo.NextRunAt(ctx)
	if err != nil || next == nil {
		return s.pollInterval
	}

	wait := next.Sub(s.now())
	if wait < 0 {
		return 0
	}

	return wait
}

func (s *JobService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func defaultJobRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}

	return time.Duration(attempt*attempt) * time.Minute
}
