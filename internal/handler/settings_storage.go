package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
)

type storagePageData struct {
	List          []storageListItem
	Storage       storageFormData
	HasSelection  bool
	IsCreateMode  bool
	DeleteConfirm string
}

type storageListItem struct {
	ID        string
	Name      string
	Type      string
	TypeLabel string
	Summary   string
	IsDefault bool
	IsActive  bool
}

type storageFormData struct {
	ID                    string
	Name                  string
	Type                  string
	TypeLabel             string
	IsDefault             bool
	Endpoint              string
	Region                string
	Bucket                string
	AccessKey             string
	LocalRoot             string
	LocalUploadLimitMB    int
	LocalUploadLimitMinMB int
	LocalUploadLimitMaxMB int
	MediaCount            int64
	CreatedAt             string
	UpdatedAt             string
	IsReadonly            bool
	CanDelete             bool
	DeleteHint            string
	Errors                map[string]string
	GlobalError           string
	TestResult            *storageTestResult
	SubmitURL             string
	CancelURL             string
	BackURL               string
	PushURL               string
}

type storageTestResult struct {
	Success bool
	Title   string
	Message string
}

func (h *settingsHandler) RenderStorageIndex(w http.ResponseWriter, r *http.Request) error {
	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, "", ""),
		HasSelection: false,
	})
}

func (h *settingsHandler) RenderStorageNew(w http.ResponseWriter, r *http.Request) error {
	page := storagePageData{
		List:         h.buildStorageList(r, "", "new"),
		HasSelection: true,
		IsCreateMode: true,
		Storage: storageFormData{
			Type:       models.StorageTypeS3,
			TypeLabel:  translate(r, "settings.storage.type.s3"),
			SubmitURL:  "/admin/settings/storage",
			CancelURL:  "/admin/settings/storage",
			BackURL:    "/admin/settings/storage",
			PushURL:    "/admin/settings/storage/new",
			CanDelete:  false,
			DeleteHint: "",
			Errors:     map[string]string{},
		},
	}

	return h.renderStorage(w, r, page)
}

func (h *settingsHandler) RenderStorageShow(w http.ResponseWriter, r *http.Request) error {
	storage, err := h.storageService.GetByID(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, service.ErrStorageNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return errInternalServerError
	}

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, storage.ID, ""),
		HasSelection: true,
		Storage:      h.buildStorageFormData(r, storage, map[string]string{}, ""),
	})
}

func (h *settingsHandler) CreateStorage(w http.ResponseWriter, r *http.Request) error {
	input := storageInputFromRequest(r)
	storage, err := h.storageService.CreateS3(input)
	if err != nil {
		return h.renderStorageCreateError(w, r, input, err)
	}
	if err := h.persistDefaultStorageSelection(input.IsDefault, storage.ID, ""); err != nil {
		return errInternalServerError
	}

	testResult := h.runStorageTest(r, storage.ID)
	form := h.buildStorageFormData(r, storage, map[string]string{}, "")
	form.TestResult = &testResult

	w.Header().Set("HX-Push-Url", "/admin/settings/storage/"+storage.ID)

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, storage.ID, ""),
		HasSelection: true,
		Storage:      form,
	})
}

func (h *settingsHandler) UpdateStorage(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	input := storageInputFromRequest(r)
	storage, err := h.storageService.UpdateS3(id, input)
	if err != nil {
		if errors.Is(err, service.ErrStorageNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		if errors.Is(err, service.ErrStorageReadonly) {
			current, getErr := h.storageService.GetByID(id)
			if getErr != nil {
				SendStatus(w, http.StatusNotFound)
				return nil
			}
			return h.renderStorage(w, r, storagePageData{
				List:         h.buildStorageList(r, current.ID, ""),
				HasSelection: true,
				Storage: h.buildStorageFormData(
					r,
					current,
					map[string]string{},
					translate(r, "settings.storage.local.readonly_notice"),
				),
			})
		}

		current, getErr := h.storageService.GetByID(id)
		if getErr != nil {
			SendStatus(w, http.StatusNotFound)
			return nil
		}

		form := h.buildStorageFormData(r, current, storageErrors(r, err), "")
		form.Name = input.Name
		form.IsDefault = input.IsDefault
		form.Endpoint = input.Endpoint
		form.Region = input.Region
		form.Bucket = input.Bucket
		form.AccessKey = input.AccessKey

		return h.renderStorage(w, r, storagePageData{
			List:         h.buildStorageList(r, current.ID, ""),
			HasSelection: true,
			Storage:      form,
		})
	}
	if err := h.persistDefaultStorageSelection(input.IsDefault, storage.ID, id); err != nil {
		return errInternalServerError
	}

	w.Header().Set("HX-Push-Url", "/admin/settings/storage/"+storage.ID)

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, storage.ID, ""),
		HasSelection: true,
		Storage:      h.buildStorageFormData(r, storage, map[string]string{}, ""),
	})
}

func (h *settingsHandler) TestStorage(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	storage, err := h.storageService.GetByID(id)
	if err != nil {
		if errors.Is(err, service.ErrStorageNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return errInternalServerError
	}
	if storage.Type != models.StorageTypeS3 {
		SendStatus(w, http.StatusBadRequest)
		return nil
	}

	form := h.buildStorageFormData(r, storage, map[string]string{}, "")
	testResult := h.runStorageTest(r, id)
	form.TestResult = &testResult

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, storage.ID, ""),
		HasSelection: true,
		Storage:      form,
	})
}

func (h *settingsHandler) DeleteStorage(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	storage, err := h.storageService.GetByID(id)
	if err != nil {
		if errors.Is(err, service.ErrStorageNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return errInternalServerError
	}

	deleteState := h.storageService.DeleteState(storage, h.optionService.GetDefaultStorageID())
	if !deleteState.CanDelete {
		return h.renderStorage(w, r, storagePageData{
			List:         h.buildStorageList(r, storage.ID, ""),
			HasSelection: true,
			Storage:      h.buildStorageFormData(r, storage, map[string]string{}, ""),
		})
	}

	if err := h.storageService.Delete(id); err != nil {
		if errors.Is(err, service.ErrStorageNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		if errors.Is(err, service.ErrStorageDeleteRestricted) {
			storage, getErr := h.storageService.GetByID(r.PathValue("id"))
			if getErr != nil {
				SendStatus(w, http.StatusNotFound)
				return nil
			}

			return h.renderStorage(w, r, storagePageData{
				List:         h.buildStorageList(r, storage.ID, ""),
				HasSelection: true,
				Storage: h.buildStorageFormData(
					r,
					storage,
					map[string]string{},
					translate(r, "settings.storage.delete_disabled.local"),
				),
			})
		}
		return errInternalServerError
	}

	w.Header().Set("HX-Push-Url", "/admin/settings/storage")

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, "", ""),
		HasSelection: false,
	})
}

func (h *settingsHandler) renderStorageCreateError(w http.ResponseWriter, r *http.Request, input service.StorageInput, err error) error {
	form := storageFormData{
		Type:        models.StorageTypeS3,
		TypeLabel:   translate(r, "settings.storage.type.s3"),
		Name:        input.Name,
		IsDefault:   input.IsDefault,
		Endpoint:    input.Endpoint,
		Region:      input.Region,
		Bucket:      input.Bucket,
		AccessKey:   input.AccessKey,
		SubmitURL:   "/admin/settings/storage",
		CancelURL:   "/admin/settings/storage",
		BackURL:     "/admin/settings/storage",
		PushURL:     "/admin/settings/storage/new",
		Errors:      storageErrors(r, err),
		GlobalError: storageGlobalError(r, err),
	}

	return h.renderStorage(w, r, storagePageData{
		List:         h.buildStorageList(r, "", "new"),
		HasSelection: true,
		IsCreateMode: true,
		Storage:      form,
	})
}

func (h *settingsHandler) renderStorage(w http.ResponseWriter, r *http.Request, page storagePageData) error {
	partial := "partials/settings-storage"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-storage"
		layouts = []string{}
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl":     h.settingsUl(r, "storage"),
		"StoragePage":    page,
		"DeleteConfirm":  translate(r, "settings.storage.delete_confirm"),
		"ReadonlyNotice": translate(r, "settings.storage.local.readonly_notice"),
	}, layouts...)
}

func (h *settingsHandler) buildStorageList(r *http.Request, activeID, createRoute string) []storageListItem {
	storages := h.storageService.GetAll()
	defaultStorageID := h.optionService.GetDefaultStorageID()
	items := make([]storageListItem, 0, len(storages))
	for _, storage := range storages {
		items = append(items, storageListItem{
			ID:        storage.ID,
			Name:      storage.Name,
			Type:      storage.Type,
			TypeLabel: storageTypeLabel(r, storage.Type),
			Summary:   storageSummary(r, storage),
			IsDefault: storage.ID == defaultStorageID,
			IsActive:  storage.ID == activeID,
		})
	}

	if createRoute == "new" {
		items = append(items, storageListItem{
			ID:        "new",
			Name:      translate(r, "settings.storage.new.title"),
			TypeLabel: translate(r, "common.create"),
			Summary:   translate(r, "settings.storage.new.description"),
			IsActive:  true,
		})
	}

	return items
}

func (h *settingsHandler) buildStorageFormData(r *http.Request, storage models.Storage, errs map[string]string, globalError string) storageFormData {
	defaultStorageID := h.optionService.GetDefaultStorageID()
	deleteState := h.storageService.DeleteState(storage, defaultStorageID)

	form := storageFormData{
		ID:          storage.ID,
		Name:        storage.Name,
		Type:        storage.Type,
		TypeLabel:   storageTypeLabel(r, storage.Type),
		IsDefault:   storage.ID == defaultStorageID,
		MediaCount:  deleteState.MediaCount,
		CreatedAt:   storage.CreatedAt.Local().Format(time.DateTime),
		UpdatedAt:   storage.UpdatedAt.Local().Format(time.DateTime),
		IsReadonly:  storage.Type != models.StorageTypeS3,
		CanDelete:   deleteState.CanDelete,
		DeleteHint:  storageDeleteHint(r, deleteState),
		Errors:      errs,
		GlobalError: globalError,
		BackURL:     "/admin/settings/storage",
		PushURL:     "/admin/settings/storage/" + storage.ID,
	}

	if storage.Type == models.StorageTypeS3 {
		form.Endpoint = service.StorageConfigValue(storage, "endpoint")
		form.Region = service.StorageConfigValue(storage, "region")
		form.Bucket = service.StorageConfigValue(storage, "bucket")
		if credentials, err := h.storageService.S3Credentials(storage); err == nil {
			form.AccessKey = credentials.AccessKey
		}
		form.SubmitURL = "/admin/settings/storage/" + storage.ID
		form.CancelURL = "/admin/settings/storage"
		return form
	}

	form.LocalRoot = service.StorageConfigValue(storage, "root")
	form.LocalUploadLimitMB = h.optionService.GetLocalStorageImageUploadLimitMB()
	form.LocalUploadLimitMinMB = service.MinLocalStorageImageUploadLimitMB
	form.LocalUploadLimitMaxMB = service.MaxLocalStorageImageUploadLimitMB
	return form
}

func storageInputFromRequest(r *http.Request) service.StorageInput {
	return service.StorageInput{
		Name:      r.FormValue("name"),
		IsDefault: r.FormValue("is_default") != "",
		Endpoint:  r.FormValue("endpoint"),
		Region:    r.FormValue("region"),
		Bucket:    r.FormValue("bucket"),
		AccessKey: r.FormValue("access_key"),
		SecretKey: r.FormValue("secret_key"),
	}
}

func storageErrors(r *http.Request, err error) map[string]string {
	validationErr := &service.StorageValidationError{}
	if !errors.As(err, &validationErr) {
		return map[string]string{}
	}

	out := make(map[string]string, len(validationErr.FieldErrors))
	for field, fieldErr := range validationErr.FieldErrors {
		out[field] = translatedValidationError(r, fieldErr)
	}
	return out
}

func storageGlobalError(r *http.Request, err error) string {
	if _, ok := err.(*service.StorageValidationError); ok {
		return ""
	}
	return translatedValidationError(r, err)
}

func storageTypeLabel(r *http.Request, storageType string) string {
	switch storageType {
	case models.StorageTypeLocal:
		return translate(r, "settings.storage.type.local")
	case models.StorageTypeS3:
		return translate(r, "settings.storage.type.s3")
	default:
		return storageType
	}
}

func storageSummary(r *http.Request, storage models.Storage) string {
	switch storage.Type {
	case models.StorageTypeLocal:
		return service.StorageConfigValue(storage, "root")
	case models.StorageTypeS3:
		bucket := service.StorageConfigValue(storage, "bucket")
		endpoint := service.StorageConfigValue(storage, "endpoint")
		if bucket == "" {
			return endpoint
		}
		if endpoint == "" {
			return bucket
		}
		return bucket + " • " + endpoint
	default:
		return translate(r, "settings.storage.type.unknown")
	}
}

func storageDeleteHint(r *http.Request, state service.StorageDeleteState) string {
	if state.ReasonKey == "" {
		return ""
	}

	return translate(r, state.ReasonKey)
}

func (h *settingsHandler) persistDefaultStorageSelection(isDefault bool, storageID, previousStorageID string) error {
	currentDefaultID := h.optionService.GetDefaultStorageID()
	if isDefault {
		return h.optionService.SaveDefaultStorageID(storageID)
	}
	if currentDefaultID == storageID || previousStorageID == currentDefaultID {
		return h.optionService.SaveDefaultStorageID(service.DefaultLocalStorageID)
	}
	return nil
}

func (h *settingsHandler) runStorageTest(r *http.Request, id string) storageTestResult {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	err := h.storageService.TestS3(ctx, id)
	if err == nil {
		return storageTestResult{
			Success: true,
			Title:   translate(r, "settings.storage.test.success_title"),
			Message: translate(r, "settings.storage.test.success_description"),
		}
	}

	return storageTestResult{
		Success: false,
		Title:   translate(r, "settings.storage.test.failure_title"),
		Message: storageTestErrorMessage(r, err),
	}
}

func storageTestErrorMessage(r *http.Request, err error) string {
	testErr := &service.StorageTestError{}
	if errors.As(err, &testErr) {
		return fmt.Sprintf(
			"%s: %s",
			storageTestStepLabel(r, testErr.Step),
			translatedValidationError(r, testErr.Err),
		)
	}

	return translatedValidationError(r, err)
}

func storageTestStepLabel(r *http.Request, step string) string {
	switch step {
	case "put":
		return translate(r, "settings.storage.test.step.put")
	case "get":
		return translate(r, "settings.storage.test.step.get")
	case "delete":
		return translate(r, "settings.storage.test.step.delete")
	default:
		return step
	}
}
