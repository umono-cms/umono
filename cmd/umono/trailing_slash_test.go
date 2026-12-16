package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/umono-cms/umono/internal/theme"
)

// TestTrailingSlashRedirects checks that a GET or a HEAD of a path that ends
// with "/", of the site or of the admin interface, is redirected permanently
// to the path without it, with its query, that / and a POST are not
// redirected, and that the redirect does not loop: /_theme/<release> is 404
// and not redirected back.
func TestTrailingSlashRedirects(t *testing.T) {
	app, _ := newTestApp(t)
	release := theme.NewFallback().Release

	cases := []struct {
		method   string
		path     string
		location string // empty when the request is not redirected
	}{
		{http.MethodGet, "/yazi/?a=1", "/yazi?a=1"},
		{http.MethodGet, "/yazi//", "/yazi"},
		{http.MethodHead, "/yazi/", "/yazi"},
		{http.MethodGet, "//", "/"},
		{http.MethodGet, "/_theme/" + release + "/", "/_theme/" + release},
		{http.MethodGet, "/", ""},
		{http.MethodPost, "/yazi/", ""},
		{http.MethodGet, "/admin/", "/admin"},
		{http.MethodGet, "/admin/settings/general/?a=1", "/admin/settings/general?a=1"},
		{http.MethodGet, "/admin/settings/general//", "/admin/settings/general"},
		{http.MethodHead, "/admin/media/", "/admin/media"},
		{http.MethodPost, "/admin/site-pages/", ""},
	}
	for _, c := range cases {
		res := serve(t, app, httptest.NewRequest(c.method, c.path, nil))
		if c.location == "" {
			if res.StatusCode == http.StatusMovedPermanently {
				t.Errorf("%s %s: status = 301, want no redirect", c.method, c.path)
			}
			continue
		}
		if res.StatusCode != http.StatusMovedPermanently {
			t.Errorf("%s %s: status = %d, want 301", c.method, c.path, res.StatusCode)
		}
		if got := res.Header.Get("Location"); got != c.location {
			t.Errorf("%s %s: Location = %q, want %q", c.method, c.path, got, c.location)
		}
	}

	res := serve(t, app, httptest.NewRequest(http.MethodGet, "/_theme/"+release, nil))
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("GET /_theme/%s: status = %d, want 404", release, res.StatusCode)
	}
}
