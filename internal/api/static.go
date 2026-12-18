package api

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/achedon12/croncrow/internal/version"
)

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

const placeholderPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Croncrow</title>
<style>body{font:16px/1.5 system-ui,sans-serif;background:#0f1115;color:#e6e6e6;display:grid;place-items:center;min-height:100vh;margin:0}
main{max-width:32rem;padding:2rem}code{background:#1c1f26;padding:.1rem .35rem;border-radius:.25rem}h1{color:#f59e0b}</style></head>
<body><main><h1>Croncrow</h1><p>The server is running, but this build does not include the web UI.</p>
<p>Build it with <code>make ui</code> (or <code>npm ci &amp;&amp; npm run build</code> in <code>web/</code>) and rebuild the server.
The API is available under <code>/api</code>.</p></main></body></html>
`

// static serves the single-page UI: existing files as is, anything else
// (client-side routes) as index.html.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if s.UI == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(placeholderPage))
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" {
		if info, err := fs.Stat(s.UI, name); err == nil && !info.IsDir() {
			switch {
			case strings.HasPrefix(name, "assets/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			case name == "sw.js":
				// The browser checks for a new service worker on every
				// visit; the scope is the whole app.
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case name == "manifest.webmanifest":
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			http.ServeFileFS(w, r, s.UI, name)
			return
		}
		// Missing static assets are real 404s, not the app.
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" && path.Ext(name) != ".html" {
			http.NotFound(w, r)
			return
		}
	}
	index, err := fs.ReadFile(s.UI, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(index)
}

// installScript serves the agent installer with this server's version
// and download location filled in.
func (s *Server) installScript(w http.ResponseWriter, r *http.Request) {
	s.serveInstaller(w, s.InstallScript, "text/x-shellscript; charset=utf-8")
}

// installScriptWindows serves the Windows installer the same way.
func (s *Server) installScriptWindows(w http.ResponseWriter, r *http.Request) {
	s.serveInstaller(w, s.InstallScriptWindows, "text/plain; charset=utf-8")
}

func (s *Server) serveInstaller(w http.ResponseWriter, script []byte, contentType string) {
	// Only release versions exist on the download site; development
	// builds install the latest release.
	v := strings.TrimPrefix(version.Version, "v")
	if !releaseVersion.MatchString(v) {
		v = "latest"
	}
	body := bytes.ReplaceAll(script, []byte("__CRONCROW_VERSION__"), []byte(v))
	body = bytes.ReplaceAll(body, []byte("__CRONCROW_DOWNLOAD_URL__"), []byte(s.Config.AgentDownloadURL))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(body)
}
