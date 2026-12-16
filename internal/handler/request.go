package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	umono "github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/session"
)

// Func is a handler of the admin interface on net/http. An error it returns
// is logged and answered with 500; its text is not written into the
// response.
type Func func(w http.ResponseWriter, r *http.Request) error

func (f Func) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := f(w, r)
	if err == nil {
		return
	}
	var status statusError
	if errors.As(err, &status) {
		SendStatus(w, int(status))
		return
	}
	log.Printf("error: %s %s: %v", r.Method, r.URL.Path, err)
	SendStatus(w, http.StatusInternalServerError)
}

// Redirect answers with code and the Location url, without a body.
func Redirect(w http.ResponseWriter, url string, code int) {
	w.Header().Set("Location", url)
	w.WriteHeader(code)
}

// SessionID returns the value of the session cookie r comes with, or "".
func SessionID(r *http.Request) string {
	cookie, err := r.Cookie(session.CookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// isHTMX reports whether r is a request of htmx.
func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

// faviconHrefKey is the key of the context value that holds the address the
// views link the favicon with.
type faviconHrefKey struct{}

// withFaviconHref returns a copy of r whose context holds href, the address
// the views link the favicon with.
func withFaviconHref(r *http.Request, href string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), faviconHrefKey{}, href))
}

// viewData adds the values every view gets to data: the translator of the
// request, its language and direction, whether it comes from htmx, the
// version of Umono, the address of the favicon and which part of the admin
// interface htmx sends it from.
func viewData(r *http.Request, data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	translator := i18n.FromContext(r.Context())
	current := r.Header.Get("HX-Current-URL")
	data["I18n"] = translator
	data["Lang"] = translator.Lang()
	data["Dir"] = translator.Dir()
	data["IsHTMX"] = isHTMX(r)
	data["Version"] = umono.Version
	data["FaviconHref"] = r.Context().Value(faviconHrefKey{})
	data["IsAlreadyOnSettings"] = strings.Contains(current, "/admin/settings")
	data["IsAlreadyOnSystem"] = strings.Contains(current, "/admin/system")
	data["IsAlreadyOnSitePages"] = strings.Contains(current, "/admin/site-pages")
	data["IsAlreadyOnComponents"] = strings.Contains(current, "/admin/components")
	data["IsAlreadyOnMedia"] = strings.Contains(current, "/admin/media")
	data["IsAlreadyOnContext"] = strings.Contains(current, "/admin/context")
	return data
}

// render renders the view name with the values every view gets and data,
// wrapped in layouts, and answers with it as HTML.
func render(w http.ResponseWriter, r *http.Request, name string, data map[string]any, layouts ...string) error {
	templates, err := views()
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := templates.Render(&buf, name, viewData(r, data), layouts...); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	send(w, http.StatusOK, buf.Bytes())
	return nil
}

// FiberLocals returns the values the middlewares give r as the locals of
// Fiber, for the handlers that are still on Fiber.
func FiberLocals(r *http.Request) map[string]any {
	translator := i18n.FromContext(r.Context())
	return map[string]any{
		"I18n":           translator,
		"Lang":           translator.Lang(),
		"Dir":            translator.Dir(),
		"IsHTMX":         isHTMX(r),
		faviconHrefLocal: r.Context().Value(faviconHrefKey{}),
	}
}

// statusError is an error a handler returns to be answered with its status
// code and status text, such as errBadRequest for a malformed ID.
type statusError int

func (e statusError) Error() string {
	return http.StatusText(int(e))
}

const (
	errBadRequest          = statusError(http.StatusBadRequest)
	errNotFound            = statusError(http.StatusNotFound)
	errInternalServerError = statusError(http.StatusInternalServerError)
)

// translatorOf returns the translator the middlewares give r.
func translatorOf(r *http.Request) *i18n.Translator {
	return i18n.FromContext(r.Context())
}

// queryInt returns the query value key of r as an int, 0 when it is missing
// or not a number.
func queryInt(r *http.Request, key string) int {
	n, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil {
		return 0
	}
	return n
}

// multipartMemory is how much of a multipart/form-data body is kept in
// memory. The rest of its files are written to temporary files.
const multipartMemory = 32 << 20

// formFile returns the first file of the form field key of r.
func formFile(r *http.Request, key string) (*multipart.FileHeader, error) {
	if err := r.ParseMultipartForm(multipartMemory); err != nil {
		return nil, err
	}
	files := r.MultipartForm.File[key]
	if len(files) == 0 {
		return nil, http.ErrMissingFile
	}
	return files[0], nil
}

// sendJSON answers with code and v as JSON.
func sendJSON(w http.ResponseWriter, code int, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	send(w, code, body)
	return nil
}

// sendText answers with code and text as plain text.
func sendText(w http.ResponseWriter, code int, text string) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	send(w, code, []byte(text))
	return nil
}
