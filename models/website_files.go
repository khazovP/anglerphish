package models

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	// DefaultSitesDataDir is used when config.SitesDataDir is unset.
	DefaultSitesDataDir = "./data"
	// WebsiteContentDirname is the folder that holds an imported site's files.
	websiteContentDirname = "content"
	// MaxWebsiteFiles is the maximum number of files accepted in one upload.
	MaxWebsiteFiles = 1000
	// MaxWebsiteFileSize is the maximum size of a single uploaded file.
	MaxWebsiteFileSize = 50 << 20
	// MaxWebsiteTotalSize is the maximum total size of an upload.
	MaxWebsiteTotalSize = 300 << 20
)

var (
	// ErrUnsafeWebsitePath is returned for absolute, traversal, or drive-letter paths.
	ErrUnsafeWebsitePath = errors.New("unsafe file path in upload")
	// ErrTooManyWebsiteFiles is returned when an upload exceeds MaxWebsiteFiles.
	ErrTooManyWebsiteFiles = errors.New("too many files in upload")
	// ErrWebsiteFileTooLarge is returned when a file exceeds MaxWebsiteFileSize.
	ErrWebsiteFileTooLarge = errors.New("uploaded file is too large")
	// ErrWebsiteTooLarge is returned when an upload exceeds MaxWebsiteTotalSize.
	ErrWebsiteTooLarge = errors.New("upload is too large")
	// ErrEncryptedArchive is returned for encrypted zip entries.
	ErrEncryptedArchive = errors.New("encrypted archives are not supported")
	// ErrSymlinkInArchive is returned for symlink zip entries.
	ErrSymlinkInArchive = errors.New("symlinks are not supported in uploads")
)

// WebsiteInputFile describes one file to write into a site directory.
type WebsiteInputFile struct {
	Name string
	Size int64
	Open func() (io.ReadCloser, error)
}

// SitesDataDir returns the configured directory used to store website files.
func SitesDataDir() string {
	if conf != nil && conf.SitesDataDir != "" {
		return conf.SitesDataDir
	}
	if v := os.Getenv("GOPHISH_SITES_DATA_DIR"); v != "" {
		return v
	}
	return DefaultSitesDataDir
}

// PageSiteDir returns the on-disk directory for an uploaded page's website files.
func PageSiteDir(id int64) string {
	return filepath.Join(SitesDataDir(), fmt.Sprintf("%d", id))
}

// WebsiteRoot returns the directory that holds a page's served website files.
// Uploaded sites live at <SitesDataDir>/<pageId>; manifest-imported sites are
// served in place from <SitesDataDir>/<site_name>/content.
func WebsiteRoot(p Page) string {
	if p.SiteName != "" {
		return filepath.Join(SitesDataDir(), p.SiteName, websiteContentDirname)
	}
	return PageSiteDir(p.Id)
}

// NewWebsiteTempDir creates a fresh temporary directory under SitesDataDir.
func NewWebsiteTempDir() (string, error) {
	root := SitesDataDir()
	if err := os.MkdirAll(root, 0755); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, ".upload-")
}

// ReplaceWebsiteDir atomically replaces the site directory at dest with tmpDir.
func ReplaceWebsiteDir(tmpDir, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	backup := dest + ".bak"
	os.RemoveAll(backup)
	if _, err := os.Stat(dest); err == nil {
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpDir, dest); err != nil {
		os.Rename(backup, dest)
		return err
	}
	os.RemoveAll(backup)
	return nil
}

// safeRelPath cleans a user-supplied relative path and rejects unsafe values.
func safeRelPath(name string) (string, bool) {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" {
		return "", false
	}
	// Reject Windows drive letters and UNC-style absolute paths.
	if len(name) >= 2 && name[1] == ':' {
		return "", false
	}
	clean := path.Clean(name)
	if clean == "." || clean == "" || clean == "/" {
		return "", false
	}
	if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", false
	}
	return clean, true
}

// isJunkWebsiteFile reports whether a path is editor/OS junk.
func isJunkWebsiteFile(name string) bool {
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "__MACOSX/") || strings.Contains(n, "/__MACOSX/") {
		return true
	}
	switch path.Base(n) {
	case ".DS_Store", "Thumbs.db":
		return true
	}
	return false
}

// stripCommonRoot removes a single shared top-level directory from all names.
func stripCommonRoot(names []string) []string {
	if len(names) == 0 {
		return names
	}
	root := ""
	for _, name := range names {
		parts := strings.SplitN(name, "/", 2)
		if len(parts) < 2 {
			return names
		}
		if root == "" {
			root = parts[0]
		} else if parts[0] != root {
			return names
		}
	}
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = strings.SplitN(name, "/", 2)[1]
	}
	return out
}

// WriteWebsiteFiles writes the given files into dest, enforcing path and size limits.
func WriteWebsiteFiles(dest string, files []WebsiteInputFile) ([]string, error) {
	names := make([]string, 0, len(files))
	kept := make([]WebsiteInputFile, 0, len(files))
	for _, f := range files {
		if isJunkWebsiteFile(f.Name) {
			continue
		}
		clean, ok := safeRelPath(f.Name)
		if !ok {
			return nil, ErrUnsafeWebsitePath
		}
		names = append(names, clean)
		f.Name = clean
		kept = append(kept, f)
	}
	if len(kept) > MaxWebsiteFiles {
		return nil, ErrTooManyWebsiteFiles
	}
	names = stripCommonRoot(names)
	if err := os.MkdirAll(dest, 0755); err != nil {
		return nil, err
	}
	var total int64
	for i, f := range kept {
		rel := names[i]
		if f.Size > MaxWebsiteFileSize {
			return nil, ErrWebsiteFileTooLarge
		}
		full, err := safeJoin(dest, rel)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		err = copyWebsiteFile(full, rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		total += info.Size()
		if total > MaxWebsiteTotalSize {
			return nil, ErrWebsiteTooLarge
		}
	}
	return names, nil
}

func copyWebsiteFile(dst string, r io.Reader) error {
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	n, err := io.Copy(out, io.LimitReader(r, MaxWebsiteFileSize+1))
	if err != nil {
		return err
	}
	if n > MaxWebsiteFileSize {
		return ErrWebsiteFileTooLarge
	}
	return nil
}

// safeJoin joins rel under root and verifies the result stays inside root.
func safeJoin(root, rel string) (string, error) {
	root = filepath.Clean(root)
	full := filepath.Join(root, filepath.FromSlash(rel))
	prefix := root + string(os.PathSeparator)
	if !strings.HasPrefix(full, prefix) {
		return "", ErrUnsafeWebsitePath
	}
	return full, nil
}

// ExtractZipTo extracts a zip archive into dest.
func ExtractZipTo(dest, zipPath string) ([]string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	files := make([]WebsiteInputFile, 0, len(zr.File))
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return nil, ErrSymlinkInArchive
		}
		if zf.Flags&0x1 != 0 {
			return nil, ErrEncryptedArchive
		}
		if isJunkWebsiteFile(zf.Name) {
			continue
		}
		f := zf
		files = append(files, WebsiteInputFile{
			Name: f.Name,
			Size: int64(f.UncompressedSize64),
			Open: f.Open,
		})
	}
	return WriteWebsiteFiles(dest, files)
}

// ProcessWebsiteHTMLFiles applies form processing to every HTML file in dir.
func ProcessWebsiteHTMLFiles(dir string, captureCredentials, capturePasswords bool) error {
	return filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".html" && ext != ".htm" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h, err := processPageHTML(string(b), captureCredentials, capturePasswords)
		if err != nil {
			return err
		}
		return os.WriteFile(p, []byte(h), 0644)
	})
}

// WebsiteEntryExists reports whether entry exists as a file under dir.
func WebsiteEntryExists(dir, entry string) bool {
	full, err := safeJoin(dir, entry)
	if err != nil {
		return false
	}
	info, err := os.Stat(full)
	return err == nil && !info.IsDir()
}

// ListWebsiteHTMLFiles returns the relative HTML paths under dir.
func ListWebsiteHTMLFiles(dir string) []string {
	found := []string{}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".html" || ext == ".htm" {
			if rel, err := filepath.Rel(dir, p); err == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return found
}

// WebsiteFiles lists the relative paths stored for a page.
func WebsiteFiles(p Page) ([]string, error) {
	root := WebsiteRoot(p)
	files := []string{}
	err := filepath.Walk(root, func(fp string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, fp)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	return files, err
}

// CleanWebsitePath normalizes a request path into a safe relative file path.
func CleanWebsitePath(rel string) (string, bool) {
	return safeRelPath(rel)
}

// PageSitePath resolves rel to an absolute path inside a page's site directory.
func PageSitePath(p Page, rel string) (string, bool) {
	clean, ok := safeRelPath(rel)
	if !ok {
		return "", false
	}
	full, err := safeJoin(WebsiteRoot(p), clean)
	if err != nil {
		return "", false
	}
	return full, true
}

// CountWebsiteFiles returns the number of files stored for a page.
func CountWebsiteFiles(p Page) int {
	files, err := WebsiteFiles(p)
	if err != nil {
		return 0
	}
	return len(files)
}
