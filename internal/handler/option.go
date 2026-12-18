package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/service"
)

type OptionHandler struct {
	optionService *service.OptionService
}

func NewOptionHandler(os *service.OptionService) *OptionHandler {
	return &OptionHandler{
		optionService: os,
	}
}

func (h *OptionHandler) SaveRobotsTxt(w http.ResponseWriter, r *http.Request) error {
	if err := h.optionService.SaveRobotsTxt(r.FormValue("content")); err != nil {
		if errors.Is(err, service.ErrRobotsTxtTooLarge) {
			return h.renderRobotsTxtStatus(w, r, false)
		}
		return err
	}

	return h.renderRobotsTxtStatus(w, r, true)
}

func (h *OptionHandler) renderRobotsTxtStatus(w http.ResponseWriter, r *http.Request, success bool) error {
	titleKey := "settings.robots_txt.saved"
	messageKey := "settings.robots_txt.saved_description"
	if !success {
		titleKey = "settings.robots_txt.too_large"
		messageKey = "settings.robots_txt.too_large_description"
	}

	return render(w, r, "partials/robots-txt-status", map[string]any{
		"StatusSuccess": success,
		"StatusTitle":   translate(r, titleKey),
		"StatusMessage": translate(r, messageKey),
	})
}

func (h *OptionHandler) SaveSiteURL(w http.ResponseWriter, r *http.Request) error {
	if err := h.optionService.SaveSiteURL(r.FormValue("site_url")); err != nil {
		if errors.Is(err, service.ErrInvalidSiteURL) {
			return h.renderSiteURLStatus(w, r, false)
		}
		return err
	}

	return h.renderSiteURLStatus(w, r, true)
}

func (h *OptionHandler) renderSiteURLStatus(w http.ResponseWriter, r *http.Request, success bool) error {
	sitemapURL := sitemapURLOf(h.optionService.GetSiteURL())
	titleKey := "settings.general.site_url_saved"
	messageKey := "settings.general.site_url_saved_description"
	if !success {
		titleKey = "settings.general.site_url_invalid"
		messageKey = "settings.general.site_url_invalid_description"
		sitemapURL = ""
	} else if sitemapURL == "" {
		messageKey = "settings.general.site_url_cleared_description"
	}

	return render(w, r, "partials/site-url-status", map[string]any{
		"StatusSuccess": success,
		"StatusTitle":   translate(r, titleKey),
		"StatusMessage": translate(r, messageKey),
		"SitemapURL":    sitemapURL,
	})
}

func (h *OptionHandler) SaveUpdateSettings(w http.ResponseWriter, r *http.Request) error {
	interval, err := strconv.Atoi(strings.TrimSpace(r.FormValue("check_interval_hours")))
	if err != nil {
		return h.renderUpdateSettingsForm(w, r, false)
	}

	settings := service.UpdateSettings{
		ChecksEnabled:      r.FormValue("checks_enabled") == "1",
		CheckIntervalHours: interval,
		AutoApplyPatches:   r.FormValue("auto_apply_patches") == "1",
		AutoApplyMinors:    r.FormValue("auto_apply_minors") == "1",
	}

	if err := h.optionService.SaveUpdateSettings(settings); err != nil {
		if errors.Is(err, service.ErrInvalidUpdateCheckInterval) {
			return h.renderUpdateSettingsForm(w, r, false)
		}
		return err
	}

	return h.renderUpdateSettingsForm(w, r, true)
}

func (h *OptionHandler) renderUpdateSettingsForm(w http.ResponseWriter, r *http.Request, success bool) error {
	titleKey := "settings.updates.saved"
	messageKey := "settings.updates.saved_description"
	if !success {
		titleKey = "settings.updates.invalid_interval"
		messageKey = "settings.updates.invalid_interval_description"
	}

	return render(w, r, "partials/settings-updates-form", map[string]any{
		"Updates":       h.optionService.GetUpdateSettings(),
		"Intervals":     service.UpdateCheckIntervalsHours,
		"StatusSuccess": success,
		"StatusTitle":   translate(r, titleKey),
		"StatusMessage": translate(r, messageKey),
	})
}

func (h *OptionHandler) SaveLanguage(w http.ResponseWriter, r *http.Request) error {
	if err := h.optionService.SaveLanguage(r.FormValue("language")); err != nil {
		if errors.Is(err, service.ErrInvalidLanguage) {
			return sendText(w, http.StatusBadRequest, "invalid language")
		}
		return err
	}

	w.Header().Set("HX-Redirect", "/admin/settings/general")
	SendStatus(w, http.StatusOK)
	return nil
}

func (h *OptionHandler) SaveLocalStorageImageUploadLimit(w http.ResponseWriter, r *http.Request) error {
	value := strings.TrimSpace(r.FormValue("limit_mb"))
	if value == "" {
		value = strings.TrimSpace(r.FormValue("value"))
	}

	limitMB, err := strconv.Atoi(value)
	if err != nil {
		return h.renderLocalStorageImageUploadLimitStatus(w, r, false)
	}

	if err := h.optionService.SaveLocalStorageImageUploadLimitMB(limitMB); err != nil {
		if errors.Is(err, service.ErrInvalidLocalStorageImageUploadLimit) {
			return h.renderLocalStorageImageUploadLimitStatus(w, r, false)
		}
		return err
	}

	w.Header().Set("HX-Trigger", "localStorageImageUploadLimitSaved")
	return h.renderLocalStorageImageUploadLimitStatus(w, r, true)
}

func (h *OptionHandler) renderLocalStorageImageUploadLimitStatus(w http.ResponseWriter, r *http.Request, success bool) error {
	titleKey := "settings.storage.local_upload_limit.saved"
	messageKey := "settings.storage.local_upload_limit.saved_description"
	if !success {
		titleKey = "settings.storage.local_upload_limit.invalid"
		messageKey = "settings.storage.local_upload_limit.invalid_description"
	}

	return render(w, r, "partials/local-storage-upload-limit-status", map[string]any{
		"StatusSuccess": success,
		"StatusTitle":   translate(r, titleKey),
		"StatusMessage": translate(r, messageKey),
	})
}
