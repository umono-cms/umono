package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// serve sends req to app through a test server and returns the response with
// its body read. Redirects are not followed, and the response is the one a
// client gets: a HEAD response has no body, and a 304 has no Content-Type.
func serve(t *testing.T, app http.Handler, req *http.Request) *http.Response {
	t.Helper()

	server := httptest.NewServer(app)
	defer server.Close()
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()

	out := req.Clone(req.Context())
	out.RequestURI = ""
	out.URL.Scheme = "http"
	out.URL.Host = server.Listener.Addr().String()

	res, err := transport.RoundTrip(out)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatalf("%s %s: read body: %v", req.Method, req.URL, err)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	return res
}
