package controllers

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophish/gophish/models"
)

func stringReader(s string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(s)), nil
	}
}

func newWebsitePage(t *testing.T, name, domain, body string) models.Page {
	t.Helper()
	p := models.Page{Name: name, IsWebsite: true, Domain: domain, EntryPoint: "index.html", UserId: 1}
	if err := models.PostPage(&p); err != nil {
		t.Fatalf("PostPage(%s): %v", name, err)
	}
	if _, err := models.WriteWebsiteFiles(models.PageSiteDir(p.Id), []models.WebsiteInputFile{
		{Name: "index.html", Open: stringReader(body)},
	}); err != nil {
		t.Fatalf("WriteWebsiteFiles(%s): %v", name, err)
	}
	return p
}

func getHost(t *testing.T, rawurl, host string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawurl, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request to %s as %s: %v", rawurl, host, err)
	}
	return resp
}

func TestWebsiteHostDispatch(t *testing.T) {
	ctx := setupTest(t)
	defer tearDown(t, ctx)
	t.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())

	newWebsitePage(t, "Site A", "sitea.test", "<html>AAA</html>")
	newWebsitePage(t, "Site B", "siteb.test", "<html>BBB</html>")

	resp := getHost(t, ctx.phishServer.URL+"/", "sitea.test")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "<html>AAA</html>" {
		t.Fatalf("sitea served %q", string(body))
	}

	resp = getHost(t, ctx.phishServer.URL+"/", "siteb.test")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "<html>BBB</html>" {
		t.Fatalf("siteb served %q", string(body))
	}

	// An unknown host falls through to the existing behavior.
	resp = getHost(t, ctx.phishServer.URL+"/", "unknown.test")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown host status = %d, want 404", resp.StatusCode)
	}
}

func TestWebsiteSubpageCookie(t *testing.T) {
	ctx := setupTest(t)
	defer tearDown(t, ctx)
	t.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())

	p := models.Page{Name: "Site A", IsWebsite: true, Domain: "sitea.test", EntryPoint: "index.html", UserId: 1, CaptureCredentials: true}
	if err := models.PostPage(&p); err != nil {
		t.Fatalf("PostPage: %v", err)
	}
	if _, err := models.WriteWebsiteFiles(models.PageSiteDir(p.Id), []models.WebsiteInputFile{
		{Name: "index.html", Open: stringReader("entry")},
		{Name: "login.html", Open: stringReader("<html>{{.FirstName}}</html>")},
	}); err != nil {
		t.Fatalf("WriteWebsiteFiles: %v", err)
	}

	campaign := getFirstCampaign(t)
	result := campaign.Results[0]

	// A subpage link carrying the rid sets the identity cookie without
	// recording a click. Only the phishing path is personalized, so the
	// subpage is served raw.
	req, _ := http.NewRequest(http.MethodGet, ctx.phishServer.URL+"/login.html?rid="+result.RId, nil)
	req.Host = "sitea.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "{{.FirstName}}") {
		t.Fatalf("subpage should be served raw: %q", string(body))
	}
	if string(body) != "<html>{{.FirstName}}</html>" {
		t.Fatalf("subpage body = %q", string(body))
	}
	var ridCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "gophish_rid" {
			ridCookie = c
		}
	}
	if ridCookie == nil {
		t.Fatalf("identity cookie was not set")
	}

	// A subsequent form POST with only the cookie is captured.
	form := url.Values{"username": {"victim"}, "password": {"hunter2"}}
	req, _ = http.NewRequest(http.MethodPost, ctx.phishServer.URL+"/login.html", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Host = "sitea.test"
	req.AddCookie(ridCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	updated, err := models.GetCampaign(campaign.Id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Results[0].Status != models.EventDataSubmit {
		t.Fatalf("result status = %q, want %q", updated.Results[0].Status, models.EventDataSubmit)
	}
}
func TestWebsiteStaticFileQuerySuffixMIMEType(t *testing.T) {
	ctx := setupTest(t)
	defer tearDown(t, ctx)
	t.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())

	p := models.Page{Name: "Site A", IsWebsite: true, Domain: "sitea.test", EntryPoint: "index.html", UserId: 1}
	if err := models.PostPage(&p); err != nil {
		t.Fatalf("PostPage: %v", err)
	}
	// The saved site keeps a query string in the file name and references it
	// percent-encoded (%3F) in the HTML.
	if _, err := models.WriteWebsiteFiles(models.PageSiteDir(p.Id), []models.WebsiteInputFile{
		{Name: "index.html", Open: stringReader("<html>hi</html>")},
		{Name: "app.js?v=123", Open: stringReader("window.ok = true;")},
	}); err != nil {
		t.Fatalf("WriteWebsiteFiles: %v", err)
	}

	resp := getHost(t, ctx.phishServer.URL+"/app.js%3Fv=123", "sitea.test")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "javascript") {
		t.Fatalf("Content-Type = %q, want a JavaScript type", ct)
	}
	if string(body) != "window.ok = true;" {
		t.Fatalf("body = %q", string(body))
	}
}

func TestWebsitePhishingPathSeparateFromRoot(t *testing.T) {
	ctx := setupTest(t)
	defer tearDown(t, ctx)
	t.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())

	p := models.Page{Name: "Site A", IsWebsite: true, Domain: "sitea.test", EntryPoint: "index.html", PhishingPath: "download/123456.html", UserId: 1}
	if err := models.PostPage(&p); err != nil {
		t.Fatalf("PostPage: %v", err)
	}
	if _, err := models.WriteWebsiteFiles(models.PageSiteDir(p.Id), []models.WebsiteInputFile{
		{Name: "index.html", Open: stringReader("<html>home {{.FirstName}}</html>")},
		{Name: "download/123456.html", Open: stringReader("<html>phish {{.FirstName}}</html>")},
	}); err != nil {
		t.Fatalf("WriteWebsiteFiles: %v", err)
	}

	campaign := getFirstCampaign(t)
	result := campaign.Results[0]

	// The root serves the entry point raw and records no click.
	resp := getHost(t, ctx.phishServer.URL+"/?rid="+result.RId, "sitea.test")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "<html>home {{.FirstName}}</html>" {
		t.Fatalf("root body = %q", string(body))
	}
	updated, err := models.GetCampaign(campaign.Id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Results[0].Status != models.StatusSending {
		t.Fatalf("root recorded an event: %q", updated.Results[0].Status)
	}

	// The phishing path is personalized and records the click.
	resp = getHost(t, ctx.phishServer.URL+"/download/123456.html?rid="+result.RId, "sitea.test")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "{{.FirstName}}") {
		t.Fatalf("phishing path was not personalized: %q", string(body))
	}
	updated, err = models.GetCampaign(campaign.Id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Results[0].Status != models.EventClicked {
		t.Fatalf("result status = %q, want %q", updated.Results[0].Status, models.EventClicked)
	}
}

func TestWebsiteEntryClickRecorded(t *testing.T) {
	ctx := setupTest(t)
	defer tearDown(t, ctx)
	t.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())

	newWebsitePage(t, "Site A", "sitea.test", "<html>{{.FirstName}}</html>")

	campaign := getFirstCampaign(t)
	result := campaign.Results[0]

	req, err := http.NewRequest(http.MethodGet, ctx.phishServer.URL+"/?rid="+result.RId, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "sitea.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), result.FirstName) {
		t.Fatalf("entry was not personalized: %q", string(body))
	}
	if len(resp.Cookies()) == 0 {
		t.Fatalf("identity cookie was not set")
	}

	updated, err := models.GetCampaign(campaign.Id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Results[0].Status != models.EventClicked {
		t.Fatalf("result status = %q, want %q", updated.Results[0].Status, models.EventClicked)
	}
}
