package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

// ContextHandler is the handler of the admin screen of the site contexts.
type ContextHandler struct {
	siteContextService *service.SiteContextService
	sitePageService    *service.SitePageService
}

// NewContextHandler returns the handler of the admin screen of the site
// contexts.
func NewContextHandler(s *service.SiteContextService, sps *service.SitePageService) *ContextHandler {
	return &ContextHandler{
		siteContextService: s,
		sitePageService:    sps,
	}
}

// Index sends the reader to the editor of a new site context.
func (h *ContextHandler) Index(w http.ResponseWriter, r *http.Request) error {
	Redirect(w, "/admin/context/new", http.StatusFound)
	return nil
}

// RenderNew renders the editor of a new site context.
func (h *ContextHandler) RenderNew(w http.ResponseWriter, r *http.Request) error {
	return h.render(w, r, view.ContextEditor(models.SiteContext{}, "", "", translatorOf(r)), 0)
}

// RenderEdit renders the editor of the site context of the id.
func (h *ContextHandler) RenderEdit(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		return errNotFound
	}

	row, err := h.siteContextService.Get(uint(id))
	if err != nil {
		if errors.Is(err, service.ErrSiteContextNotFound) {
			return errNotFound
		}
		return err
	}

	editor := view.ContextEditor(row, "", "", translatorOf(r))
	return h.render(w, r, h.withPageCount(editor, row.Key), row.ID)
}

// Create creates the site context of the submitted key and source. A key or
// a source that is not valid is rendered in the editor of a new site context.
func (h *ContextHandler) Create(w http.ResponseWriter, r *http.Request) error {
	key := strings.TrimSpace(r.FormValue("key"))
	source := r.FormValue("source")

	row, diagnostics, err := h.siteContextService.Create(key, source)
	if err != nil {
		keyErr, sourceErr, ok := contextErrorMessages(r, err)
		if !ok {
			return err
		}

		editor := view.ContextEditor(models.SiteContext{Key: key, Source: source}, keyErr, sourceErr, translatorOf(r))
		if errors.Is(err, service.ErrInvalidSiteContextValue) {
			editor.Diagnostics = view.EditorDiagnostics(diagnostics, nil)
		}
		return h.render(w, r, editor, 0)
	}

	w.Header().Set("HX-Push-Url", "/admin/context/"+strconv.FormatUint(uint64(row.ID), 10))
	editor := view.ContextEditor(row, "", "", translatorOf(r))
	return h.render(w, r, h.withPageCount(editor, row.Key), row.ID)
}

// Update updates the key and the source of the site context of the id. A key
// or a source that is not valid is rendered in the editor of the site
// context.
func (h *ContextHandler) Update(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		return errNotFound
	}

	stored, err := h.siteContextService.Get(uint(id))
	if err != nil {
		if errors.Is(err, service.ErrSiteContextNotFound) {
			return errNotFound
		}
		return err
	}

	// The key of the row in the database is the one the pages use until the
	// update is saved.
	storedKey := stored.Key

	key := strings.TrimSpace(r.FormValue("key"))
	source := r.FormValue("source")

	row, diagnostics, err := h.siteContextService.Update(uint(id), key, source)
	if err != nil {
		if errors.Is(err, service.ErrSiteContextNotFound) {
			return errNotFound
		}

		keyErr, sourceErr, ok := contextErrorMessages(r, err)
		if !ok {
			return err
		}

		// The site context keeps the last modified time of the stored row:
		// only its key and its source are the submitted ones.
		stored.Key = key
		stored.Source = source
		editor := view.ContextEditor(stored, keyErr, sourceErr, translatorOf(r))
		if errors.Is(err, service.ErrInvalidSiteContextValue) {
			editor.Diagnostics = view.EditorDiagnostics(diagnostics, nil)
		}
		return h.render(w, r, h.withPageCount(editor, storedKey), stored.ID)
	}

	editor := view.ContextEditor(row, "", "", translatorOf(r))
	return h.render(w, r, h.withPageCount(editor, row.Key), row.ID)
}

// Delete deletes the site context of the id.
func (h *ContextHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		SendStatus(w, http.StatusNotFound)
		return nil
	}

	row, err := h.siteContextService.Get(uint(id))
	if err != nil {
		if errors.Is(err, service.ErrSiteContextNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return err
	}

	if err := h.siteContextService.Delete(row.Key); err != nil {
		if errors.Is(err, service.ErrSiteContextNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return err
	}

	w.Header().Set("HX-Redirect", "/admin/context/new")
	SendStatus(w, http.StatusNoContent)
	return nil
}

// Preview renders the diagnostics of the submitted source. An empty source
// has no diagnostics: clearing the source is not an error.
func (h *ContextHandler) Preview(w http.ResponseWriter, r *http.Request) error {
	source := r.FormValue("source")

	diagnostics := []view.DiagnosticItem{}
	if strings.TrimSpace(source) != "" {
		diagnostics = view.EditorDiagnostics(h.siteContextService.Check(source), nil)
	}

	return render(w, r, "partials/context-diagnostics", map[string]any{
		"Diagnostics": diagnostics,
	})
}

// render renders the editor of a site context and the list of the site
// contexts.
func (h *ContextHandler) render(w http.ResponseWriter, r *http.Request, data view.ContextEditorData, activeID uint) error {
	partial := "partials/context-editor"
	layouts := []string{"layouts/context", "layouts/admin"}

	if isContextHTMX(r) {
		partial = "partials/htmx/context-editor"
		layouts = []string{}
	}

	rows, err := h.siteContextService.List()
	if err != nil {
		return err
	}

	return render(w, r, partial, map[string]any{
		"ContextEditor": data,
		"ContextUl":     view.ContextUl(rows, activeID),
	}, layouts...)
}

// withPageCount returns the editor data with the number of pages that use
// the stored key of the site context. Only a saved site context has one.
func (h *ContextHandler) withPageCount(data view.ContextEditorData, storedKey string) view.ContextEditorData {
	if data.ID == 0 || h.sitePageService == nil {
		return data
	}

	data.PageCount = h.sitePageService.SiteContextPageCounts()[storedKey]
	return data
}

// contextErrorMessages returns the messages of the error of a key and of the
// error of a source. It reports whether the error is one of them.
func contextErrorMessages(r *http.Request, err error) (string, string, bool) {
	switch {
	case errors.Is(err, service.ErrInvalidSiteContextKey):
		return translatedValidationError(r, err), "", true
	case errors.Is(err, service.ErrSiteContextKeyAlreadyExists):
		return translatedValidationError(r, err), "", true
	case errors.Is(err, service.ErrInvalidSiteContextValue):
		return "", translatedValidationError(r, err), true
	default:
		return "", "", false
	}
}

// isContextHTMX reports whether the request of htmx swaps the content of the
// context screen. The requests that save a site context are only called by
// htmx and always swap the editor.
func isContextHTMX(r *http.Request) bool {
	if r.Header.Get("HX-Request") != "true" {
		return false
	}

	switch r.Header.Get("HX-Target") {
	case "context-content", "context-editor":
		return true
	}

	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodDelete:
		return true
	}

	return false
}
