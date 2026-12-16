package handler

import (
	"net/http"
	"net/http/httptest"
)

// serve serves req with h and returns the response.
func serve(h http.Handler, req *http.Request) *http.Response {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}
