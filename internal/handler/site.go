package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"net/http"
	"strconv"

	umono "github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/csp"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/service"
)

// pageTemplate is the shell of every page a visitor gets.
var pageTemplate = template.Must(template.ParseFS(umono.Views(), "layouts/page.html"))

type siteHandler struct {
	sitePageService *service.SitePageService
	optionService   *service.OptionService
	favicons        FaviconSource
	themeRelease    string
}

func NewSiteHandler(sps *service.SitePageService, os *service.OptionService, favicons FaviconSource, themeRelease string) *siteHandler {
	return &siteHandler{
		sitePageService: sps,
		optionService:   os,
		favicons:        favicons,
		themeRelease:    themeRelease,
	}
}

func (h *siteHandler) RenderRobotsTxt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	send(w, http.StatusOK, []byte(h.optionService.GetRobotsTxt()))
}

// RenderSitemap serves /sitemap.xml. It is 404 while the site address is not
// set.
func (h *siteHandler) RenderSitemap(w http.ResponseWriter, r *http.Request) {
	siteURL := h.optionService.GetSiteURL()
	if siteURL == "" {
		SendStatus(w, http.StatusNotFound)
		return
	}
	body, err := h.sitePageService.Sitemap(siteURL)
	if err != nil {
		SendStatus(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	send(w, http.StatusOK, body)
}

// RenderSitePage renders a page, or the 404 page, for a visitor, with its
// group's active theme or the fallback. A page's weak ETag is computed from
// the shell without the nonce, so it stays the same while the nonce changes
// with each request. A matching If-None-Match gets a 304 without a
// Content-Security-Policy, so the browser keeps the CSP whose nonce matches
// its copy.
func (h *siteHandler) RenderSitePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	translator := i18n.FromContext(ctx)

	status := http.StatusOK

	found := true
	page, err := h.sitePageService.GetRenderedBySlug(ctx, r.PathValue("slug"))
	if err != nil {
		if errors.Is(err, service.ErrSitePageNotFound) {
			defaultTitle, defaultContent := notFoundDefaults(translator)
			page, err = h.sitePageService.GetNotFoundPage(ctx, defaultTitle, defaultContent)
			if err != nil {
				// TODO: handle other errors
				SendStatus(w, http.StatusInternalServerError)
				return
			}
			status = http.StatusNotFound
			found = false
		} else {
			// TODO: handle other errors
			SendStatus(w, http.StatusInternalServerError)
			return
		}
	}

	release := page.Release
	if release == "" {
		release = h.themeRelease
	}

	data := map[string]any{
		"Title":        page.Name,
		"Content":      template.HTML(page.Content),
		"ThemeRelease": release,
		"Nonce":        "",
		"Lang":         "",
		"Dir":          "",
		"FaviconHref":  faviconHref(h.favicons),
	}
	if translator != nil {
		data["Lang"] = translator.Lang()
		data["Dir"] = translator.Dir()
	}
	w.Header().Set("Cache-Control", "no-cache")

	if found {
		withoutNonce, err := renderPage(data)
		if err != nil {
			SendStatus(w, http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256(withoutNonce)
		etag := "W/" + strconv.Quote(hex.EncodeToString(sum[:]))
		w.Header().Set("ETag", etag)
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			SendStatus(w, http.StatusNotModified)
			return
		}
	}

	nonce, err := csp.Nonce()
	if err != nil {
		SendStatus(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", csp.Header(nonce, csp.ImageOrigins(page.ImageURLs, baseURL(r))))

	data["Nonce"] = nonce
	body, err := renderPage(data)
	if err != nil {
		SendStatus(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	send(w, status, body)
}

// renderPage renders the shell of a page with data.
func renderPage(data map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// baseURL returns the scheme and the host the request was sent to. The
// X-Forwarded-Proto and X-Forwarded-Host headers are not read.
func baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
