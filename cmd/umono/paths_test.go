package main

import "testing"

func TestRoutedPath(t *testing.T) {
	cases := []struct {
		method   string
		sent     string
		wantPath string
		wantOK   bool
	}{
		{"GET", "", "/", true},
		{"GET", "/", "/", true},
		{"GET", "//", "/", true},
		{"GET", "/post/", "/post", true},
		{"GET", "/post//", "/post", true},
		{"GET", "/p%6Fst", "/p%256Fst", true},
		{"GET", "/.", "/%2E", true},
		{"GET", "/a/../post", "/a/%2E%2E/post", true},
		{"GET", "//post", "", false},
		{"GET", "/uploads//visitor.png", "", false},
		{"GET", "/static//css/a.css", "/static/%2Fcss/a.css", true},
		{"GET", "/static", "/static/", true},
		{"GET", "/staticx", "/staticx", true},
		{"GET", "/_theme/r//theme.css", "/_theme/r/%2Ftheme.css", true},
		{"GET", "/_theme/r///theme.css", "/_theme/r/%2F/theme.css", true},
		{"GET", "*", "", false},
		{"GET", "/static/", "/static/", true},
		{"GET", "/static//", "/static", true},
		{"HEAD", "/static///", "/static", true},
		{"POST", "/static", "/static/", true},
		{"POST", "/static//", "/static/", true},
	}
	for _, c := range cases {
		path, ok := routedPath(c.method, c.sent)
		if path != c.wantPath {
			t.Errorf("routedPath(%q, %q) path = %q, want %q", c.method, c.sent, path, c.wantPath)
		}
		if ok != c.wantOK {
			t.Errorf("routedPath(%q, %q) ok = %v, want %v", c.method, c.sent, ok, c.wantOK)
		}
	}
}
