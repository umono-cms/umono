package handler

import (
	"net/http"
	"time"

	"github.com/umono-cms/umono/internal/service"
)

// AdminAPIHandler answers the requests of the Admin API. The middleware of
// the Admin API authenticates them before.
type AdminAPIHandler struct {
	updates *service.UpdateStatusService
}

// NewAdminAPIHandler returns the handler of the Admin API.
func NewAdminAPIHandler(updates *service.UpdateStatusService) *AdminAPIHandler {
	return &AdminAPIHandler{updates: updates}
}

// Updates answers GET /_api/admin/v1/updates with the status of the updates
// as JSON. An authenticated request always gets 200: a stuck update shows in
// attention, not in the status code.
func (h *AdminAPIHandler) Updates(w http.ResponseWriter, r *http.Request) error {
	status, err := h.updates.Status()
	if err != nil {
		return err
	}

	return sendJSON(w, http.StatusOK, newAdminAPIUpdates(status))
}

// adminAPIUpdates is the answer of GET /_api/admin/v1/updates. blocked,
// unverified_release and restart_pending are in it only when there is such
// an update; they are never null.
type adminAPIUpdates struct {
	Attention         bool                   `json:"attention"`
	Reasons           []string               `json:"reasons"`
	ChecksEnabled     bool                   `json:"checks_enabled"`
	Installed         string                 `json:"installed"`
	Available         string                 `json:"available,omitempty"`
	Blocked           *adminAPIBlocked       `json:"blocked,omitempty"`
	UnverifiedRelease *adminAPIVersion       `json:"unverified_release,omitempty"`
	RestartPending    *adminAPIVersion       `json:"restart_pending,omitempty"`
	MinorSupported    bool                   `json:"minor_supported"`
	LastCheck         *adminAPILastCheck     `json:"last_check,omitempty"`
	History           []adminAPIHistoryEntry `json:"history"`
}

// adminAPIBlocked is an update that is not applied: the stage where it got
// stuck, check or rollback, its reason and its detail.
type adminAPIBlocked struct {
	Version string `json:"version"`
	Stage   string `json:"stage"`
	Reason  string `json:"reason"`
	Detail  string `json:"detail"`
}

// adminAPIVersion is an update of the answer that carries only its version.
type adminAPIVersion struct {
	Version string `json:"version"`
}

// adminAPILastCheck is the last round of the update checks. error is the
// kind of a failed round and status the HTTP status of an http_error; a
// successful round has neither.
type adminAPILastCheck struct {
	At     string `json:"at"`
	Host   string `json:"host"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Status int    `json:"status,omitempty"`
}

// adminAPIHistoryEntry is an applied update and when it was confirmed.
type adminAPIHistoryEntry struct {
	Version string `json:"version"`
	At      string `json:"at"`
}

// newAdminAPIUpdates returns the answer of GET /_api/admin/v1/updates for
// status.
func newAdminAPIUpdates(status service.UpdateStatus) adminAPIUpdates {
	answer := adminAPIUpdates{
		Attention:      status.Attention,
		Reasons:        status.Reasons,
		ChecksEnabled:  status.ChecksEnabled,
		Installed:      status.Installed,
		Available:      status.Available,
		MinorSupported: status.MinorSupported,
	}

	if answer.Reasons == nil {
		answer.Reasons = []string{}
	}

	if status.Blocked != nil {
		answer.Blocked = &adminAPIBlocked{
			Version: status.Blocked.Version,
			Stage:   status.Blocked.Stage,
			Reason:  status.Blocked.Reason,
			Detail:  status.Blocked.Detail,
		}
	}

	if status.UnverifiedRelease != "" {
		answer.UnverifiedRelease = &adminAPIVersion{Version: status.UnverifiedRelease}
	}

	if status.RestartPending != nil {
		answer.RestartPending = &adminAPIVersion{Version: status.RestartPending.Version}
	}

	if status.LastCheck != nil {
		last := &adminAPILastCheck{
			At:   adminAPITime(status.LastCheck.At),
			Host: status.LastCheck.Host,
			OK:   status.LastCheck.OK,
		}
		if !status.LastCheck.OK {
			last.Error = status.LastCheck.Error
			if status.LastCheck.Error == service.UpdateCheckHTTPError {
				last.Status = status.LastCheck.Status
			}
		}
		answer.LastCheck = last
	}

	answer.History = make([]adminAPIHistoryEntry, 0, len(status.History))
	for _, entry := range status.History {
		answer.History = append(answer.History, adminAPIHistoryEntry{
			Version: entry.Version,
			At:      adminAPITime(entry.At),
		})
	}

	return answer
}

// adminAPITime formats t for the answers of the Admin API: RFC 3339 in UTC,
// to the second, as 2026-11-28T09:00:00Z.
func adminAPITime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
