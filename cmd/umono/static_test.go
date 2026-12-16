package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/umono-cms/umono"
)

// TestStaticCacheControl checks that a release caches /static for a year,
// while a local build, whose URLs always carry ?v=dev, revalidates it.
func TestStaticCacheControl(t *testing.T) {
	cases := []struct {
		version string
		want    string
	}{
		{version: "dev", want: "no-cache"},
		{version: "v0.9.0", want: "public, max-age=31536000, immutable"},
	}

	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			old := umono.Version
			umono.Version = tc.version
			t.Cleanup(func() { umono.Version = old })

			app, _ := newTestApp(t)
			res := serve(t, app, httptest.NewRequest(http.MethodGet, "/static/js/admin.js?v="+tc.version, nil))
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", res.StatusCode)
			}
			if got := res.Header.Get("Cache-Control"); got != tc.want {
				t.Errorf("Cache-Control = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStaticDirectoryNotFound checks that a directory under /static/ is 404,
// as a missing file is, and its content is not listed.
func TestStaticDirectoryNotFound(t *testing.T) {
	app, _ := newTestApp(t)

	for _, path := range []string{"/static/css", "/static/fonts/inter"} {
		res := serve(t, app, httptest.NewRequest(http.MethodGet, path, nil))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, res.StatusCode)
		}
	}
}
