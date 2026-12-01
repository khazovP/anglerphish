package models

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	log "github.com/gophish/gophish/logger"
)

// Page contains the fields used for a Page model
type Page struct {
	Id                 int64     `json:"id" gorm:"column:id; primary_key:yes"`
	UserId             int64     `json:"-" gorm:"column:user_id"`
	Name               string    `json:"name"`
	HTML               string    `json:"html" gorm:"column:html"`
	CaptureCredentials bool      `json:"capture_credentials" gorm:"column:capture_credentials"`
	CapturePasswords   bool      `json:"capture_passwords" gorm:"column:capture_passwords"`
	RedirectURL        string    `json:"redirect_url" gorm:"column:redirect_url"`
	ModifiedDate       time.Time `json:"modified_date"`
	// MFA Configuration
	EnableMFA       bool   `json:"enable_mfa" gorm:"column:enable_mfa;default:false"`
	MFASMSProfileId int64  `json:"mfa_sms_profile_id" gorm:"column:mfa_sms_profile_id;default:0"`
	MFAFrom         string `json:"mfa_from" gorm:"column:mfa_from"`
	MFAMessage      string `json:"mfa_message" gorm:"column:mfa_message"`
	MFACodeLength   int    `json:"mfa_code_length" gorm:"column:mfa_code_length;default:6"`
	MFACodeType     string `json:"mfa_code_type" gorm:"column:mfa_code_type;default:'numeric'"`
	MFAInjectPage   bool   `json:"mfa_inject_page" gorm:"column:mfa_inject_page;default:true"`
	MFAPageHTML     string `json:"mfa_page_html" gorm:"column:mfa_page_html;type:text"`
	// Website hosting
	IsWebsite  bool   `json:"is_website" gorm:"column:is_website;default:false"`
	Domain     string `json:"domain" gorm:"column:domain"`
	EntryPoint string `json:"entry_point" gorm:"column:entry_point;default:'index.html'"`
	// PhishingPath is the only path that records a click and gets template
	// substitution. Empty falls back to EntryPoint (legacy behavior).
	PhishingPath string `json:"phishing_path" gorm:"column:phishing_path"`
	SiteName     string `json:"site_name" gorm:"column:site_name"`
	FileCount    int    `json:"file_count" gorm:"-"`
}

// ErrPageNameNotSpecified is thrown if the name of the landing page is blank.
var ErrPageNameNotSpecified = errors.New("Page Name not specified")

// ErrRedirectUrlNotSpecified is thrown if the name of the landing page is blank.
// var ErrRedirectUrlNotSpecified = errors.New("Redirect URL not specified")

// processPageHTML parses the page HTML on save to handle the
// capturing (or lack thereof!) of credentials and passwords.
func processPageHTML(html string, captureCredentials, capturePasswords bool) (string, error) {
	d, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return html, err
	}
	forms := d.Find("form")
	forms.Each(func(i int, f *goquery.Selection) {
		// We always want the submitted events to be
		// sent to our server
		f.SetAttr("action", "")
		if captureCredentials {
			// If we don't want to capture passwords,
			// find all the password fields and remove the "name" attribute.
			if !capturePasswords {
				inputs := f.Find("input")
				inputs.Each(func(j int, input *goquery.Selection) {
					if t, _ := input.Attr("type"); strings.EqualFold(t, "password") {
						input.RemoveAttr("name")
					}
				})
			} else {
				// If the user chooses to re-enable the capture passwords setting,
				// we need to re-add the name attribute
				inputs := f.Find("input")
				inputs.Each(func(j int, input *goquery.Selection) {
					if t, _ := input.Attr("type"); strings.EqualFold(t, "password") {
						input.SetAttr("name", "password")
					}
				})
			}
		} else {
			// Otherwise, remove the name from all
			// inputs.
			inputFields := f.Find("input")
			inputFields.Each(func(j int, input *goquery.Selection) {
				input.RemoveAttr("name")
			})
		}
	})
	return d.Html()
}

// parseHTML applies processPageHTML to the page's own HTML.
func (p *Page) parseHTML() error {
	html, err := processPageHTML(p.HTML, p.CaptureCredentials, p.CapturePasswords)
	if err != nil {
		return err
	}
	p.HTML = html
	return nil
}

// Validate ensures that a page contains the appropriate details
func (p *Page) Validate() error {
	if p.Name == "" {
		return ErrPageNameNotSpecified
	}
	// if p.RedirectURL == "" {
	// 	return ErrRedirectUrlNotSpecified
	// }
	// If the user specifies to capture passwords,
	// we automatically capture credentials
	if p.CapturePasswords && !p.CaptureCredentials {
		p.CaptureCredentials = true
	}
	if p.IsWebsite {
		p.Domain = NormalizeDomain(p.Domain)
		if err := validateDomain(p.Domain); err != nil {
			return err
		}
		p.EntryPoint = NormalizeEntryPoint(p.EntryPoint)
		if err := validateEntryPoint(p.EntryPoint); err != nil {
			return err
		}
		p.PhishingPath = NormalizePhishingPath(p.PhishingPath)
		if err := validatePhishingPath(p.PhishingPath); err != nil {
			return err
		}
		return nil
	}
	if err := ValidateTemplate(p.HTML); err != nil {
		return err
	}
	if err := ValidateTemplate(p.RedirectURL); err != nil {
		return err
	}
	return p.parseHTML()
}

// GetPages returns the pages owned by the given user.
func GetPages(uid int64) ([]Page, error) {
	ps := []Page{}
	err := db.Where("user_id=?", uid).Find(&ps).Error
	if err != nil {
		log.Error(err)
		return ps, err
	}
	return ps, err
}

// GetPage returns the page, if it exists, specified by the given id and user_id.
func GetPage(id int64, uid int64) (Page, error) {
	p := Page{}
	err := db.Where("user_id=? and id=?", uid, id).Find(&p).Error
	if err != nil {
		log.Error(err)
	}
	return p, err
}

// GetPageByName returns the page, if it exists, specified by the given name and user_id.
func GetPageByName(n string, uid int64) (Page, error) {
	p := Page{}
	err := db.Where("user_id=? and name=?", uid, n).Find(&p).Error
	if err != nil {
		log.Error(err)
	}
	return p, err
}

// PostPage creates a new page in the database.
func PostPage(p *Page) error {
	err := p.Validate()
	if err != nil {
		log.Error(err)
		return err
	}
	if p.IsWebsite {
		if err = domainAvailable(p.Domain, 0); err != nil {
			return err
		}
	}
	// Insert into the DB
	err = db.Save(p).Error
	if err != nil {
		log.Error(err)
	}
	return err
}

// PutPage edits an existing Page in the database.
// Per the PUT Method RFC, it presumes all data for a page is provided.
func PutPage(p *Page) error {
	err := p.Validate()
	if err != nil {
		return err
	}
	if p.IsWebsite {
		if err = domainAvailable(p.Domain, p.Id); err != nil {
			return err
		}
	}
	err = db.Where("id=?", p.Id).Save(p).Error
	if err != nil {
		log.Error(err)
	}
	return err
}

// DeletePage deletes an existing page in the database.
// An error is returned if a page with the given user id and page id is not found.
func DeletePage(id int64, uid int64) error {
	err := db.Where("user_id=?", uid).Delete(Page{Id: id}).Error
	if err != nil {
		log.Error(err)
		return err
	}
	if err := os.RemoveAll(PageSiteDir(id)); err != nil {
		log.Error(err)
	}
	return nil
}

// DeletePages deletes multiple pages in the database.
// It verifies that each page belongs to the specified user before deletion.
func DeletePages(ids []int64, uid int64) error {
	// Start a transaction
	tx := db.Begin()
	if tx.Error != nil {
		return tx.Error
	}

	for _, id := range ids {
		// Verify the page belongs to this user
		p := Page{}
		err := tx.Where("user_id=? and id=?", uid, id).First(&p).Error
		if err != nil {
			tx.Rollback()
			log.Error(err)
			return err
		}

		// Delete the page
		err = tx.Where("user_id=?", uid).Delete(Page{Id: id}).Error
		if err != nil {
			tx.Rollback()
			log.Error(err)
			return err
		}
		if err := os.RemoveAll(PageSiteDir(id)); err != nil {
			log.Error(err)
		}
	}

	return tx.Commit().Error
}
