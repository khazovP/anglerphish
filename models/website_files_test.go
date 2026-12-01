package models

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/check.v1"
)

func strReader(s string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(s)), nil
	}
}

func TestSafeRelPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"index.html", "index.html", true},
		{"a/b/c.css", "a/b/c.css", true},
		{"a/./b.css", "a/b.css", true},
		{"./index.html", "index.html", true},
		{"a\\b.css", "a/b.css", true},
		{"../evil", "", false},
		{"a/../../evil", "", false},
		{"/etc/passwd", "", false},
		{"", "", false},
		{".", "", false},
		{"C:/Windows", "", false},
	}
	for _, tc := range cases {
		got, ok := safeRelPath(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("safeRelPath(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNormalizePhishingPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"/download/123456.html", "download/123456.html"},
		{"download\\123456.html", "download/123456.html"},
		{"download/123456.html", "download/123456.html"},
	}
	for _, tc := range cases {
		if got := NormalizePhishingPath(tc.in); got != tc.want {
			t.Errorf("NormalizePhishingPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWriteWebsiteFilesStripsCommonRoot(t *testing.T) {
	dir := t.TempDir()
	files := []WebsiteInputFile{
		{Name: "site/index.html", Open: strReader("<html></html>")},
		{Name: "site/assets/app.css", Open: strReader("body{}")},
		{Name: "site/__MACOSX/._index.html", Open: strReader("junk")},
	}
	got, err := WriteWebsiteFiles(dir, files)
	if err != nil {
		t.Fatalf("WriteWebsiteFiles: %v", err)
	}
	want := []string{"index.html", "assets/app.css"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Fatalf("index.html not written: %v", err)
	}
}

func TestWriteWebsiteFilesRejectsUnsafe(t *testing.T) {
	for _, name := range []string{"../evil", "/etc/passwd", "a/../../b", "C:\\Windows"} {
		_, err := WriteWebsiteFiles(t.TempDir(), []WebsiteInputFile{{Name: name, Open: strReader("x")}})
		if err != ErrUnsafeWebsitePath {
			t.Errorf("WriteWebsiteFiles(%q) err = %v, want ErrUnsafeWebsitePath", name, err)
		}
	}
}

func TestSafeJoinRelativeRoot(t *testing.T) {
	got, err := safeJoin("./data", "assets/app.css")
	if err != nil {
		t.Fatalf("safeJoin relative root: %v", err)
	}
	if want := filepath.Join("data", "assets", "app.css"); got != want {
		t.Fatalf("safeJoin = %q, want %q", got, want)
	}
	if _, err := safeJoin("./data", "../evil"); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
}

func TestExtractZipTo(t *testing.T) {
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	for name, body := range map[string]string{
		"site/index.html":   "<html></html>",
		"site/assets/a.css": "a{}",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()

	zipPath := filepath.Join(t.TempDir(), "site.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	got, err := ExtractZipTo(dir, zipPath)
	if err != nil {
		t.Fatalf("ExtractZipTo: %v", err)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "assets/a.css,index.html" {
		t.Fatalf("got %v", got)
	}
}

func (s *ModelsSuite) TestWebsiteValidateNormalizes(c *check.C) {
	p := Page{Name: "Site", IsWebsite: true, Domain: "HTTPS://Login.Example.com:8443/path/", EntryPoint: "/"}
	c.Assert(p.Validate(), check.Equals, nil)
	c.Assert(p.Domain, check.Equals, "login.example.com")
	c.Assert(p.EntryPoint, check.Equals, "index.html")

	missing := Page{Name: "Site", IsWebsite: true}
	c.Assert(missing.Validate(), check.Equals, ErrPageDomainNotSpecified)

	bad := Page{Name: "Site", IsWebsite: true, Domain: "not a domain"}
	c.Assert(bad.Validate(), check.Equals, ErrPageDomainInvalid)

	badEntry := Page{Name: "Site", IsWebsite: true, Domain: "ok.test", EntryPoint: "../evil"}
	c.Assert(badEntry.Validate(), check.Equals, ErrPageEntryPointInvalid)

	withPhishing := Page{Name: "Site", IsWebsite: true, Domain: "ok.test", PhishingPath: "/download/123456.html"}
	c.Assert(withPhishing.Validate(), check.Equals, nil)
	c.Assert(withPhishing.PhishingPath, check.Equals, "download/123456.html")

	badPhishing := Page{Name: "Site", IsWebsite: true, Domain: "ok.test", PhishingPath: "../evil"}
	c.Assert(badPhishing.Validate(), check.Equals, ErrPagePhishingPathInvalid)
}

func (s *ModelsSuite) TestWebsiteDomainUniqueness(c *check.C) {
	p1 := Page{Name: "a", IsWebsite: true, Domain: "x.test"}
	c.Assert(PostPage(&p1), check.Equals, nil)

	p2 := Page{Name: "b", IsWebsite: true, Domain: "X.Test"}
	c.Assert(PostPage(&p2), check.Equals, ErrPageDomainInUse)

	// A page may keep its own domain when edited.
	c.Assert(PutPage(&p1), check.Equals, nil)

	got, err := GetPageByDomain("x.test")
	c.Assert(err, check.Equals, nil)
	c.Assert(got.Id, check.Equals, p1.Id)
}

func (s *ModelsSuite) TestImportWebsites(c *check.C) {
	dir := c.MkDir()
	orig := conf.SitesDataDir
	conf.SitesDataDir = dir
	defer func() { conf.SitesDataDir = orig }()

	content := filepath.Join(dir, "contoso", "content")
	c.Assert(os.MkdirAll(content, 0755), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(content, "index.html"),
		[]byte(`<html><form method="post"><input name="u"></form></html>`), 0644), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(content, "login.html"),
		[]byte(`<html><form method="post"><input name="u"></form></html>`), 0644), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "contoso", "manifest.json"),
		[]byte(`{"name":"Contoso","domain":"login.contoso.test","entry_point":"index.html","phishing_path":"login.html","capture_credentials":true}`), 0644), check.IsNil)

	// A manifest whose entry point is missing must be skipped, not fatal.
	c.Assert(os.MkdirAll(filepath.Join(dir, "broken"), 0755), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "broken", "manifest.json"),
		[]byte(`{"domain":"broken.test","entry_point":"missing.html"}`), 0644), check.IsNil)

	// A manifest whose phishing path does not exist must also be skipped.
	c.Assert(os.MkdirAll(filepath.Join(dir, "badphish"), 0755), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "badphish", "index.html"), []byte("<html></html>"), 0644), check.IsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "badphish", "manifest.json"),
		[]byte(`{"domain":"badphish.test","entry_point":"index.html","phishing_path":"nope.html"}`), 0644), check.IsNil)

	ImportWebsites()

	p, err := GetPageByDomain("login.contoso.test")
	c.Assert(err, check.Equals, nil)
	c.Assert(p.SiteName, check.Equals, "contoso")
	c.Assert(p.Name, check.Equals, "Contoso")
	c.Assert(p.PhishingPath, check.Equals, "login.html")
	// The site is served straight from <SitesDataDir>/<site>/content.
	full, ok := PageSitePath(p, "index.html")
	c.Assert(ok, check.Equals, true)
	c.Assert(full, check.Equals, filepath.Join(content, "index.html"))
	// Forms were rewritten in place for credential capture.
	b, err := os.ReadFile(full)
	c.Assert(err, check.Equals, nil)
	c.Assert(strings.Contains(string(b), `action=""`), check.Equals, true)
	// The broken manifest created no page.
	_, err = GetPageByDomain("broken.test")
	c.Assert(err, check.NotNil)
	_, err = GetPageByDomain("badphish.test")
	c.Assert(err, check.NotNil)

	// Re-running is idempotent: still exactly one page for the domain.
	ImportWebsites()
	var count int
	c.Assert(db.Model(&Page{}).Where("domain = ?", "login.contoso.test").Count(&count).Error, check.Equals, nil)
	c.Assert(count, check.Equals, 1)
}
