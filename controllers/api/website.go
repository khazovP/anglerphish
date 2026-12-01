package api

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	ctx "github.com/gophish/gophish/context"
	log "github.com/gophish/gophish/logger"
	"github.com/gophish/gophish/models"
	"github.com/gorilla/mux"
)

const maxWebsiteUploadBytes = 200 << 20

// UploadWebsite creates a website landing page from a zip or folder upload.
func (as *Server) UploadWebsite(w http.ResponseWriter, r *http.Request) {
	as.handleWebsiteUpload(w, r, nil)
}

// UploadWebsiteFiles replaces the files of an existing website landing page.
func (as *Server) UploadWebsiteFiles(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(mux.Vars(r)["id"], 0, 64)
	p, err := models.GetPage(id, ctx.Get(r, "user_id").(int64))
	if err != nil {
		JSONResponse(w, models.Response{Success: false, Message: "Page not found"}, http.StatusNotFound)
		return
	}
	if !p.IsWebsite {
		JSONResponse(w, models.Response{Success: false, Message: "Page is not a website"}, http.StatusBadRequest)
		return
	}
	as.handleWebsiteUpload(w, r, &p)
}

// PageFiles lists the stored files for a website landing page.
func (as *Server) PageFiles(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(mux.Vars(r)["id"], 0, 64)
	p, err := models.GetPage(id, ctx.Get(r, "user_id").(int64))
	if err != nil {
		JSONResponse(w, models.Response{Success: false, Message: "Page not found"}, http.StatusNotFound)
		return
	}
	if !p.IsWebsite {
		JSONResponse(w, models.Response{Success: false, Message: "Page is not a website"}, http.StatusBadRequest)
		return
	}
	files, err := models.WebsiteFiles(p)
	if err != nil {
		log.Error(err)
		files = []string{}
	}
	JSONResponse(w, map[string]interface{}{"files": files}, http.StatusOK)
}

func (as *Server) handleWebsiteUpload(w http.ResponseWriter, r *http.Request, existing *models.Page) {
	if r.Method != "POST" {
		JSONResponse(w, models.Response{Success: false, Message: "Method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	uid := ctx.Get(r, "user_id").(int64)
	r.Body = http.MaxBytesReader(w, r.Body, maxWebsiteUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		JSONResponse(w, models.Response{Success: false, Message: "Invalid upload: " + err.Error()}, http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	name := strings.TrimSpace(r.FormValue("name"))
	domain := r.FormValue("domain")
	entry := models.NormalizeEntryPoint(r.FormValue("entry_point"))
	phishing := models.NormalizePhishingPath(r.FormValue("phishing_path"))
	captureCredentials := formBool(r.FormValue("capture_credentials"))
	capturePasswords := formBool(r.FormValue("capture_passwords"))
	redirectURL := r.FormValue("redirect_url")

	tmpDir, err := models.NewWebsiteTempDir()
	if err != nil {
		log.Error(err)
		JSONResponse(w, models.Response{Success: false, Message: "Unable to create site storage"}, http.StatusInternalServerError)
		return
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(tmpDir)
		}
	}()

	written, err := writeUploadedWebsiteFiles(tmpDir, r)
	if err != nil {
		JSONResponse(w, models.Response{Success: false, Message: err.Error()}, http.StatusBadRequest)
		return
	}
	if len(written) == 0 {
		JSONResponse(w, models.Response{Success: false, Message: "No website files were provided"}, http.StatusBadRequest)
		return
	}
	if !models.WebsiteEntryExists(tmpDir, entry) {
		JSONResponse(w, models.Response{
			Success: false,
			Message: fmt.Sprintf("Entry point %q not found. HTML files found: %s", entry, strings.Join(models.ListWebsiteHTMLFiles(tmpDir), ", ")),
		}, http.StatusBadRequest)
		return
	}
	if phishing != "" && !models.WebsiteEntryExists(tmpDir, phishing) {
		JSONResponse(w, models.Response{
			Success: false,
			Message: fmt.Sprintf("Phishing path %q not found. HTML files found: %s", phishing, strings.Join(models.ListWebsiteHTMLFiles(tmpDir), ", ")),
		}, http.StatusBadRequest)
		return
	}
	if err := models.ProcessWebsiteHTMLFiles(tmpDir, captureCredentials, capturePasswords); err != nil {
		log.Error(err)
		JSONResponse(w, models.Response{Success: false, Message: "Unable to process website HTML"}, http.StatusInternalServerError)
		return
	}

	p := models.Page{}
	status := http.StatusCreated
	if existing != nil {
		p = *existing
		status = http.StatusOK
	}
	p.Name = name
	p.Domain = domain
	p.EntryPoint = entry
	p.PhishingPath = phishing
	p.CaptureCredentials = captureCredentials
	p.CapturePasswords = capturePasswords
	p.RedirectURL = redirectURL
	p.IsWebsite = true
	p.HTML = ""
	p.ModifiedDate = time.Now().UTC()
	p.UserId = uid

	if existing == nil {
		err = models.PostPage(&p)
	} else {
		err = models.PutPage(&p)
	}
	if err != nil {
		status = http.StatusInternalServerError
		msg := err.Error()
		switch {
		case errors.Is(err, models.ErrPageDomainInUse):
			status = http.StatusConflict
		case errors.Is(err, models.ErrPageNameNotSpecified),
			errors.Is(err, models.ErrPageDomainNotSpecified),
			errors.Is(err, models.ErrPageDomainInvalid),
			errors.Is(err, models.ErrPageEntryPointInvalid),
			errors.Is(err, models.ErrPagePhishingPathInvalid):
			status = http.StatusBadRequest
		default:
			log.Error(err)
		}
		JSONResponse(w, models.Response{Success: false, Message: msg}, status)
		return
	}
	if err := models.ReplaceWebsiteDir(tmpDir, models.WebsiteRoot(p)); err != nil {
		log.Error(err)
		if existing == nil {
			models.DeletePage(p.Id, uid)
		}
		JSONResponse(w, models.Response{Success: false, Message: "Unable to store website files"}, http.StatusInternalServerError)
		return
	}
	done = true
	p.FileCount = models.CountWebsiteFiles(p)
	JSONResponse(w, p, status)
}

// writeUploadedWebsiteFiles extracts either a zip archive or a set of folder
// files (files[] parts) into dest.
func writeUploadedWebsiteFiles(dest string, r *http.Request) ([]string, error) {
	zipFiles := r.MultipartForm.File["file"]
	if len(zipFiles) == 0 {
		zipFiles = r.MultipartForm.File["zip"]
	}
	parts := append([]*multipart.FileHeader{}, r.MultipartForm.File["files[]"]...)
	parts = append(parts, r.MultipartForm.File["files"]...)

	if len(zipFiles) > 0 {
		src, err := zipFiles[0].Open()
		if err != nil {
			return nil, err
		}
		defer src.Close()
		tmpZip, err := os.CreateTemp(models.SitesDataDir(), ".upload-*.zip")
		if err != nil {
			return nil, err
		}
		zipPath := tmpZip.Name()
		defer os.Remove(zipPath)
		if _, err := io.Copy(tmpZip, io.LimitReader(src, maxWebsiteUploadBytes+1)); err != nil {
			tmpZip.Close()
			return nil, err
		}
		if err := tmpZip.Close(); err != nil {
			return nil, err
		}
		return models.ExtractZipTo(dest, zipPath)
	}

	if len(parts) > 0 {
		files := make([]models.WebsiteInputFile, 0, len(parts))
		for _, fh := range parts {
			f := fh
			files = append(files, models.WebsiteInputFile{
				Name: f.Filename,
				Size: f.Size,
				Open: func() (io.ReadCloser, error) { return f.Open() },
			})
		}
		return models.WriteWebsiteFiles(dest, files)
	}
	return nil, nil
}

func formBool(v string) bool {
	b, _ := strconv.ParseBool(v)
	return b
}
