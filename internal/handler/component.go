package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

type ComponentHandler struct {
	sitePageService  *service.SitePageService
	componentService *service.ComponentService
}

func NewComponentHandler(cs *service.ComponentService, sps *service.SitePageService) *ComponentHandler {
	return &ComponentHandler{
		componentService: cs,
		sitePageService:  sps,
	}
}

func (h *ComponentHandler) Create(w http.ResponseWriter, r *http.Request) error {
	comp := models.Component{
		Name:    strings.TrimSpace(r.FormValue("name")),
		Content: r.FormValue("content"),
	}

	created, errs := h.componentService.Create(comp)

	nameErr := ""
	// TODO: Refactor
	if len(errs) > 0 {
		if err := service.ErrInvalidComponentName; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		} else if err := service.ErrComponentNameAlreadyExists; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
		if err := service.ErrNameRequired; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
	} else {
		w.Header().Set("HX-Push-Url", "/admin/components/"+strconv.FormatUint(uint64(created.ID), 10))
		comp = created
	}

	output, diagnostics := componentPreview(r.Context(), h.componentService, comp.Name, comp.Content)
	editor := view.ComponentEditor(comp, output, diagnostics, nameErr, translatorOf(r))
	if service.ErrorsIs(errs, service.ErrGlobalCallsLayout) {
		editor.ContentErr = translatedValidationError(r, service.ErrGlobalCallsLayout)
	}
	if comp.ID != 0 {
		editor.PageErrorCount = h.sitePageService.PublishedPageCountOfGlobal(comp.Name)
	}
	return render(w, r, "partials/htmx/component-editor", map[string]any{
		"ComponentEditor": editor,
		"ComponentUl":     componentList(h.componentService, 0, comp.ID),
		"SitePageUl":      sitePageList(h.sitePageService, 0, 0),
	})
}

func (h *ComponentHandler) Update(w http.ResponseWriter, r *http.Request) error {
	u64, _ := strconv.ParseUint(r.FormValue("id"), 10, 0)

	comp := models.Component{
		ID:      uint(u64),
		Name:    strings.TrimSpace(r.FormValue("name")),
		Content: r.FormValue("content"),
	}

	updated, errs := h.componentService.Update(comp)

	nameErr := ""
	// TODO: Refactor
	if len(errs) > 0 {
		if err := service.ErrInvalidComponentName; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		} else if err := service.ErrComponentNameAlreadyExists; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
		if err := service.ErrNameRequired; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
	} else {
		comp = updated
	}

	output, diagnostics := componentPreview(r.Context(), h.componentService, comp.Name, comp.Content)
	editor := view.ComponentEditor(comp, output, diagnostics, nameErr, translatorOf(r))
	if service.ErrorsIs(errs, service.ErrGlobalCallsLayout) {
		editor.ContentErr = translatedValidationError(r, service.ErrGlobalCallsLayout)
	}
	if comp.ID != 0 {
		editor.PageErrorCount = h.sitePageService.PublishedPageCountOfGlobal(comp.Name)
	}
	return render(w, r, "partials/htmx/component-editor", map[string]any{
		"ComponentEditor": editor,
		"ComponentUl":     componentList(h.componentService, 0, comp.ID),
		"SitePageUl":      sitePageList(h.sitePageService, 0, 0),
	})
}

func (h *ComponentHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		return errBadRequest
	}

	if err := h.componentService.Delete(uint(id)); err != nil {
		return err
	}

	w.Header().Set("HX-Redirect", "/admin/components/new")
	SendStatus(w, http.StatusNoContent)
	return nil
}

func (h *ComponentHandler) RenderComponentEditor(w http.ResponseWriter, r *http.Request) error {
	return render(w, r, "pages/admin", map[string]any{
		"ComponentMode":   true,
		"ComponentEditor": view.ComponentEditor(models.Component{}, mustPreviewHTML(""), nil, "", translatorOf(r)),
		"SitePageUl":      sitePageList(h.sitePageService, 0, 0),
		"ComponentUl":     componentList(h.componentService, 0, 0),
	}, "layouts/admin")
}
