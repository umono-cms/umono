package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

type SitePageHandler struct {
	sitePageService  *service.SitePageService
	componentService *service.ComponentService
	themeService     *service.ThemeService
}

func NewSitePageHandler(sps *service.SitePageService, cs *service.ComponentService, ts *service.ThemeService) *SitePageHandler {
	return &SitePageHandler{
		sitePageService:  sps,
		componentService: cs,
		themeService:     ts,
	}
}

func (h *SitePageHandler) Create(w http.ResponseWriter, r *http.Request) error {
	// TODO: Add validator

	contractID, layoutID, err := bindingValue(r.FormValue("layout"))
	if err != nil {
		return err
	}

	sitePage := models.SitePage{
		Name:       r.FormValue("name"),
		Slug:       r.FormValue("slug"),
		Content:    r.FormValue("content"),
		Enabled:    r.FormValue("enabled") == "1",
		ContractID: contractID,
		LayoutID:   layoutID,
	}

	created, errs := h.sitePageService.Create(sitePage)

	slugErr := ""
	nameErr := ""
	saved := models.SitePage{}
	if len(errs) > 0 {
		if err := service.ErrInvalidSlug; service.ErrorsIs(errs, err) {
			slugErr = translatedValidationError(r, err)
		} else if err := service.ErrSlugAlreadyExists; service.ErrorsIs(errs, err) {
			slugErr = translatedValidationError(r, err)
		}
		if err := service.ErrNameRequired; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
	} else {
		w.Header().Set("HX-Push-Url", "/admin/site-pages/"+strconv.FormatUint(uint64(created.ID), 10))
		sitePage = created
		saved = created
	}

	output, diagnostics := sitePagePreviewBound(r.Context(), h.sitePageService, saved.ID, sitePage.Content, sitePage.ContractID, sitePage.LayoutID)
	editor := view.SitePageEditor(sitePage, output, diagnostics, slugErr, nameErr, translatorOf(r))
	editor.Layout = layoutField(translatorOf(r), h.themeService, saved, r.FormValue("layout"))
	editor.Layout.Error, editor.Layout.Skeleton = bindingErrorText(r, errs)
	if saved.ID != 0 {
		editor.PublicURL = "/" + saved.Slug
	}
	return render(w, r, "partials/htmx/site-page-editor", map[string]any{
		"SitePageEditor": editor,
		"SitePageUl":     sitePageList(h.sitePageService, 0, sitePage.ID),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	})
}

func (h *SitePageHandler) Update(w http.ResponseWriter, r *http.Request) error {
	// TODO: Add validator
	u64, _ := strconv.ParseUint(r.FormValue("id"), 10, 0)

	contractID, layoutID, err := bindingValue(r.FormValue("layout"))
	if err != nil {
		return err
	}

	saved, _ := h.sitePageService.GetByID(uint(u64))

	sitePage := models.SitePage{
		ID:         uint(u64),
		Name:       r.FormValue("name"),
		Slug:       r.FormValue("slug"),
		Content:    r.FormValue("content"),
		Enabled:    r.FormValue("enabled") == "1",
		ContractID: contractID,
		LayoutID:   layoutID,
	}

	updated, errs := h.sitePageService.Update(sitePage)

	slugErr := ""
	nameErr := ""
	if len(errs) > 0 {
		if err := service.ErrInvalidSlug; service.ErrorsIs(errs, err) {
			slugErr = translatedValidationError(r, err)
		} else if err := service.ErrSlugAlreadyExists; service.ErrorsIs(errs, err) {
			slugErr = translatedValidationError(r, err)
		}
		if err := service.ErrNameRequired; service.ErrorsIs(errs, err) {
			nameErr = translatedValidationError(r, err)
		}
	} else {
		sitePage = updated
		saved = updated
	}

	output, diagnostics := sitePagePreviewBound(r.Context(), h.sitePageService, saved.ID, sitePage.Content, sitePage.ContractID, sitePage.LayoutID)
	editor := view.SitePageEditor(sitePage, output, diagnostics, slugErr, nameErr, translatorOf(r))
	editor.Layout = layoutField(translatorOf(r), h.themeService, saved, r.FormValue("layout"))
	editor.Layout.Error, editor.Layout.Skeleton = bindingErrorText(r, errs)
	if saved.ID != 0 {
		editor.PublicURL = "/" + saved.Slug
	}
	return render(w, r, "partials/htmx/site-page-editor", map[string]any{
		"SitePageEditor": editor,
		"SitePageUl":     sitePageList(h.sitePageService, 0, sitePage.ID),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	})
}

func (h *SitePageHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		return errBadRequest
	}

	if err := h.sitePageService.Delete(uint(id)); err != nil {
		return err
	}

	w.Header().Set("HX-Redirect", "/admin/site-pages/new")
	SendStatus(w, http.StatusNoContent)
	return nil
}

// SaveNotFoundPage saves the 404 page from its settings screen.
func (h *SitePageHandler) SaveNotFoundPage(w http.ResponseWriter, r *http.Request) error {
	contractID, layoutID, err := bindingValue(r.FormValue("layout"))
	if err != nil {
		return err
	}
	if err := h.sitePageService.SaveNotFoundPage(r.FormValue("title"), r.FormValue("content"), contractID, layoutID); err != nil {
		text, skeleton := bindingErrorText(r, []error{err})
		if text == "" {
			return err
		}
		w.Header().Set("HX-Retarget", "#not-found-layout-error")
		w.Header().Set("HX-Reswap", "innerHTML")
		return render(w, r, "partials/layout-error", map[string]any{"Error": text, "Skeleton": skeleton})
	}

	w.Header().Set("HX-Trigger", "notFoundPageOptionSaved")
	SendStatus(w, http.StatusOK)
	return nil
}

// LayoutInfo renders the info of the Layout field's chosen option: its
// parameters and notes. current is the page's saved binding, so that its old
// record is known.
func (h *SitePageHandler) LayoutInfo(w http.ResponseWriter, r *http.Request) error {
	contractID, layoutID, err := bindingValue(r.URL.Query().Get("current"))
	if err != nil {
		return err
	}
	options, err := h.themeService.BindingOptions(models.SitePage{ContractID: contractID, LayoutID: layoutID})
	if err != nil {
		return err
	}
	return render(w, r, "partials/layout-info", map[string]any{
		"Info": view.NewLayoutInfo(options, r.URL.Query().Get("layout"), translatorOf(r)),
	})
}

func (h *SitePageHandler) RenderNewPageSiteEditor(w http.ResponseWriter, r *http.Request) error {
	editor := view.SitePageEditor(models.SitePage{}, mustPreviewHTML(""), nil, "", "", translatorOf(r))
	editor.Layout = layoutField(translatorOf(r), h.themeService, models.SitePage{}, "")
	return render(w, r, "pages/admin", map[string]any{
		"SitePageEditor": editor,
		"SitePageUl":     sitePageList(h.sitePageService, 0, 0),
		"ComponentUl":    componentList(h.componentService, 0, 0),
	}, "layouts/admin")
}

// bindingValue parses the Layout field's value, "<record ID>:<layout id>",
// into a binding. An empty value is no binding.
func bindingValue(v string) (*uint, *string, error) {
	if v == "" {
		return nil, nil, nil
	}
	id, layout, ok := strings.Cut(v, ":")
	if !ok || layout == "" {
		return nil, nil, errBadRequest
	}
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return nil, nil, errBadRequest
	}
	contractID := uint(n)
	return &contractID, &layout, nil
}
