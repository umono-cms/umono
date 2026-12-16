package handler

import (
	"net/http"

	"github.com/umono-cms/umono/internal/theme"
)

// themeAssets are the assets of the active themes by release, and those of
// the theme in development.
type themeAssets interface {
	Asset(release, name string) ([]byte, bool)
	DevAsset(name string) ([]byte, bool, error)
}

// themeHandler serves the themes under /_theme/{release}/. The release
// changes with the content, so the files are cached forever.
type themeHandler struct {
	fallback theme.Fallback
	assets   themeAssets
}

func NewThemeHandler(fallback theme.Fallback, assets themeAssets) *themeHandler {
	return &themeHandler{fallback: fallback, assets: assets}
}

// Serve serves the fallback theme's theme.css and the files under assets/ of
// the active themes and of the theme in development. Every other path is 404.
func (h *themeHandler) Serve(w http.ResponseWriter, r *http.Request) {
	release, name := r.PathValue("release"), r.PathValue("name")
	if release == h.fallback.Release {
		if name != "theme.css" {
			SendStatus(w, http.StatusNotFound)
			return
		}
		sendThemeFile(w, theme.ContentType(name), h.fallback.CSS)
		return
	}
	contentType := theme.ContentType(name)
	if contentType == "" {
		SendStatus(w, http.StatusNotFound)
		return
	}
	if release == theme.DevRelease {
		h.serveDev(w, contentType, name)
		return
	}
	b, ok := h.assets.Asset(release, name)
	if !ok {
		SendStatus(w, http.StatusNotFound)
		return
	}
	sendThemeFile(w, contentType, b)
}

// serveDev serves assets/name of the theme in development. Every response is
// no-store, so a reload gets the current file (privilege #6). A failed check
// of theme.css is an error status; the dev proxy shows its text.
func (h *themeHandler) serveDev(w http.ResponseWriter, contentType, name string) {
	w.Header().Set("Cache-Control", "no-store")
	b, ok, err := h.assets.DevAsset(name)
	if err != nil {
		SendStatus(w, http.StatusInternalServerError)
		return
	}
	if !ok {
		SendStatus(w, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	send(w, http.StatusOK, b)
}

func sendThemeFile(w http.ResponseWriter, contentType string, b []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	send(w, http.StatusOK, b)
}
