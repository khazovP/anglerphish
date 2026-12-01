# Website landing pages

A landing page can host a complete website (a `.zip` archive or a folder) and
serve it at the root of its own domain on the normal phishing listener. Files
are dispatched by the `Host` header, so no URL prefix or asset rewriting is
needed.

## Setup

1. Upload the site from **Landing Pages → Upload Website**. Set the **Domain**
   to the hostname that should serve the site, the **Entry Point** (default
   `index.html`) for the site root, and optionally a **Phishing Path**.
2. Point the domain's DNS at the listener.
3. When creating a campaign that uses the page, set the campaign URL to
   `http(s)://<domain>/<phishing_path>` (or `http(s)://<domain>` when no
   phishing path is set) so tracking links and per-recipient variables resolve
   against the right host.

Files are stored on disk under `sites_data_dir` (default `./data`), one
directory per page. Uploaded sites use a numeric directory (`./data/<pageId>`).

## Importing a site without uploading

Large sites can be dropped into the data directory and imported on startup
instead of being uploaded through the browser. Create one directory per site
under `sites_data_dir` (default `./data`):

```
data/
  contoso/
    manifest.json
    content/
      index.html
      assets/...
```

`manifest.json`:

```json
{
  "name": "Contoso Login",
  "domain": "login.contoso.test",
  "entry_point": "index.html",
  "phishing_path": "download/123456.html",
  "capture_credentials": true,
  "capture_passwords": true,
  "redirect_url": ""
}
```

- `domain` is required and must be unique; the rest is optional
  (`name` defaults to the directory name, `entry_point` to `index.html`).
- `phishing_path`, when set, must exist under `content/`. It is the only path
  that records a click and gets template variables; leave it empty to use the
  entry point.
- `content/` holds the site exactly as it should be served. Its files are served
  in place, so no copy is made and re-imports do not touch them.
- The directory name (here `contoso`) must not be all digits, to avoid clashing
  with uploaded sites.

The import runs on every startup, so the directory is the source of truth: edit
`manifest.json` or `content/` and restart to apply changes. Imported sites are
owned by the admin user, forms in their HTML are processed in place for
credential capture, and a broken manifest is logged and skipped without
stopping the others. Because files are served directly from the directory,
deleting such a page in the UI removes only the database row — delete the
directory to stop serving it.

## Known workaround: saved sites with `?v=` in file names

Some "save page" tools bake cache-busting query strings into the file names
(`bootstrap.bundle.min.js?v=CDOy...`) and reference them percent-encoded
(`...js%3Fv=...`) in the HTML. The browser sends `%3F`, Go decodes it to a
literal `?` in the request path, and the file is found — but `path.Ext` then
sees `.js?v=...`, so `http.ServeFile` cannot infer a MIME type. With
`X-Content-Type-Options: nosniff` the browser refuses to execute the script
(dead dropdowns, blocked assets).

Workaround in `controllers/website.go`:

- `websiteContentType(rel)` strips everything from the first `?` and resolves
  the type with `mime.TypeByExtension`.
- In `serveWebsite`, only when the request path contains `?`, set that
  `Content-Type` before `http.ServeFile` (the `nosniff` header stays).

This is deliberately narrow: files without `?` behave exactly as before.

To reverse it later: delete the `if strings.Contains(clean, "?") { ... }` block
in `serveWebsite` and the `websiteContentType` helper. The cleaner long-term
fix is to re-save the site so asset names have no `?v=` suffix (renaming alone
is not enough when multiple files share a base name with different query
values, and the HTML references would also need decoding).

## Reverse proxy

TLS is terminated by a reverse proxy, which **must forward the original Host
header**. For nginx:

```nginx
proxy_set_header Host $host;
```

Without this, every request looks like the proxy's own hostname and no website
page matches.

## Domains, entry point, and phishing path

- Domains are normalized (lowercased, scheme/port/path/trailing dot stripped)
  and must be unique across all users.
- The **Entry Point** is served at `/` for everyone and is never personalized,
  so the site stays browsable (useful for random visitors).
- The **Phishing Path** is the only path that records a click and gets template
  substitution. It must exist in the site; leave it empty to fall back to the
  entry point.
- Requests for a host that does not match a website page fall through to the
  existing single-HTML landing page behavior.
- Missing files return the configured 404 page.

## Tracking

| Action | Path | Notes |
| --- | --- | --- |
| Open | `/track?rid=X` | Existing tracking pixel |
| Click | `GET /<phishing_path>?rid=X` | Only the phishing path records it |
| Subpage view | `/login.html` | No event; served raw (not personalized) |
| Submit | `POST /<phishing_path>` | Recorded through the identity cookie |
| Report / replied | `/report`, `/replied` | Unchanged |

On the first identified request, the visitor receives an `HttpOnly`,
`SameSite=Lax` `gophish_rid` cookie scoped to that host. Subsequent pages and
form submissions use it to identify the recipient, so links inside the site do
not need `rid` parameters. Template substitution, however, only happens on the
phishing path.

Form `action` attributes are normalized at upload time, so forms on any page
post back to the same URL and are captured. Only HTML files are processed;
CSS and JavaScript are served untouched.

## Docker

`SitesDataDir` must be a persistent volume. If the directory is lost while the
database rows remain, website pages will return 404s until they are re-uploaded.

## Limitations

- TLS certificates per host (SNI) are not handled by Gophish; terminate TLS at
  the proxy.
- MFA simulation is not supported for website landing pages.
- Website page previews in the admin UI are not available.