package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ctx "github.com/gophish/gophish/context"
	"github.com/gophish/gophish/models"
)

func zipSite(t *testing.T, files map[string]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// multipartSite builds a multipart body for a website upload. If zipData is
// non-nil it is sent as the "file" part, otherwise folderFiles are sent as
// "files[]" parts.
func multipartSite(t *testing.T, fields map[string]string, zipData []byte, folderFiles map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	body := new(bytes.Buffer)
	mw := multipart.NewWriter(body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if zipData != nil {
		fw, err := mw.CreateFormFile("file", "site.zip")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(zipData)
	} else {
		for name, content := range folderFiles {
			fw, err := mw.CreateFormFile("files[]", name)
			if err != nil {
				t.Fatal(err)
			}
			fw.Write([]byte(content))
		}
	}
	mw.Close()
	return body, mw.FormDataContentType()
}

func postWebsiteUpload(t *testing.T, tc *testContext, path string, fields map[string]string, zipData []byte, folder map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body, ct := multipartSite(t, fields, zipData, folder)
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", ct)
	req = ctx.Set(req, "user_id", tc.admin.Id)
	rr := httptest.NewRecorder()
	if strings.HasSuffix(path, "/upload") && path != "/api/pages/upload" {
		tc.apiServer.UploadWebsiteFiles(rr, req)
	} else {
		tc.apiServer.UploadWebsite(rr, req)
	}
	return rr
}

func decodePage(t *testing.T, rr *httptest.ResponseRecorder) models.Page {
	t.Helper()
	p := models.Page{}
	if err := json.NewDecoder(rr.Body).Decode(&p); err != nil {
		t.Fatalf("decoding page: %v", err)
	}
	return p
}

func TestUploadWebsiteZip(t *testing.T) {
	tc := setupTest(t)
	os.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())
	defer os.Unsetenv("GOPHISH_SITES_DATA_DIR")

	html := `<html><body><form action="login.php" method="post"><input name="user"><input type="password" name="pass"></form></body></html>`
	zipData := zipSite(t, map[string]string{"index.html": html})
	rr := postWebsiteUpload(t, tc, "/api/pages/upload", map[string]string{
		"name": "Site", "domain": "site.test", "entry_point": "index.html",
		"capture_credentials": "true", "capture_passwords": "true",
	}, zipData, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	p := decodePage(t, rr)
	if !p.IsWebsite || p.Id == 0 {
		t.Fatalf("unexpected page: %+v", p)
	}
	b, err := os.ReadFile(filepath.Join(models.PageSiteDir(p.Id), "index.html"))
	if err != nil {
		t.Fatalf("reading stored index.html: %v", err)
	}
	if !strings.Contains(string(b), `action=""`) {
		t.Fatalf("form action was not rewritten: %s", string(b))
	}
}

func TestUploadWebsiteFolder(t *testing.T) {
	tc := setupTest(t)
	os.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())
	defer os.Unsetenv("GOPHISH_SITES_DATA_DIR")

	folder := map[string]string{
		"mysite/index.html":     "<html><body>hi</body></html>",
		"mysite/assets/app.css": "body{}",
	}
	rr := postWebsiteUpload(t, tc, "/api/pages/upload", map[string]string{
		"name": "Folder Site", "domain": "folder.test",
	}, nil, folder)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	p := decodePage(t, rr)
	if !models.WebsiteEntryExists(models.PageSiteDir(p.Id), "index.html") {
		t.Fatalf("common root was not stripped")
	}
}

func TestUploadWebsiteMissingEntry(t *testing.T) {
	tc := setupTest(t)
	os.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())
	defer os.Unsetenv("GOPHISH_SITES_DATA_DIR")

	zipData := zipSite(t, map[string]string{"other.html": "<html></html>"})
	rr := postWebsiteUpload(t, tc, "/api/pages/upload", map[string]string{
		"name": "Site", "domain": "missing.test",
	}, zipData, nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
	}
}

func TestUploadWebsitePhishingPath(t *testing.T) {
	tc := setupTest(t)
	os.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())
	defer os.Unsetenv("GOPHISH_SITES_DATA_DIR")

	zipData := zipSite(t, map[string]string{
		"index.html":         "<html>home</html>",
		"download/1234.html": "<html>phish</html>",
	})
	rr := postWebsiteUpload(t, tc, "/api/pages/upload", map[string]string{
		"name": "Site", "domain": "phish.test", "entry_point": "index.html",
		"phishing_path": "/download/1234.html",
	}, zipData, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if p := decodePage(t, rr); p.PhishingPath != "download/1234.html" {
		t.Fatalf("phishing path = %q", p.PhishingPath)
	}

	// A phishing path that does not exist in the upload is rejected.
	rr = postWebsiteUpload(t, tc, "/api/pages/upload", map[string]string{
		"name": "Site2", "domain": "phish2.test", "entry_point": "index.html",
		"phishing_path": "missing.html",
	}, zipData, nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
	}
}

func TestUploadWebsiteDuplicateDomain(t *testing.T) {
	tc := setupTest(t)
	os.Setenv("GOPHISH_SITES_DATA_DIR", t.TempDir())
	defer os.Unsetenv("GOPHISH_SITES_DATA_DIR")

	zipData := zipSite(t, map[string]string{"index.html": "<html></html>"})
	fields := map[string]string{"name": "One", "domain": "dupe.test"}
	if rr := postWebsiteUpload(t, tc, "/api/pages/upload", fields, zipData, nil); rr.Code != http.StatusCreated {
		t.Fatalf("first upload status = %d; body = %s", rr.Code, rr.Body.String())
	}
	fields["name"] = "Two"
	rr := postWebsiteUpload(t, tc, "/api/pages/upload", fields, zipData, nil)
	if rr.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rr.Code, rr.Body.String())
	}
}
