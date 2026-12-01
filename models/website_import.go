package models

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	log "github.com/gophish/gophish/logger"
)

// WebsiteManifest is the JSON descriptor an operator drops next to a site's
// content as <SitesDataDir>/<site>/manifest.json.
type WebsiteManifest struct {
	Name               string `json:"name"`
	Domain             string `json:"domain"`
	EntryPoint         string `json:"entry_point"`
	PhishingPath       string `json:"phishing_path"`
	CaptureCredentials bool   `json:"capture_credentials"`
	CapturePasswords   bool   `json:"capture_passwords"`
	RedirectURL        string `json:"redirect_url"`
}

// uploadedDirRE matches the numeric directories used for uploaded websites, so
// the import scanner never treats them as manifest sites.
var uploadedDirRE = regexp.MustCompile(`^\d+$`)

// ImportWebsites creates or updates a website landing page for every
// <SitesDataDir>/<site>/manifest.json found. Files are served in place, so
// running this on every startup only re-syncs metadata and is idempotent.
// A broken manifest is logged and skipped without stopping the others.
func ImportWebsites() {
	root := SitesDataDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return // no data directory yet
	}
	for _, e := range entries {
		if !e.IsDir() || uploadedDirRE.MatchString(e.Name()) {
			continue
		}
		if err := importWebsite(root, e.Name()); err != nil {
			log.Errorf("website import %q: %v", e.Name(), err)
		}
	}
}

func importWebsite(root, site string) error {
	base := filepath.Join(root, site)
	b, err := os.ReadFile(filepath.Join(base, "manifest.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	m := WebsiteManifest{}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("invalid manifest: %w", err)
	}
	m.Domain = NormalizeDomain(m.Domain)
	if m.Domain == "" {
		return fmt.Errorf("manifest has no domain")
	}
	if m.Name == "" {
		m.Name = site
	}
	entry := NormalizeEntryPoint(m.EntryPoint)
	phishing := NormalizePhishingPath(m.PhishingPath)
	contentDir := WebsiteRoot(Page{SiteName: site})
	if !WebsiteEntryExists(contentDir, entry) {
		return fmt.Errorf("entry point %q not found under %s", entry, contentDir)
	}
	if phishing != "" && !WebsiteEntryExists(contentDir, phishing) {
		return fmt.Errorf("phishing path %q not found under %s", phishing, contentDir)
	}

	p, err := GetPageByDomain(m.Domain)
	switch {
	case err == nil && p.Id != 0:
		if !p.IsWebsite {
			return fmt.Errorf("domain %q is used by a non-website page", m.Domain)
		}
		if p.SiteName != site {
			return fmt.Errorf("domain %q is already used by site %q", m.Domain, p.SiteName)
		}
	default:
		p = Page{UserId: 1, IsWebsite: true, SiteName: site}
	}
	p.Name = m.Name
	p.Domain = m.Domain
	p.EntryPoint = entry
	p.PhishingPath = phishing
	p.CaptureCredentials = m.CaptureCredentials
	p.CapturePasswords = m.CapturePasswords
	p.RedirectURL = m.RedirectURL
	p.HTML = ""
	if p.Id == 0 {
		if err := PostPage(&p); err != nil {
			return err
		}
	} else if err := PutPage(&p); err != nil {
		return err
	}
	return ProcessWebsiteHTMLFiles(contentDir, p.CaptureCredentials, p.CapturePasswords)
}
