package handler

import (
	"errors"
	"html/template"
	"net/http"
	"sync"

	umono "github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"
)

// views are the templates of the admin interface, parsed once.
var views = sync.OnceValues(func() (*view.Templates, error) {
	return view.ParseTemplates(umono.Views(), template.FuncMap{"t": view.Translate})
})

// LoadViews parses the templates of the admin interface, so an error in
// them stops the start rather than the first page.
func LoadViews() error {
	_, err := views()
	return err
}

func localizedNotFoundDefaults(r *http.Request) (string, string) {
	return notFoundDefaults(translatorOf(r))
}

// notFoundDefaults returns the default title and content of the 404 page in
// the language of translator, in English when translator is nil.
func notFoundDefaults(translator *i18n.Translator) (string, string) {
	if translator == nil {
		return "Page Not Found", "# Page Not Found\nThe page you're looking for may have been moved, deleted, or never existed."
	}

	return translator.T("settings.404_page.default_title"), translator.T("settings.404_page.default_content")
}

func translate(r *http.Request, key string) string {
	translator := translatorOf(r)
	if translator == nil {
		return key
	}
	return translator.T(key)
}

func translatedValidationError(r *http.Request, err error) string {
	switch {
	case errors.Is(err, service.ErrInvalidSlug):
		return translate(r, "admin.pages.errors.invalid_slug")
	case errors.Is(err, service.ErrSlugAlreadyExists):
		return translate(r, "admin.pages.errors.slug_exists")
	case errors.Is(err, service.ErrNameRequired):
		return translate(r, "common.errors.name_required")
	case errors.Is(err, service.ErrInvalidComponentName):
		return translate(r, "admin.components.errors.invalid_name")
	case errors.Is(err, service.ErrComponentNameAlreadyExists):
		return translate(r, "admin.components.errors.name_exists")
	case errors.Is(err, service.ErrGlobalCallsLayout):
		return translate(r, "admin.components.errors.calls_layout")
	case errors.Is(err, service.ErrStorageNameRequired):
		return translate(r, "settings.storage.errors.name_required")
	case errors.Is(err, service.ErrStorageEndpointRequired):
		return translate(r, "settings.storage.errors.endpoint_required")
	case errors.Is(err, service.ErrStorageRegionRequired):
		return translate(r, "settings.storage.errors.region_required")
	case errors.Is(err, service.ErrStorageBucketRequired):
		return translate(r, "settings.storage.errors.bucket_required")
	case errors.Is(err, service.ErrStorageAccessKeyRequired):
		return translate(r, "settings.storage.errors.access_key_required")
	case errors.Is(err, service.ErrStorageSecretKeyRequired):
		return translate(r, "settings.storage.errors.secret_key_required")
	case errors.Is(err, service.ErrStorageTestBodyMismatch):
		return translate(r, "settings.storage.test.errors.body_mismatch")
	case errors.Is(err, service.ErrInvalidSiteContextKey):
		return translate(r, "context.errors.invalid_key")
	case errors.Is(err, service.ErrSiteContextKeyAlreadyExists):
		return translate(r, "context.errors.key_exists")
	case errors.Is(err, service.ErrInvalidSiteContextValue):
		return translate(r, "context.errors.invalid_value")
	default:
		return err.Error()
	}
}

func mustPreviewHTML(renderedHTML string) template.HTML {
	return template.HTML(renderedHTML)
}
