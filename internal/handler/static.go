package handler

import (
	"io/fs"
	"net/http"
)

// NewStaticHandler returns the handler of the files of public/ under
// /static/: net/http's file server with the cache of the release. A release
// caches the files for a year: their URLs carry the version, which changes
// with every release. A local build is always "dev", so the browser
// revalidates them. A directory is 404, as a missing file is: its content is
// not listed.
func NewStaticHandler(files fs.FS, version string) http.Handler {
	cacheControl := "public, max-age=31536000, immutable"
	if version == "dev" {
		cacheControl = "no-cache"
	}
	server := http.FileServerFS(filesOnly{files})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", cacheControl)
		server.ServeHTTP(w, r)
	})
}

// filesOnly is a file system whose directories do not open, as if they did
// not exist.
type filesOnly struct {
	fs.FS
}

func (f filesOnly) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.IsDir() {
		file.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return file, nil
}
