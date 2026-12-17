package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/media"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

type mediaHandler struct {
	mediaService   *service.MediaService
	storageService *service.StorageService
	optionService  *service.OptionService
}

const mediaCacheControl = "public, max-age=31536000, immutable"

func NewMediaHandler(ms *service.MediaService, ss *service.StorageService, os *service.OptionService) *mediaHandler {
	return &mediaHandler{
		mediaService:   ms,
		storageService: ss,
		optionService:  os,
	}
}

func (h *mediaHandler) Index(w http.ResponseWriter, r *http.Request) error {
	return h.render(w, r, "partials/media-index", map[string]any{
		"MediaList": h.mediaSidebar(0, ""),
	})
}

func (h *mediaHandler) RenderNew(w http.ResponseWriter, r *http.Request) error {
	return h.render(w, r, "partials/media-new", map[string]any{
		"MediaList":   h.mediaSidebar(0, ""),
		"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{}),
	})
}

func (h *mediaHandler) RenderShow(w http.ResponseWriter, r *http.Request) error {
	item, err := h.mediaService.GetByID(r.PathValue("id"))
	if err != nil {
		SendStatus(w, http.StatusNotFound)
		return nil
	}

	return h.render(w, r, "partials/media-show", map[string]any{
		"MediaList": h.mediaSidebar(0, item.ID),
		"Media":     h.buildMediaDetail(item, translatorOf(r)),
	})
}

// RenderList renders the page of the media sidebar at the offset query
// parameter, followed by the button for the next page.
func (h *mediaHandler) RenderList(w http.ResponseWriter, r *http.Request) error {
	return render(w, r, "partials/htmx/media-list", map[string]any{
		"MediaList": h.mediaSidebar(queryInt(r, "offset"), r.URL.Query().Get("active")),
	})
}

// RenderLibraryList renders the page of the media library grid at the offset
// query parameter, followed by the button for the next page.
func (h *mediaHandler) RenderLibraryList(w http.ResponseWriter, r *http.Request) error {
	return render(w, r, "partials/htmx/media-library-list", map[string]any{
		"MediaList": h.mediaSidebar(queryInt(r, "offset"), ""),
	})
}

func (h *mediaHandler) Upload(w http.ResponseWriter, r *http.Request) error {
	storageID := strings.TrimSpace(r.FormValue("storage_id"))
	selectedStorage, err := h.storageService.GetByID(firstNonEmpty(storageID, service.DefaultLocalStorageID))
	if err != nil {
		if wantsMediaUploadJSON(r) {
			return sendJSON(w, http.StatusBadRequest, map[string]any{
				"error": translate(r, "media.errors.invalid_storage"),
			})
		}
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				SelectedStorage: storageID,
				ErrorMsg:        translate(r, "media.errors.invalid_storage"),
			}),
		})
	}
	if selectedStorage.Type != models.StorageTypeLocal {
		if wantsMediaUploadJSON(r) {
			return sendJSON(w, http.StatusBadRequest, map[string]any{
				"error": translate(r, "media.errors.direct_upload_requires_js"),
			})
		}
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				SelectedStorage: storageID,
				ErrorMsg:        translate(r, "media.errors.direct_upload_requires_js"),
			}),
		})
	}

	fileHeader, err := formFile(r, "file")
	if err != nil {
		if wantsMediaUploadJSON(r) {
			return sendJSON(w, http.StatusBadRequest, map[string]any{
				"error": translate(r, "media.errors.file_required"),
			})
		}
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				SelectedStorage: storageID,
				ErrorMsg:        translate(r, "media.errors.file_required"),
			}),
		})
	}

	uploadLimitBytes := h.optionService.GetLocalStorageImageUploadLimitBytes()
	if fileHeader.Size > uploadLimitBytes {
		errMsg := h.localStorageFileTooLargeMessage(r)
		if wantsMediaUploadJSON(r) {
			return sendJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error": errMsg,
			})
		}
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				SelectedStorage: storageID,
				ErrorMsg:        errMsg,
			}),
		})
	}

	file, err := fileHeader.Open()
	if err != nil {
		return errInternalServerError
	}
	defer file.Close()

	reader, mimeType, err := sniffMedia(file)
	if err != nil {
		return errBadRequest
	}

	if !media.AllowedMimeType(mimeType) {
		if wantsMediaUploadJSON(r) {
			return sendJSON(w, http.StatusBadRequest, map[string]any{
				"error": translate(r, "media.errors.unsupported_type"),
			})
		}
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				SelectedStorage: storageID,
				ErrorMsg:        translate(r, "media.errors.unsupported_type"),
			}),
		})
	}

	result, err := h.mediaService.Upload(r.Context(), service.UploadMediaInput{
		StorageID:    storageID,
		OriginalName: fileHeader.Filename,
		Alias:        r.FormValue("alias"),
		MimeType:     mimeType,
		Size:         fileHeader.Size,
		Reader:       reader,
	})
	if err != nil {
		errMsg := translate(r, "media.errors.upload_failed")
		aliasError := false
		if errors.Is(err, service.ErrAliasAlreadyExists) {
			errMsg = translate(r, "media.errors.alias_exists")
			aliasError = true
		} else if errors.Is(err, service.ErrInvalidAlias) {
			errMsg = translate(r, "media.errors.invalid_alias")
			aliasError = true
		} else if errors.Is(err, service.ErrUnsupportedMediaType) {
			errMsg = translate(r, "media.errors.unsupported_type")
		} else if errors.Is(err, service.ErrLocalStorageImageUploadTooLarge) {
			errMsg = h.localStorageFileTooLargeMessage(r)
		}

		if wantsMediaUploadJSON(r) {
			status := http.StatusBadRequest
			if errors.Is(err, service.ErrLocalStorageImageUploadTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			return sendJSON(w, status, map[string]any{
				"error":       errMsg,
				"alias_error": aliasError,
			})
		}

		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				Alias:           strings.TrimSpace(r.FormValue("alias")),
				StorageID:       storageID,
				ErrorMsg:        errMsg,
				AliasError:      aliasError,
				SelectedStorage: storageID,
			}),
		})
	}

	if result.Pending != nil && result.Duplicate != nil {
		return render(w, r, "partials/media-confirm-content", map[string]any{
			"Pending": h.buildPendingDuplicate(r.Context(), result.Pending),
		})
	}

	w.Header().Set("HX-Push-Url", "/admin/media")
	return h.render(w, r, "partials/media-index", map[string]any{
		"MediaList": h.mediaSidebar(0, ""),
	})
}

func (h *mediaHandler) PresignUpload(w http.ResponseWriter, r *http.Request) error {
	input := service.PrepareUploadInput{
		StorageID:    r.FormValue("storage_id"),
		OriginalName: strings.TrimSpace(r.FormValue("original_name")),
		Alias:        r.FormValue("alias"),
		MimeType:     strings.TrimSpace(r.FormValue("mime_type")),
		Hash:         strings.TrimSpace(r.FormValue("hash")),
	}

	size, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("size")), 10, 64)
	input.Size = size

	result, err := h.mediaService.PrepareUpload(r.Context(), input)
	if err != nil {
		return sendJSON(w, http.StatusBadRequest, map[string]any{
			"error":       h.mediaUploadErrorMessage(r, err),
			"alias_error": errors.Is(err, service.ErrAliasAlreadyExists) || errors.Is(err, service.ErrInvalidAlias),
		})
	}

	return sendJSON(w, http.StatusOK, result)
}

func (h *mediaHandler) CompleteUpload(w http.ResponseWriter, r *http.Request) error {
	result, err := h.mediaService.CompletePreparedUpload(r.Context(), r.FormValue("token"))
	if err != nil {
		return sendJSON(w, http.StatusBadRequest, map[string]any{
			"error":       h.mediaUploadErrorMessage(r, err),
			"alias_error": errors.Is(err, service.ErrAliasAlreadyExists) || errors.Is(err, service.ErrInvalidAlias),
		})
	}

	if result.Pending != nil && result.Duplicate != nil {
		return render(w, r, "partials/media-confirm-content", map[string]any{
			"Pending": h.buildPendingDuplicate(r.Context(), result.Pending),
		})
	}

	w.Header().Set("HX-Push-Url", "/admin/media")
	return h.render(w, r, "partials/media-index", map[string]any{
		"MediaList": h.mediaSidebar(0, ""),
	})
}

func (h *mediaHandler) ConfirmUpload(w http.ResponseWriter, r *http.Request) error {
	_, err := h.mediaService.ConfirmPendingUpload(r.Context(), r.FormValue("token"))
	if err != nil {
		errMsg := translate(r, "media.errors.pending_complete_failed")
		aliasError := false
		if errors.Is(err, service.ErrAliasAlreadyExists) {
			errMsg = translate(r, "media.errors.alias_exists")
			aliasError = true
		} else if errors.Is(err, service.ErrInvalidAlias) {
			errMsg = translate(r, "media.errors.invalid_alias")
			aliasError = true
		}

		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				ErrorMsg:   errMsg,
				AliasError: aliasError,
			}),
		})
	}

	w.Header().Set("HX-Push-Url", "/admin/media")
	return h.render(w, r, "partials/media-index", map[string]any{
		"MediaList": h.mediaSidebar(0, ""),
	})
}

func (h *mediaHandler) CancelUpload(w http.ResponseWriter, r *http.Request) error {
	if err := h.mediaService.CancelPendingUpload(r.Context(), r.FormValue("token")); err != nil {
		return render(w, r, "partials/media-new-content", map[string]any{
			"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{
				ErrorMsg: translate(r, "media.errors.pending_cancel_failed"),
			}),
		})
	}

	w.Header().Set("HX-Push-Url", "/admin/media/new")
	return render(w, r, "partials/media-new-content", map[string]any{
		"MediaUpload": h.buildUploadForm(r, mediaUploadFormData{}),
	})
}

func (h *mediaHandler) UpdateAlias(w http.ResponseWriter, r *http.Request) error {
	submittedAlias := strings.TrimSpace(r.FormValue("alias"))
	item, err := h.mediaService.UpdateAlias(r.PathValue("id"), submittedAlias)
	if err != nil {
		if errors.Is(err, service.ErrMediaNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}

		current, getErr := h.mediaService.GetByID(r.PathValue("id"))
		if getErr != nil {
			SendStatus(w, http.StatusNotFound)
			return nil
		}

		detail := h.buildMediaDetail(current, translatorOf(r))
		detail.Alias = submittedAlias
		if errors.Is(err, service.ErrAliasAlreadyExists) {
			detail.ErrorMsg = translate(r, "media.errors.alias_exists")
		} else if errors.Is(err, service.ErrInvalidAlias) {
			detail.ErrorMsg = translate(r, "media.errors.invalid_alias")
		} else {
			detail.ErrorMsg = translate(r, "media.errors.alias_update_failed")
		}

		return render(w, r, "partials/media-show-content", map[string]any{
			"Media": detail,
		})
	}

	return h.render(w, r, "partials/media-show", map[string]any{
		"MediaList": h.mediaSidebar(0, item.ID),
		"Media":     h.buildMediaDetail(item, translatorOf(r)),
	})
}

func (h *mediaHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	if err := h.mediaService.Delete(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, service.ErrMediaNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return errInternalServerError
	}

	w.Header().Set("HX-Push-Url", "/admin/media")
	return h.render(w, r, "partials/media-index", map[string]any{
		"MediaList": h.mediaSidebar(0, ""),
	})
}

func (h *mediaHandler) ServePending(w http.ResponseWriter, r *http.Request) error {
	reader, meta, err := h.mediaService.OpenPendingUpload(r.Context(), r.PathValue("token"))
	if err != nil {
		SendStatus(w, http.StatusNotFound)
		return nil
	}

	sendMedia(w, r, reader, meta.ContentType, meta.Size)
	return nil
}

func (h *mediaHandler) Serve(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("filename")
	if filename == "" {
		filename = r.PathValue("path")
		if filename != "" && !strings.HasPrefix(filepath.ToSlash(filename), "variants/") {
			filename = filepath.Join("variants", filename)
		}
	}
	ext := strings.TrimPrefix(filepath.Ext(filename), ".")
	id := strings.TrimSuffix(filename, "."+ext)
	if id == "" || ext == "" {
		SendStatus(w, http.StatusNotFound)
		return
	}

	if strings.HasPrefix(filepath.ToSlash(filename), "variants/") {
		reader, meta, err := h.mediaService.OpenVariantByPathKey(r.Context(), filepath.Join("uploads", filepath.ToSlash(filename)))
		if err != nil {
			SendStatus(w, http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", mediaCacheControl)
		sendMedia(w, r, reader, meta.ContentType, meta.Size)
		return
	}

	item, err := h.mediaService.GetByID(id)
	if err != nil {
		SendStatus(w, http.StatusNotFound)
		return
	}

	reader, meta, err := h.mediaService.OpenByIDAndExt(r.Context(), id, ext)
	if err != nil {
		SendStatus(w, http.StatusNotFound)
		return
	}

	storage, err := h.storageService.GetByID(item.StorageID)
	if err == nil && storage.Type == models.StorageTypeLocal {
		w.Header().Set("Cache-Control", mediaCacheControl)
	}

	sendMedia(w, r, reader, meta.ContentType, meta.Size)
}

// sendMedia answers 200 with the media of reader: size bytes with that
// Content-Length, nothing when size is 0, and the whole reader when the size
// is not known. A HEAD request does not read it.
func sendMedia(w http.ResponseWriter, r *http.Request, reader io.ReadCloser, contentType string, size int64) {
	defer reader.Close()
	w.Header().Set("Content-Type", contentType)
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if size >= 0 {
		io.CopyN(w, reader, size)
		return
	}
	io.Copy(w, reader)
}

type mediaDetailData struct {
	ID               string
	Name             string
	Alias            string
	URL              string
	StorageName      string
	ContentType      string
	Size             int64
	Width            int
	Height           int
	CreatedAt        string
	ClipboardSnippet string
	ClipboardLabel   string
	ErrorMsg         string
}

type mediaStorageOption struct {
	ID         string
	Name       string
	Type       string
	TypeLabel  string
	IsDefault  bool
	IsSelected bool
}

type mediaUploadFormData struct {
	Alias           string
	StorageID       string
	SelectedStorage string
	ErrorMsg        string
	AliasError      bool
	Storages        []mediaStorageOption
}

func (h *mediaHandler) buildMediaDetail(item models.Media, translator any) mediaDetailData {
	storageName := item.StorageID
	if storage, err := h.storageService.GetByID(item.StorageID); err == nil && strings.TrimSpace(storage.Name) != "" {
		storageName = storage.Name
	}

	clipboard := mediaClipboard(item)

	return mediaDetailData{
		ID:               item.ID,
		Name:             item.OriginalName,
		Alias:            service.MediaAlias(item),
		URL:              h.directURL(item),
		StorageName:      storageName,
		ContentType:      item.MimeType,
		Size:             item.Size,
		Width:            metadataInt(item.Metadata, "width"),
		Height:           metadataInt(item.Metadata, "height"),
		CreatedAt:        view.RelativeTimeWithTranslator(&item.CreatedAt, translator),
		ClipboardSnippet: clipboard.Snippet,
		ClipboardLabel:   clipboard.Label,
	}
}

type mediaClipboardData struct {
	Snippet string
	Label   string
}

func mediaClipboard(item models.Media) mediaClipboardData {
	switch {
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.MimeType)), "image/"):
		return mediaClipboardData{
			Snippet: imageMediaClipboardSnippet(item),
			Label:   "media.detail.copy_image_builtin",
		}
	default:
		return mediaClipboardData{}
	}
}

func imageMediaClipboardSnippet(item models.Media) string {
	key := "media-by-id/" + item.ID
	if alias := service.MediaAlias(item); alias != "" {
		key = "media-by-alias/" + alias
	}

	return fmt.Sprintf(`{{ IMAGE media = context(%s) alt = "" }}`, key)
}

func metadataInt(metadata models.JSONMap, key string) int {
	if metadata == nil {
		return 0
	}

	value, ok := metadata[key]
	if !ok {
		return 0
	}

	switch v := value.(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float32:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

type pendingDuplicateData struct {
	Token        string
	NewURL       string
	DuplicateURL string
	Name         string
	Alias        string
}

func (h *mediaHandler) buildPendingDuplicate(ctx context.Context, pending *service.PendingUpload) pendingDuplicateData {
	newURL := "/admin/media/pending/" + pending.Token + "/preview"
	if storage, err := h.storageService.GetByID(pending.Media.StorageID); err == nil && storage.Type != models.StorageTypeLocal {
		if directURL, err := h.mediaService.DirectURL(ctx, pending.Media); err == nil {
			newURL = directURL
		} else {
			newURL = ""
		}
	}

	return pendingDuplicateData{
		Token:        pending.Token,
		NewURL:       newURL,
		DuplicateURL: pending.DuplicateURL,
		Name:         pending.Media.OriginalName,
		Alias:        service.MediaAlias(pending.Media),
	}
}

func (h *mediaHandler) buildUploadForm(r *http.Request, form mediaUploadFormData) mediaUploadFormData {
	defaultStorageID := h.optionService.GetDefaultStorageID()
	form.Storages = h.buildStorageOptions(r, defaultStorageID, firstNonEmpty(form.SelectedStorage, form.StorageID, defaultStorageID))
	if len(form.Storages) > 0 && firstNonEmpty(form.SelectedStorage, form.StorageID) == "" {
		form.StorageID = form.Storages[0].ID
		form.SelectedStorage = form.Storages[0].ID
	}
	return form
}

func (h *mediaHandler) buildStorageOptions(r *http.Request, defaultStorageID, selectedStorageID string) []mediaStorageOption {
	storages := h.storageService.GetAll()
	options := make([]mediaStorageOption, 0, len(storages))

	appendStorage := func(storage models.Storage) {
		options = append(options, mediaStorageOption{
			ID:         storage.ID,
			Name:       storage.Name,
			Type:       storage.Type,
			TypeLabel:  storageTypeLabel(r, storage.Type),
			IsDefault:  storage.ID == defaultStorageID,
			IsSelected: storage.ID == selectedStorageID,
		})
	}

	for _, storage := range storages {
		if storage.ID == defaultStorageID {
			appendStorage(storage)
			break
		}
	}

	for _, storage := range storages {
		if storage.ID == defaultStorageID {
			continue
		}
		appendStorage(storage)
	}

	if len(options) > 0 {
		hasSelected := false
		for _, option := range options {
			if option.IsSelected {
				hasSelected = true
				break
			}
		}
		if !hasSelected {
			options[0].IsSelected = true
		}
	}

	return options
}

func (h *mediaHandler) buildMediaList(items []models.Media, activeID string) []view.MediaListItem {
	return view.MediaList(items, activeID, h.directURL)
}

func (h *mediaHandler) directURL(item models.Media) string {
	url, err := h.mediaService.DirectURL(context.Background(), item)
	if err != nil {
		storage, storageErr := h.storageService.GetByID(item.StorageID)
		if storageErr != nil || storage.Type != models.StorageTypeLocal {
			return ""
		}

		url, err = h.mediaService.PublicURL(item)
		if err != nil {
			return ""
		}
	}

	return url
}

func (h *mediaHandler) mediaUploadErrorMessage(r *http.Request, err error) string {
	switch {
	case errors.Is(err, service.ErrAliasAlreadyExists):
		return translate(r, "media.errors.alias_exists")
	case errors.Is(err, service.ErrInvalidAlias):
		return translate(r, "media.errors.invalid_alias")
	case errors.Is(err, service.ErrUnsupportedMediaType):
		return translate(r, "media.errors.unsupported_type")
	case errors.Is(err, service.ErrLocalStorageImageUploadTooLarge):
		return h.localStorageFileTooLargeMessage(r)
	case errors.Is(err, service.ErrStorageNotFound):
		return translate(r, "media.errors.invalid_storage")
	case errors.Is(err, service.ErrPendingUploadMissing):
		return translate(r, "media.errors.pending_missing")
	default:
		return translate(r, "media.errors.upload_failed")
	}
}

func (h *mediaHandler) localStorageFileTooLargeMessage(r *http.Request) string {
	limitMB := service.DefaultLocalStorageImageUploadLimitMB
	if h != nil && h.optionService != nil {
		limitMB = h.optionService.GetLocalStorageImageUploadLimitMB()
	}

	return fmt.Sprintf(
		"%s %s %d MB.",
		translate(r, "media.errors.file_too_large"),
		translate(r, "media.errors.file_too_large_limit"),
		limitMB,
	)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func sniffMedia(file io.Reader) (io.Reader, string, error) {
	head := make([]byte, 512)
	n, err := file.Read(head)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}

	detected := http.DetectContentType(head[:n])
	return io.MultiReader(bytes.NewReader(head[:n]), file), detected, nil
}

func (h *mediaHandler) render(w http.ResponseWriter, r *http.Request, partial string, data map[string]any) error {
	layouts := []string{"layouts/media", "layouts/admin"}
	if isMediaContentSwap(r) {
		partial = "partials/htmx/" + strings.TrimPrefix(partial, "partials/")
		layouts = []string{}
	}

	return render(w, r, partial, data, layouts...)
}

func isMediaContentSwap(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "media-content"
}

func wantsMediaUploadJSON(r *http.Request) bool {
	return r.Header.Get("X-Umono-Media-Upload") == "true"
}
