package handler

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
)

// staticTypes are the content types of the file types under public/, as
// Fiber's filesystem middleware set them; other types come from the mime
// package.
var staticTypes = map[string]string{
	".css":   "text/css",
	".js":    "text/javascript",
	".txt":   "text/plain",
	".woff2": "font/woff2",
}

// staticType returns the content type of the file with the name.
func staticType(name string) string {
	ext := path.Ext(name)
	if contentType, ok := staticTypes[ext]; ok {
		return contentType
	}
	if contentType := mime.TypeByExtension(ext); contentType != "" {
		return contentType
	}
	return "application/octet-stream"
}

// staticHandler serves the files of public/ under /static/.
type staticHandler struct {
	files        fs.FS
	cacheControl string
}

// NewStaticHandler returns a handler that serves files. A release caches them
// for a year: their URLs carry the version, which changes with every release.
// A local build is always "dev", so the browser revalidates them.
func NewStaticHandler(files fs.FS, version string) *staticHandler {
	cacheControl := "public, max-age=31536000, immutable"
	if version == "dev" {
		cacheControl = "no-cache"
	}
	return &staticHandler{files: files, cacheControl: cacheControl}
}

// Serve serves the file at the path value "path", the directory of the files
// when it is empty. Every answer has the cache of the release. It answers as
// Fiber's filesystem middleware and router did: a directory is 403, a missing
// file is 404, and a method other than GET and HEAD is 405 on /static and 404
// below it.
func (h *staticHandler) Serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", h.cacheControl)
	name := r.PathValue("path")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if name == "" {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		http.NotFound(w, r)
		return
	}
	if name == "" {
		name = "."
	}
	file, err := h.files.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		SendStatus(w, http.StatusInternalServerError)
		return
	}
	if info.IsDir() {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", staticType(name))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	if r.Method == http.MethodHead {
		return
	}
	io.Copy(w, file)
}
