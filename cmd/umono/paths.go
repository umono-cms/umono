package main

import (
	"net/http"
	"net/url"
	"strings"
)

// routeRawPath routes a request by the path as it was sent, as Fiber did.
//
// ServeMux unescapes each segment of the path before it matches it, and it
// redirects a path with an empty, "." or ".." segment to the cleaned path.
// Fiber matched the path as it was sent and only ignored its trailing
// slashes. So that every path keeps its route and its answer, next gets the
// path of routedPath. A path without a route is 404.
func routeRawPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routed, ok := routedPath(r.Method, r.URL.EscapedPath())
		if !ok {
			http.NotFound(w, r)
			return
		}
		path, err := url.PathUnescape(routed)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		u := *r.URL
		u.Path, u.RawPath = path, routed
		r = r.WithContext(r.Context())
		r.URL = &u
		next.ServeHTTP(w, r)
	})
}

// routedPath returns the path that ServeMux routes the path sent by, and
// false when sent had no route in Fiber. Trailing slashes are removed. "%" is
// escaped, so ServeMux matches a segment as it was sent. The "." and ".."
// segments are escaped, so ServeMux keeps them. An empty segment is escaped
// into the next segment, so a {name...} wildcard holds the rest of the path
// as it was sent. As in Fiber, a {name} wildcard does not match an empty
// segment, so a path with an empty first segment, or with an empty second
// segment outside /static/, has no route.
// /static is routed as /static/, so it has the route of the files under it,
// as with Fiber's middleware on /static. That middleware found no file for
// /static followed by two or more slashes, and passed a GET or a HEAD of it
// on to the page route, so such a path is routed as the page /static.
func routedPath(method, sent string) (string, bool) {
	trimmed := strings.TrimRight(sent, "/")
	if trimmed == "" {
		return "/", true
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	segments := strings.Split(trimmed[1:], "/")
	for i, segment := range segments {
		switch segment {
		case "":
			if i == 0 || (i == 1 && segments[0] != "static") {
				return "", false
			}
		case ".":
			segments[i] = "%2E"
		case "..":
			segments[i] = "%2E%2E"
		default:
			segments[i] = strings.ReplaceAll(segment, "%", "%25")
		}
	}
	routed := strings.ReplaceAll("/"+strings.Join(segments, "/"), "//", "/%2F")
	if routed == "/static" && !(strings.HasSuffix(sent, "//") && (method == http.MethodGet || method == http.MethodHead)) {
		routed = "/static/"
	}
	return routed, true
}
