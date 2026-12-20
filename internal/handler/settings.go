package handler

import (
	"net/http"
	"path"
	"strings"

	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

type settingsHandler struct {
	settingsService      *service.SettingsService
	optionService        *service.OptionService
	sitePageService      *service.SitePageService
	storageService       *service.StorageService
	themeService         *service.ThemeService
	adminAPITokenService *service.AdminAPITokenService
	updateStatusService  *service.UpdateStatusService
}

func NewSettingsHandler(ss *service.SettingsService, os *service.OptionService, sps *service.SitePageService, sts *service.StorageService, ts *service.ThemeService, ats *service.AdminAPITokenService, uss *service.UpdateStatusService) *settingsHandler {
	return &settingsHandler{
		settingsService:      ss,
		optionService:        os,
		sitePageService:      sps,
		storageService:       sts,
		themeService:         ts,
		adminAPITokenService: ats,
		updateStatusService:  uss,
	}
}

func (h *settingsHandler) Index(w http.ResponseWriter, r *http.Request) error {
	menuItems := h.settingsService.MenuItems()
	if len(menuItems) == 0 {
		SendStatus(w, http.StatusOK)
		return nil
	}

	Redirect(w, "/admin/settings/"+menuItems[0].Slug, http.StatusFound)
	return nil
}

func (h *settingsHandler) Render404Page(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-404-page"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-404-page"
		layouts = []string{}
	}

	var title, content string
	page, err := h.sitePageService.GetNotFoundPageSource()
	if err == nil {
		title, content = page.Name, page.Content
	}
	defaultTitle, defaultContent := localizedNotFoundDefaults(r)

	previewContent := content
	if content == "" && page.ContractID == nil {
		previewContent = defaultContent
	}

	output, diagnostics := sitePagePreviewBound(r.Context(), h.sitePageService, 0, previewContent, page.ContractID, page.LayoutID)
	return render(w, r, partial, map[string]any{
		"SettingsUl":     h.settingsUl(r, path.Base(r.URL.Path)),
		"DefaultTitle":   defaultTitle,
		"DefaultContent": defaultContent,
		"Title":          title,
		"Content":        content,
		"Output":         output,
		"Diagnostics":    diagnostics,
		"Layout":         layoutField(translatorOf(r), h.themeService, page, bindingString(page.ContractID, page.LayoutID)),
	}, layouts...)
}

func (h *settingsHandler) RenderRobotsTxt(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-robots-txt"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-robots-txt"
		layouts = []string{}
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, path.Base(r.URL.Path)),
		"Content":    h.optionService.GetRobotsTxt(),
	}, layouts...)
}

func (h *settingsHandler) RenderGeneral(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-general"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-general"
		layouts = []string{}
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, path.Base(r.URL.Path)),
		"Language":   h.optionService.GetLanguage(),
		"Languages":  h.optionService.SupportedLanguages(),
		"SiteURL":    h.optionService.GetSiteURL(),
		"SitemapURL": sitemapURLOf(h.optionService.GetSiteURL()),
	}, layouts...)
}

func (h *settingsHandler) RenderUpdates(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-updates"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-updates"
		layouts = []string{}
	}

	status, err := h.updateStatusService.Status()
	if err != nil {
		return err
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, path.Base(r.URL.Path)),
		"Updates":    h.optionService.GetUpdateSettings(),
		"Intervals":  service.UpdateCheckIntervalsHours,
		"Status":     newUpdatesPageData(status),
	}, layouts...)
}

// DismissUpdateNotice dismisses the notice of the applied update of the
// version of the form and answers with nothing, so htmx removes the notice.
func (h *settingsHandler) DismissUpdateNotice(w http.ResponseWriter, r *http.Request) error {
	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		return errBadRequest
	}
	if err := h.updateStatusService.DismissAppliedNotice(version); err != nil {
		return err
	}
	return sendText(w, http.StatusOK, "")
}

func (h *settingsHandler) RenderAbout(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-about"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-about"
		layouts = []string{}
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, path.Base(r.URL.Path)),
	}, layouts...)
}

func (h *settingsHandler) settingsUl(r *http.Request, activeSlug string) []view.SettingsLi {
	ul := []view.SettingsLi{}
	translator := translatorOf(r)
	for _, mi := range h.settingsService.MenuItems() {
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

func isSettingsContentSwap(r *http.Request) bool {
	if r.Header.Get("HX-Request") != "true" {
		return false
	}

	switch r.Header.Get("HX-Target") {
	case "settings-content", "settings-general-content", "settings-404-page-content", "settings-robots-txt-content", "settings-about-content", "settings-storage-content", "settings-themes-content", "settings-theme-pages-content", "settings-updates-content", "settings-admin-api-content":
		return true
	default:
		return false
	}
}

// sitemapURLOf returns the address of sitemap.xml under siteURL, or "" when
// the site address is not set.
func sitemapURLOf(siteURL string) string {
	if siteURL == "" {
		return ""
	}
	return siteURL + "/sitemap.xml"
}
