package handler

import (
	"bytes"
	"errors"
	"html/template"
	"strings"
	"sync"

	umono "github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/view"

	"github.com/gofiber/fiber/v2"
)

// fiberViewData adds the values every view gets to data.
func fiberViewData(c *fiber.Ctx, data fiber.Map) fiber.Map {
	if data == nil {
		data = fiber.Map{}
	}
	data["I18n"] = c.Locals("I18n")
	data["Lang"] = c.Locals("Lang")
	data["Dir"] = c.Locals("Dir")
	data["IsHTMX"] = c.Locals("IsHTMX")
	data["Version"] = umono.Version
	data["FaviconHref"] = c.Locals(faviconHrefLocal)
	data["IsAlreadyOnSettings"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/settings")
	data["IsAlreadyOnSystem"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/system")
	data["IsAlreadyOnSitePages"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/site-pages")
	data["IsAlreadyOnComponents"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/components")
	data["IsAlreadyOnMedia"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/media")
	data["IsAlreadyOnContext"] = strings.Contains(c.Get("HX-Current-URL"), "/admin/context")
	return data
}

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

// Render renders the view name with the values every view gets and data,
// wrapped in layouts, and answers with it as HTML.
func Render(c *fiber.Ctx, name string, data fiber.Map, layouts ...string) error {
	body, err := renderBytes(c, name, data, layouts...)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
	return c.Send(body)
}

// renderBytes renders the view name with the values every view gets and
// data, wrapped in layouts, and returns the output.
func renderBytes(c *fiber.Ctx, name string, data fiber.Map, layouts ...string) ([]byte, error) {
	templates, err := views()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := templates.Render(&buf, name, fiberViewData(c, data), layouts...); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func localizedNotFoundDefaults(c *fiber.Ctx) (string, string) {
	translator, _ := c.Locals("I18n").(*i18n.Translator)
	return notFoundDefaults(translator)
}

// notFoundDefaults returns the default title and content of the 404 page in
// the language of translator, in English when translator is nil.
func notFoundDefaults(translator *i18n.Translator) (string, string) {
	if translator == nil {
		return "Page Not Found", "# Page Not Found\nThe page you're looking for may have been moved, deleted, or never existed."
	}

	return translator.T("settings.404_page.default_title"), translator.T("settings.404_page.default_content")
}

func translate(c *fiber.Ctx, key string) string {
	translator, _ := c.Locals("I18n").(interface{ T(string) string })
	if translator == nil {
		return key
	}

	return translator.T(key)
}

func translatedValidationError(c *fiber.Ctx, err error) string {
	switch {
	case errors.Is(err, service.ErrInvalidSlug):
		return translate(c, "admin.pages.errors.invalid_slug")
	case errors.Is(err, service.ErrSlugAlreadyExists):
		return translate(c, "admin.pages.errors.slug_exists")
	case errors.Is(err, service.ErrNameRequired):
		return translate(c, "common.errors.name_required")
	case errors.Is(err, service.ErrInvalidComponentName):
		return translate(c, "admin.components.errors.invalid_name")
	case errors.Is(err, service.ErrComponentNameAlreadyExists):
		return translate(c, "admin.components.errors.name_exists")
	case errors.Is(err, service.ErrGlobalCallsLayout):
		return translate(c, "admin.components.errors.calls_layout")
	case errors.Is(err, service.ErrStorageNameRequired):
		return translate(c, "settings.storage.errors.name_required")
	case errors.Is(err, service.ErrStorageEndpointRequired):
		return translate(c, "settings.storage.errors.endpoint_required")
	case errors.Is(err, service.ErrStorageRegionRequired):
		return translate(c, "settings.storage.errors.region_required")
	case errors.Is(err, service.ErrStorageBucketRequired):
		return translate(c, "settings.storage.errors.bucket_required")
	case errors.Is(err, service.ErrStorageAccessKeyRequired):
		return translate(c, "settings.storage.errors.access_key_required")
	case errors.Is(err, service.ErrStorageSecretKeyRequired):
		return translate(c, "settings.storage.errors.secret_key_required")
	case errors.Is(err, service.ErrStorageTestBodyMismatch):
		return translate(c, "settings.storage.test.errors.body_mismatch")
	case errors.Is(err, service.ErrInvalidSiteContextKey):
		return translate(c, "context.errors.invalid_key")
	case errors.Is(err, service.ErrSiteContextKeyAlreadyExists):
		return translate(c, "context.errors.key_exists")
	case errors.Is(err, service.ErrInvalidSiteContextValue):
		return translate(c, "context.errors.invalid_value")
	default:
		return err.Error()
	}
}

func mustPreviewHTML(renderedHTML string) template.HTML {
	return template.HTML(renderedHTML)
}
