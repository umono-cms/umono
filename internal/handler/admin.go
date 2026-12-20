package handler

import (
	"context"
	"html/template"
	"net/http"
	"strconv"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

// TODO: Refactor: remove h.build* funcs
type adminHandler struct {
	sitePageService  *service.SitePageService
	componentService *service.ComponentService
	themeService     *service.ThemeService
}

func NewAdminHandler(sps *service.SitePageService, cs *service.ComponentService, ts *service.ThemeService) *adminHandler {
	return &adminHandler{
		sitePageService:  sps,
		componentService: cs,
		themeService:     ts,
	}
}

// Index sends a full page request to the editor of the first site page, or
// to a new site page when there is none. An htmx request gets that editor as
// a whole page in layouts/admin, like the other parts of the admin
// interface, so it carries the alerts about the updates.
func (h *adminHandler) Index(w http.ResponseWriter, r *http.Request) error {
	sitePages, _ := h.sitePageService.GetPage(0)
	translator := translatorOf(r)

	var target string
	var sitePage models.SitePage

	if len(sitePages) > 0 {
		target = "/admin/site-pages/" + strconv.FormatUint(uint64(sitePages[0].ID), 10)
		sitePage = sitePages[0]
	} else {
		target = "/admin/site-pages/new"
	}

	if r.Header.Get("HX-Request") != "true" {
		Redirect(w, target, http.StatusFound)
		return nil
	}

	w.Header().Set("HX-Push-Url", target)

	return render(w, r, "pages/admin", map[string]any{
		"SitePageEditor": h.buildSitePageEditor(r.Context(), sitePage, translator),
		"SitePageUl":     sitePageList(h.sitePageService, 0, sitePage.ID),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	}, "layouts/admin")
}

func (h *adminHandler) RenderAdminSitePage(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		SendStatus(w, 400)
		return nil
	}

	sitePage, err := h.sitePageService.GetByID(uint(id))
	if err != nil {
		SendStatus(w, 404)
		return nil
	}

	return render(w, r, "pages/admin", map[string]any{
		"SitePageEditor": h.buildSitePageEditor(r.Context(), sitePage, translatorOf(r)),
		"SitePageUl":     sitePageList(h.sitePageService, 0, sitePage.ID),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	}, "layouts/admin")
}

func (h *adminHandler) RenderAdminSitePageEditor(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		SendStatus(w, 400)
		return nil
	}

	sitePage, err := h.sitePageService.GetByID(uint(id))
	if id != 0 && err != nil {
		SendStatus(w, 404)
		return nil
	}

	return render(w, r, "partials/htmx/site-page-editor", map[string]any{
		"SitePageEditor": h.buildSitePageEditor(r.Context(), sitePage, translatorOf(r)),
		"SitePageUl":     sitePageList(h.sitePageService, 0, sitePage.ID),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	})
}

func (h *adminHandler) RenderAdminComponent(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		SendStatus(w, 400)
		return nil
	}

	comp, err := h.componentService.GetByID(uint(id))
	if err != nil {
		SendStatus(w, 404)
		return nil
	}

	return render(w, r, "pages/admin", map[string]any{
		"ComponentMode":   true,
		"ComponentEditor": h.buildComponentEditor(r.Context(), comp, translatorOf(r)),
		"ComponentUl":     componentList(h.componentService, 0, comp.ID),
		"SitePageUl":      sitePageList(h.sitePageService, 0, 0),
	}, "layouts/admin")
}

// RenderSitePageList renders the page of the site page sidebar at the offset
// query parameter, followed by the button for the next page.
func (h *adminHandler) RenderSitePageList(w http.ResponseWriter, r *http.Request) error {
	offset := queryInt(r, "offset")
	active := queryInt(r, "active")
	if active < 0 {
		active = 0
	}

	return render(w, r, "partials/htmx/site-page-list", map[string]any{
		"SitePageUl": sitePageList(h.sitePageService, offset, uint(active)),
	})
}

// RenderComponentList renders the page of the component sidebar at the offset
// query parameter, followed by the button for the next page.
func (h *adminHandler) RenderComponentList(w http.ResponseWriter, r *http.Request) error {
	offset := queryInt(r, "offset")
	active := queryInt(r, "active")
	if active < 0 {
		active = 0
	}

	return render(w, r, "partials/htmx/component-list", map[string]any{
		"ComponentUl": componentList(h.componentService, offset, uint(active)),
	})
}

func (h *adminHandler) RenderAdminComponentEditor(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		SendStatus(w, 400)
		return nil
	}

	comp, err := h.componentService.GetByID(uint(id))
	if id != 0 && err != nil {
		SendStatus(w, 404)
		return nil
	}

	return render(w, r, "partials/htmx/component-editor", map[string]any{
		"ComponentEditor": h.buildComponentEditor(r.Context(), comp, translatorOf(r)),
		"ComponentUl":     componentList(h.componentService, 0, comp.ID),
		"SitePageUl":      sitePageList(h.sitePageService, 0, 0),
	})
}

type sitePageEditor struct {
	ID             uint
	Name           string
	Slug           string
	Content        string
	Output         template.HTML
	Diagnostics    []view.DiagnosticItem
	IsEnabled      bool
	LastModifiedAt string
	SlugErr        string
	NameErr        string
	Layout         view.LayoutField
	PublicURL      string
	I18n           any
}

func (h *adminHandler) buildSitePageEditor(ctx context.Context, page models.SitePage, translator any) sitePageEditor {
	output, diagnostics := sitePagePreviewBound(ctx, h.sitePageService, page.ID, page.Content, page.ContractID, page.LayoutID)
	editor := sitePageEditor{
		ID:             page.ID,
		Name:           page.Name,
		Slug:           page.Slug,
		Content:        page.Content,
		Output:         output,
		Diagnostics:    diagnostics,
		IsEnabled:      page.Enabled,
		LastModifiedAt: view.RelativeTimeWithTranslator(page.LastModifiedAt, translator),
		Layout:         layoutField(translator, h.themeService, page, bindingString(page.ContractID, page.LayoutID)),
		I18n:           translator,
	}
	if page.ID != 0 {
		editor.PublicURL = "/" + page.Slug
	}
	return editor
}

func (h *adminHandler) buildComponentEditor(ctx context.Context, comp models.Component, translator any) view.ComponentEditorData {
	output, diagnostics := componentPreview(ctx, h.componentService, comp.Name, comp.Content)
	editor := view.ComponentEditor(comp, output, diagnostics, "", translator)
	if comp.ID != 0 {
		editor.PageErrorCount = h.sitePageService.PublishedPageCountOfGlobal(comp.Name)
	}
	return editor
}
