package handler

import (
	"net/http"
	"strconv"

	"github.com/umono-cms/umono/internal/service"
)

type previewHandler struct {
	sitePageService  *service.SitePageService
	componentService *service.ComponentService
}

func NewPreviewHandler(sps *service.SitePageService, cs *service.ComponentService) *previewHandler {
	return &previewHandler{
		sitePageService:  sps,
		componentService: cs,
	}
}

// TODO: Change names
// RenderSitePagePreview -> SitePageReview
// RenderComponentPreview -> ComponentPreview

func (h *previewHandler) RenderSitePagePreview(w http.ResponseWriter, r *http.Request) error {
	req := struct {
		Content string
		Layout  string
	}{
		Content: r.FormValue("content"),
		Layout:  r.FormValue("layout"),
	}

	contractID, layoutID, err := bindingValue(req.Layout)
	if err != nil {
		return err
	}

	pageID := uint64(0)
	if n, err := strconv.ParseUint(r.FormValue("id"), 10, 0); err == nil {
		pageID = n
	}

	output, diagnostics := sitePagePreviewBound(r.Context(), h.sitePageService, uint(pageID), req.Content, contractID, layoutID)

	return render(w, r, "partials/editor-preview", map[string]any{
		"Output":      output,
		"Diagnostics": diagnostics,
	})
}

func (h *previewHandler) RenderComponentPreview(w http.ResponseWriter, r *http.Request) error {
	req := struct {
		Content string
		Name    string
	}{
		Content: r.FormValue("content"),
		Name:    r.FormValue("name"),
	}

	output, diagnostics := componentPreview(r.Context(), h.componentService, req.Name, req.Content)

	return render(w, r, "partials/editor-preview", map[string]any{
		"Output":      output,
		"Diagnostics": diagnostics,
	})
}

func (h *previewHandler) NotFoundPagePreview(w http.ResponseWriter, r *http.Request) error {
	content := r.FormValue("content")
	layout := r.FormValue("layout")
	if content == "" && layout == "" {
		_, content = localizedNotFoundDefaults(r)
	}

	contractID, layoutID, err := bindingValue(layout)
	if err != nil {
		return err
	}

	output, diagnostics := sitePagePreviewBound(r.Context(), h.sitePageService, 0, content, contractID, layoutID)

	return render(w, r, "partials/editor-preview", map[string]any{
		"Output":      output,
		"Diagnostics": diagnostics,
	})
}
