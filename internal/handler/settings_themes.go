package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/umono-cms/themecore"
	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/view"
)

// hostPlaceholder is the part of a translated text that carries the host of
// the registry.
const hostPlaceholder = "{{host}}"

// RenderThemes renders the theme management page.
func (h *settingsHandler) RenderThemes(w http.ResponseWriter, r *http.Request) error {
	return h.renderThemes(w, r, "", "")
}

// renderThemes renders the theme management page with the outcome of an
// action: message on success, failure on failure.
func (h *settingsHandler) renderThemes(w http.ResponseWriter, r *http.Request, message, failure string) error {
	partial := "partials/settings-themes"
	layouts := []string{"layouts/settings", "layouts/admin"}
	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-themes"
		layouts = []string{}
	}
	list, err := h.themeService.List()
	if err != nil {
		return err
	}
	return render(w, r, partial, map[string]any{
		"SettingsUl":              h.settingsUl(r, "themes"),
		"ThemesPage":              view.NewThemesPage(list),
		"Message":                 message,
		"Failure":                 failure,
		"ActivateConfirmRegistry": h.translateHost(r, "settings.themes.activate_confirm_registry"),
		"ActivateConfirmStored":   h.translateHost(r, "settings.themes.activate_confirm_stored"),
	}, layouts...)
}

// translateHost translates key and puts the host of the registry in place of
// its {{host}} placeholder.
func (h *settingsHandler) translateHost(r *http.Request, key string) string {
	return strings.ReplaceAll(translate(r, key), hostPlaceholder, h.themeService.RegistryHost())
}

// RenderThemePages lists the pages of a group bound to a newer minor than the
// contract reference in the query, so the site owner can find what keeps a
// theme from being selected. A bad reference goes back to the themes screen.
func (h *settingsHandler) RenderThemePages(w http.ResponseWriter, r *http.Request) error {
	ref, err := models.ParseContractRef(r.URL.Query().Get("contract"))
	if err != nil {
		Redirect(w, "/admin/settings/themes", http.StatusSeeOther)
		return nil
	}
	partial := "partials/settings-theme-pages"
	layouts := []string{"layouts/settings", "layouts/admin"}
	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-theme-pages"
		layouts = []string{}
	}
	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, "themes"),
		"ThemePages": view.NewThemePagesView(ref, h.themeService.UncoveredPages(ref)),
	}, layouts...)
}

// failure joins the translated headline of a failed action and its reason.
// An error that wraps themecore.ErrOutdated is shown as the out of date
// message instead of its raw text. An error that wraps trust.ErrSignature is
// shown as one message, the contract in the package is not the published
// contract, whatever step of the verification failed.
func failure(r *http.Request, key string, err error) string {
	if errors.Is(err, themecore.ErrOutdated) {
		return translate(r, key) + ": " + translate(r, "settings.themes.outdated")
	}
	if errors.Is(err, trust.ErrSignature) {
		return translate(r, key) + ": " + translate(r, "settings.themes.contract_signature")
	}
	return translate(r, key) + ": " + err.Error()
}

// ActivateTheme activates the installed theme at the form's path.
func (h *settingsHandler) ActivateTheme(w http.ResponseWriter, r *http.Request) error {
	candidate, err := h.themeService.Activate(r.Context(), r.FormValue("path"))
	if err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.activate_failed", err))
	}
	note := "settings.themes.verified_stored"
	if candidate.Asked {
		note = "settings.themes.verified_registry"
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.activated")+" "+h.translateHost(r, note), "")
}

// DeactivateTheme deactivates the active theme of the group of the form's
// contract.
func (h *settingsHandler) DeactivateTheme(w http.ResponseWriter, r *http.Request) error {
	ref, err := models.ParseContractRef(r.FormValue("contract"))
	if err != nil {
		SendStatus(w, http.StatusBadRequest)
		return nil
	}
	if err := h.themeService.Deactivate(ref.Group()); err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.deactivate_failed", err))
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.deactivated"), "")
}

// RetryTheme reruns the checks of loading for the broken active theme of the
// group of the form's contract.
func (h *settingsHandler) RetryTheme(w http.ResponseWriter, r *http.Request) error {
	ref, err := models.ParseContractRef(r.FormValue("contract"))
	if err != nil {
		SendStatus(w, http.StatusBadRequest)
		return nil
	}
	if err := h.themeService.Retry(r.Context(), ref.Group()); err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.retry_failed", err))
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.retried"), "")
}

// ApplyPending uses the new content of the pending install at the form's
// path.
func (h *settingsHandler) ApplyPending(w http.ResponseWriter, r *http.Request) error {
	if err := h.themeService.ApplyPending(r.Context(), r.FormValue("path")); err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.apply_failed", err))
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.applied"), "")
}

// RejectPending deletes the pending install at the form's path.
func (h *settingsHandler) RejectPending(w http.ResponseWriter, r *http.Request) error {
	if err := h.themeService.RejectPending(r.FormValue("path")); err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.reject_failed", err))
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.rejected"), "")
}

// DeleteContractRecord deletes the stored record of the form's contract.
func (h *settingsHandler) DeleteContractRecord(w http.ResponseWriter, r *http.Request) error {
	ref, err := models.ParseContractRef(r.FormValue("contract"))
	if err != nil {
		SendStatus(w, http.StatusBadRequest)
		return nil
	}
	if err := h.themeService.DeleteContract(ref); err != nil {
		return h.renderThemes(w, r, "", failure(r, "settings.themes.delete_failed", err))
	}
	return h.renderThemes(w, r, translate(r, "settings.themes.record_deleted"), "")
}
