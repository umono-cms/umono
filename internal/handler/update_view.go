package handler

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/umono-cms/umono/internal/service"
)

// updateReleaseNotesURL is the address of the release notes of a version of
// Umono, with the version, as 0.11.3, in place of %s.
const updateReleaseNotesURL = "https://github.com/umono-cms/umono/releases/tag/v%s"

// updateKnownReasons are the reasons of a stuck update that have a text of
// their own. Another reason is shown as it is.
var updateKnownReasons = []string{"theme", "migration", "database", "check_error", "check_timeout", "startup", "crash"}

// updateKnownErrors are the kinds of a failed round of the update checks that
// have a message of their own.
var updateKnownErrors = []string{service.UpdateCheckUnreachable, service.UpdateCheckHTTPError, service.UpdateCheckTooLarge, service.UpdateCheckInvalidResponse, service.UpdateCheckChecksumMismatch, service.UpdateCheckLocalError}

// The ways out of a stuck update that its alert shows.
const (
	updateExitTheme    = "theme"    // the check of the new version refuses an active theme: the three ways out
	updateExitRetry    = "retry"    // the check failed for another reason: Umono tries again at every round
	updateExitRollback = "rollback" // the new version was rolled back: Umono tries the next release
)

// updateAlerts are the alerts about the updates that every page of the admin
// interface shows above its content.
type updateAlerts struct {
	// Installed is the version the site is on.
	Installed string
	// Available is the latest release that the update checks found.
	Available string
	// Blocked is the stuck update, nil when none is stuck.
	Blocked *updateBlockedAlert
	// MinorUnsupported reports that the minor of the site gets no more
	// patches.
	MinorUnsupported bool
	// UnverifiedRelease is the release whose signature does not verify, "" for
	// none.
	UnverifiedRelease string
	// PatchAvailable is the newer patch found while the patch setting is off,
	// "" for none.
	PatchAvailable string
	// Applied is the notice of the latest applied update, nil when there is
	// none or it was dismissed.
	Applied *updateHistoryItem
}

// updateBlockedAlert is the alert of a stuck update.
type updateBlockedAlert struct {
	Version string
	Stage   string
	Reason  string
	Detail  string
	// ReasonKey is the translation key of a known reason, "" for another.
	ReasonKey string
	// Exit is updateExitTheme, updateExitRetry or updateExitRollback.
	Exit string
}

// updateHistoryItem is an applied update as the admin interface shows it.
type updateHistoryItem struct {
	Version  string
	At       string
	NotesURL string
}

// updatesPageData is the status of the updates as the Updates page shows it.
type updatesPageData struct {
	DevelopmentBuild bool
	DevMode          bool
	ChecksEnabled    bool
	Installed        string
	Available        string
	// StateKeys are the translation keys of the state of the updates, one
	// per reason of attention. It is empty when nothing asks for attention.
	StateKeys []string
	// LastCheck is the last round of the update checks, nil when there was
	// none.
	LastCheck *updateLastCheck
	// RestartPending is the version that umono upgrade put in place and that
	// waits for a restart, nil when none waits.
	RestartPending *service.UpdateRestartPending
	// History are the applied updates, the newest first.
	History []updateHistoryItem
}

// updateLastCheck is the last round of the update checks as the Updates page
// shows it.
type updateLastCheck struct {
	At   string
	Host string
	OK   bool
	// ErrorKey is the translation key of the message of the kind of a failed
	// round.
	ErrorKey string
	// Status is the HTTP status of an http_error, 0 otherwise.
	Status int
	// Message is the error of a failed round itself.
	Message string
}

// newUpdateAlerts returns the alerts of status, nil when there is nothing to
// show.
func newUpdateAlerts(status service.UpdateStatus) *updateAlerts {
	alerts := updateAlerts{Installed: status.Installed, Available: status.Available}

	if slices.Contains(status.Reasons, service.UpdateAttentionBlocked) && status.Blocked != nil {
		blocked := &updateBlockedAlert{
			Version: status.Blocked.Version,
			Stage:   status.Blocked.Stage,
			Reason:  status.Blocked.Reason,
			Detail:  status.Blocked.Detail,
		}
		if slices.Contains(updateKnownReasons, status.Blocked.Reason) {
			blocked.ReasonKey = "updates.reason." + status.Blocked.Reason
		}
		switch {
		case status.Blocked.Stage == service.UpdateStageRollback:
			blocked.Exit = updateExitRollback
		case status.Blocked.Stage == service.UpdateStageCheck && status.Blocked.Reason == "theme":
			blocked.Exit = updateExitTheme
		default:
			blocked.Exit = updateExitRetry
		}
		alerts.Blocked = blocked
	}

	alerts.MinorUnsupported = slices.Contains(status.Reasons, service.UpdateAttentionMinorUnsupported)

	if slices.Contains(status.Reasons, service.UpdateAttentionUnverifiedRelease) {
		alerts.UnverifiedRelease = status.UnverifiedRelease
	}

	if slices.Contains(status.Reasons, service.UpdateAttentionPatchAvailable) {
		alerts.PatchAvailable = status.PatchAvailable
	}

	if status.AppliedNotice != nil {
		applied := newUpdateHistoryItem(*status.AppliedNotice)
		alerts.Applied = &applied
	}

	if alerts.Blocked == nil && !alerts.MinorUnsupported && alerts.UnverifiedRelease == "" && alerts.PatchAvailable == "" && alerts.Applied == nil {
		return nil
	}

	return &alerts
}

// newUpdatesPageData returns the status of the updates as the Updates page
// shows it.
func newUpdatesPageData(status service.UpdateStatus) updatesPageData {
	data := updatesPageData{
		DevelopmentBuild: status.DevelopmentBuild,
		DevMode:          status.DevMode,
		ChecksEnabled:    status.ChecksEnabled,
		Installed:        status.Installed,
		Available:        status.Available,
		RestartPending:   status.RestartPending,
		StateKeys:        []string{},
		History:          []updateHistoryItem{},
	}

	for _, reason := range status.Reasons {
		data.StateKeys = append(data.StateKeys, "settings.updates.state_"+reason)
	}

	if status.LastCheck != nil {
		check := &updateLastCheck{
			At:   formatUpdateTime(status.LastCheck.At),
			Host: status.LastCheck.Host,
			OK:   status.LastCheck.OK,
		}
		if !status.LastCheck.OK {
			if slices.Contains(updateKnownErrors, status.LastCheck.Error) {
				check.ErrorKey = "settings.updates.error." + status.LastCheck.Error
			} else {
				check.ErrorKey = "settings.updates.error.unknown"
			}
			if status.LastCheck.Error == service.UpdateCheckHTTPError {
				check.Status = status.LastCheck.Status
			}
			check.Message = status.LastCheck.Message
		}
		data.LastCheck = check
	}

	for _, entry := range status.History {
		data.History = append(data.History, newUpdateHistoryItem(entry))
	}

	return data
}

// newUpdateHistoryItem returns the applied update as the admin interface
// shows it.
func newUpdateHistoryItem(entry service.UpdateHistoryEntry) updateHistoryItem {
	return updateHistoryItem{
		Version:  entry.Version,
		At:       formatUpdateTime(entry.At),
		NotesURL: fmt.Sprintf(updateReleaseNotesURL, entry.Version),
	}
}

// formatUpdateTime formats a moment of the updates as the admin interface
// shows it: in the local time zone, as 2026-11-28 09:00:00.
func formatUpdateTime(t time.Time) string {
	return t.Local().Format(time.DateTime)
}

// updateStatusKey is the key of the context value that holds the status of
// the updates of a request of the admin interface.
type updateStatusKey struct{}

// WithUpdateStatus returns a copy of r whose context holds status, so the
// views of the admin interface show its alerts.
func WithUpdateStatus(r *http.Request, status service.UpdateStatus) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), updateStatusKey{}, status))
}

// updateAlertsOf returns the alerts of the status of the updates that the
// context of r holds, nil when it holds none or there is nothing to show.
func updateAlertsOf(r *http.Request) *updateAlerts {
	status, ok := r.Context().Value(updateStatusKey{}).(service.UpdateStatus)
	if !ok {
		return nil
	}
	return newUpdateAlerts(status)
}
