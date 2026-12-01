package models

import (
	"errors"
	"net"
	"regexp"
	"strings"
)

// ErrPageDomainNotSpecified is returned when a website page has no domain.
var ErrPageDomainNotSpecified = errors.New("Page domain not specified")

// ErrPageDomainInvalid is returned when a website page domain is not a valid hostname.
var ErrPageDomainInvalid = errors.New("Page domain is not a valid hostname")

// ErrPageEntryPointInvalid is returned when a website page entry point is not a safe relative path.
var ErrPageEntryPointInvalid = errors.New("Page entry point is not a valid relative path")

// ErrPagePhishingPathInvalid is returned when a website page phishing path is not a safe relative path.
var ErrPagePhishingPathInvalid = errors.New("Page phishing path is not a valid relative path")

// ErrPageDomainInUse is returned when another page already claims the same domain.
var ErrPageDomainInUse = errors.New("Page domain already in use")

var domainLabelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeDomain lowercases a domain and strips any scheme, path, port, and
// trailing dot so that matching against the Host header is predictable.
func NormalizeDomain(domain string) string {
	d := strings.TrimSpace(strings.ToLower(domain))
	d = strings.TrimPrefix(d, "http://")
	d = strings.TrimPrefix(d, "https://")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if host, _, err := net.SplitHostPort(d); err == nil {
		d = host
	}
	return strings.TrimSuffix(d, ".")
}

// validateDomain checks that d is a syntactically valid hostname.
func validateDomain(d string) error {
	if d == "" {
		return ErrPageDomainNotSpecified
	}
	if len(d) > 253 {
		return ErrPageDomainInvalid
	}
	labels := strings.Split(d, ".")
	for _, label := range labels {
		if !domainLabelRE.MatchString(label) {
			return ErrPageDomainInvalid
		}
	}
	return nil
}

// NormalizeEntryPoint returns a clean, relative entry point path.
func NormalizeEntryPoint(entry string) string {
	entry = strings.TrimSpace(strings.ReplaceAll(entry, "\\", "/"))
	entry = strings.TrimPrefix(entry, "/")
	if entry == "" {
		return "index.html"
	}
	if clean, ok := safeRelPath(entry); ok {
		return clean
	}
	return entry
}

// validateEntryPoint checks that entry is a safe relative path.
func validateEntryPoint(entry string) error {
	clean, ok := safeRelPath(entry)
	if !ok || clean == "" || clean == "." {
		return ErrPageEntryPointInvalid
	}
	return nil
}

// NormalizePhishingPath returns a clean, relative phishing path, or "" when
// none is configured.
func NormalizePhishingPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return ""
	}
	if clean, ok := safeRelPath(p); ok {
		return clean
	}
	return p
}

// validatePhishingPath checks that p is empty or a safe relative path.
func validatePhishingPath(p string) error {
	if p == "" {
		return nil
	}
	clean, ok := safeRelPath(p)
	if !ok || clean == "" || clean == "." {
		return ErrPagePhishingPathInvalid
	}
	return nil
}

// domainAvailable reports whether no other page already uses the domain.
// excludeID allows a page to keep its own domain when edited.
func domainAvailable(domain string, excludeID int64) error {
	var count int
	err := db.Model(&Page{}).Where("domain = ? AND id <> ?", domain, excludeID).Count(&count).Error
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrPageDomainInUse
	}
	return nil
}

// GetPageByDomain returns the page that serves the given host, if any.
func GetPageByDomain(domain string) (Page, error) {
	p := Page{}
	err := db.Where("domain = ? AND is_website = ?", NormalizeDomain(domain), true).Find(&p).Error
	return p, err
}
