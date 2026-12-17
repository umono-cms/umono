package handler

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

type systemHandler struct {
	systemService   *service.SystemService
	jobService      *service.JobService
	sitePageService *service.SitePageService
}

func NewSystemHandler(ss *service.SystemService, js *service.JobService, sps *service.SitePageService) *systemHandler {
	return &systemHandler{
		systemService:   ss,
		jobService:      js,
		sitePageService: sps,
	}
}

func (h *systemHandler) Index(w http.ResponseWriter, r *http.Request) error {
	menuItems := h.systemService.MenuItems()
	if len(menuItems) == 0 {
		SendStatus(w, http.StatusOK)
		return nil
	}

	Redirect(w, "/admin/system/"+menuItems[0].Slug, http.StatusFound)
	return nil
}

func (h *systemHandler) RenderJobs(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/system-jobs"
	layouts := []string{"layouts/system", "layouts/admin"}

	if isSystemContentSwap(r) {
		partial = "partials/htmx/system-jobs"
		layouts = []string{}
	}

	jobs, err := h.jobService.ListAll(r.Context())
	if err != nil {
		return errInternalServerError
	}

	return render(w, r, partial, map[string]any{
		"SystemUl":   h.systemUl(r, path.Base(r.URL.Path)),
		"Jobs":       buildSystemJobs(r, jobs),
		"RetryLabel": translate(r, "system.jobs.retry"),
	}, layouts...)
}

func (h *systemHandler) RenderErrors(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/system-errors"
	layouts := []string{"layouts/system", "layouts/admin"}

	if isSystemContentSwap(r) {
		partial = "partials/htmx/system-errors"
		layouts = []string{}
	}

	notFoundTitle, _ := localizedNotFoundDefaults(r)
	return render(w, r, partial, map[string]any{
		"SystemUl":    h.systemUl(r, path.Base(r.URL.Path)),
		"Diagnostics": view.PublishedDiagnostics(h.sitePageService.PublishedDiagnostics(), notFoundTitle),
	}, layouts...)
}

func (h *systemHandler) RetryJob(w http.ResponseWriter, r *http.Request) error {
	err := h.jobService.RetryFailed(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, service.ErrJobNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		if errors.Is(err, service.ErrJobRetryNotAllowed) {
			SendStatus(w, http.StatusBadRequest)
			return nil
		}
		return errInternalServerError
	}

	return h.RenderJobs(w, r)
}

func (h *systemHandler) systemUl(r *http.Request, activeSlug string) []view.SettingsLi {
	ul := []view.SettingsLi{}
	translator := translatorOf(r)
	for _, mi := range h.systemService.MenuItems() {
		title := mi.TitleKey
		if translator != nil {
			title = translator.T(mi.TitleKey)
		}

		ul = append(ul, view.SettingsLi{
			Title:    title,
			Slug:     mi.Slug,
			IsActive: mi.Slug == activeSlug,
		})
	}
	return ul
}

type systemJobRow struct {
	ID             string
	Type           string
	Status         string
	StatusLabel    string
	StatusClasses  string
	Attempts       string
	RunAt          string
	LastError      string
	UpdatedAt      string
	CreatedAt      string
	CanRetry       bool
	RetryURL       string
	RetryAriaLabel string
}

func buildSystemJobs(r *http.Request, jobs []models.Job) []systemJobRow {
	rows := make([]systemJobRow, 0, len(jobs))
	for _, job := range jobs {
		rows = append(rows, systemJobRow{
			ID:             job.ID,
			Type:           job.Type,
			Status:         job.Status,
			StatusLabel:    jobStatusLabel(r, job.Status),
			StatusClasses:  jobStatusClasses(job.Status),
			Attempts:       jobAttempts(job),
			RunAt:          formatJobTime(job.RunAt),
			LastError:      jobLastError(r, job.LastError),
			UpdatedAt:      formatJobTime(job.UpdatedAt),
			CreatedAt:      formatJobTime(job.CreatedAt),
			CanRetry:       job.Status == models.JobStatusFailed,
			RetryURL:       "/admin/system/jobs/" + job.ID + "/retry",
			RetryAriaLabel: translate(r, "system.jobs.retry"),
		})
	}
	return rows
}

func jobStatusLabel(r *http.Request, status string) string {
	switch status {
	case models.JobStatusFailed:
		return translate(r, "system.jobs.status.failed")
	case models.JobStatusProcessing:
		return translate(r, "system.jobs.status.processing")
	case models.JobStatusPending:
		return translate(r, "system.jobs.status.pending")
	case models.JobStatusDone:
		return translate(r, "system.jobs.status.done")
	default:
		return status
	}
}

func jobStatusClasses(status string) string {
	switch status {
	case models.JobStatusFailed:
		return "border-red-500/25 bg-red-500/10 text-red-200"
	case models.JobStatusProcessing:
		return "border-sky-500/25 bg-sky-500/10 text-sky-200"
	case models.JobStatusPending:
		return "border-amber-500/25 bg-amber-500/10 text-amber-100"
	case models.JobStatusDone:
		return "border-emerald-500/25 bg-emerald-500/10 text-emerald-200"
	default:
		return "border-neutral-700 bg-neutral-800 text-neutral-300"
	}
}

func jobAttempts(job models.Job) string {
	return fmt.Sprintf("%d / %d", job.Attempts, job.MaxRetry)
}

func jobLastError(r *http.Request, lastError *string) string {
	if lastError == nil || *lastError == "" {
		return translate(r, "system.jobs.empty_value")
	}
	return *lastError
}

func formatJobTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format(time.DateTime)
}

func isSystemContentSwap(r *http.Request) bool {
	if r.Header.Get("HX-Request") != "true" {
		return false
	}

	switch r.Header.Get("HX-Target") {
	case "system-content", "system-jobs-content", "system-errors-content":
		return true
	default:
		return false
	}
}
