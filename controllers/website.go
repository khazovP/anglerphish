package controllers

import (
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strings"

	ctx "github.com/gophish/gophish/context"
	log "github.com/gophish/gophish/logger"
	"github.com/gophish/gophish/models"
)

const websiteRidCookie = "gophish_rid"

// hostOnly lowercases a Host header value and strips any port and trailing dot.
func hostOnly(host string) string {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(host, ".")
}

// lookupWebsite returns the website landing page that serves the given host.
func lookupWebsite(host string) (models.Page, bool) {
	if host == "" {
		return models.Page{}, false
	}
	p, err := models.GetPageByDomain(host)
	if err != nil || p.Id == 0 || !p.IsWebsite {
		return models.Page{}, false
	}
	return p, true
}

func websiteRidFromCookie(r *http.Request) string {
	c, err := r.Cookie(websiteRidCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func setRidCookie(w http.ResponseWriter, r *http.Request, rid string) {
	if rid == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     websiteRidCookie,
		Value:    rid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
}

func isHTMLPath(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return ext == ".html" || ext == ".htm"
}

// websiteContentType returns the MIME type for a stored file, ignoring any
// query-like suffix that ended up in its name (e.g. "app.js?v=123").
func websiteContentType(rel string) string {
	if i := strings.IndexByte(rel, '?'); i >= 0 {
		rel = rel[:i]
	}
	return mime.TypeByExtension(strings.ToLower(path.Ext(rel)))
}

// websiteResolve identifies the recipient for a website request using the
// query string (falling back to the identity cookie) and returns the
// campaign context needed to personalize the page.
func websiteResolve(r *http.Request) (*http.Request, models.Result, models.Campaign, bool) {
	rr, err := setupContext(r)
	if err != nil {
		return r, models.Result{}, models.Campaign{}, false
	}
	if _, ok := ctx.Get(rr, "result").(models.EmailRequest); ok {
		return rr, models.Result{}, models.Campaign{}, false
	}
	rs, ok := ctx.Get(rr, "result").(models.Result)
	if !ok {
		return rr, models.Result{}, models.Campaign{}, false
	}
	c, ok := ctx.Get(rr, "campaign").(models.Campaign)
	if !ok {
		return rr, models.Result{}, models.Campaign{}, false
	}
	return rr, rs, c, true
}

// websiteTemplateContext builds the template context for a website request,
// mirroring the campaign-type handling in PhishHandler.
func websiteTemplateContext(c models.Campaign, rs models.Result) (models.PhishingTemplateContext, error) {
	switch c.Type {
	case "sms":
		stx, err := models.NewSMSTemplateContext(&c, rs.BaseRecipient, rs.RId)
		if err != nil {
			return models.PhishingTemplateContext{}, err
		}
		return models.PhishingTemplateContext{
			BaseRecipient: rs.BaseRecipient,
			RId:           rs.RId,
			URL:           stx.URL,
			TrackingURL:   stx.TrackingURL,
			Tracker:       "<img alt='' style='display: none' src='" + stx.TrackingURL + "'/>",
			From:          stx.From,
			BaseURL:       stx.BaseURL,
		}, nil
	case "generic":
		trackingURL, err := models.ExecuteTemplate(c.URL, nil)
		if err != nil {
			trackingURL = c.URL
		}
		return models.PhishingTemplateContext{
			BaseRecipient: rs.BaseRecipient,
			RId:           rs.RId,
			URL:           c.URL,
			TrackingURL:   trackingURL + "/track?rid=" + rs.RId,
			Tracker:       "<img alt='' style='display: none' src='" + trackingURL + "/track?rid=" + rs.RId + "'/>",
			BaseURL:       c.URL,
		}, nil
	default:
		return models.NewPhishingTemplateContext(&c, rs.BaseRecipient, rs.RId)
	}
}

// serveWebsite serves a file from a website landing page's directory.
func (ps *PhishingServer) serveWebsite(w http.ResponseWriter, r *http.Request, p models.Page) {
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" {
		rel = p.EntryPoint
	}
	clean, ok := models.CleanWebsitePath(rel)
	if !ok {
		customNotFound(w, r)
		return
	}
	full, ok := models.PageSitePath(p, clean)
	if !ok {
		customNotFound(w, r)
		return
	}
	info, err := os.Stat(full)
	if err == nil && info.IsDir() {
		clean, ok = models.CleanWebsitePath(path.Join(clean, "index.html"))
		if !ok {
			customNotFound(w, r)
			return
		}
		full, ok = models.PageSitePath(p, clean)
		if !ok {
			customNotFound(w, r)
			return
		}
		info, err = os.Stat(full)
	}
	if err != nil || info.IsDir() {
		customNotFound(w, r)
		return
	}

	// The phishing path is the only path that records a click and gets
	// template substitution. When unset, fall back to the entry point so
	// existing pages keep their behavior.
	phishingPath := p.PhishingPath
	if phishingPath == "" {
		phishingPath = p.EntryPoint
	}
	isPhishing := clean == phishingPath

	if !isHTMLPath(clean) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Saved sites sometimes bake a query string into the file name
		// (e.g. "app.js%3Fv=123"). Resolve the MIME type from the extension
		// before the "?" so the browser doesn't have to sniff.
		if strings.Contains(clean, "?") {
			if ct := websiteContentType(clean); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		http.ServeFile(w, r, full)
		return
	}

	if r.Method == "POST" {
		ps.serveWebsiteFormSubmit(w, r, p, full, isPhishing)
		return
	}

	rr, rs, c, identified := websiteResolve(r)
	if identified {
		if isPhishing {
			if d, ok := ctx.Get(rr, "details").(models.EventDetails); ok {
				if err := rs.HandleClickedLink(d); err != nil {
					log.Error(err)
				}
			}
		}
		setRidCookie(w, r, rs.RId)
	}
	writeWebsiteHTML(w, r, full, rs, c, identified && isPhishing)
}

func (ps *PhishingServer) serveWebsiteFormSubmit(w http.ResponseWriter, r *http.Request, p models.Page, full string, isPhishing bool) {
	rr, rs, c, identified := websiteResolve(r)
	// Allow the form submit itself to be personalized so server-side
	// validation errors still render, but only on the phishing path.
	personalize := identified && isPhishing
	if !identified {
		writeWebsiteHTML(w, r, full, rs, c, false)
		return
	}
	if d, ok := ctx.Get(rr, "details").(models.EventDetails); ok {
		if err := rs.HandleFormSubmit(d); err != nil {
			log.Error(err)
		}
	}
	// Note: MFA simulation is not supported for website landing pages.
	if personalize && p.RedirectURL != "" {
		ptx, err := websiteTemplateContext(c, rs)
		if err != nil {
			log.Error(err)
			customNotFound(w, r)
			return
		}
		redirectURL, err := models.ExecuteTemplate(p.RedirectURL, ptx)
		if err != nil {
			log.Error(err)
			customNotFound(w, r)
			return
		}
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}
	writeWebsiteHTML(w, r, full, rs, c, personalize)
}

// writeWebsiteHTML writes a website HTML file to the response, personalizing it
// with recipient variables only when personalize is set (the phishing path).
func writeWebsiteHTML(w http.ResponseWriter, r *http.Request, full string, rs models.Result, c models.Campaign, personalize bool) {
	b, err := os.ReadFile(full)
	if err != nil {
		customNotFound(w, r)
		return
	}
	html := string(b)
	if personalize {
		if ptx, err := websiteTemplateContext(c, rs); err == nil {
			if out, err := models.ExecuteTemplate(html, ptx); err == nil {
				html = out
			} else {
				log.Error(err)
			}
		} else {
			log.Error(err)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write([]byte(html))
}
