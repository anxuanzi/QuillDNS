// Package webassets serves the statically built Vue SPA embedded in the binary.
package webassets

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed dist
var bundle embed.FS

// asset is one embedded file, held ready to serve: the raw bytes, a gzip copy
// when compression pays off, and a content-derived ETag for revalidation.
type asset struct {
	raw         []byte
	gzipped     []byte
	contentType string
	etag        string
}

// contentTypes pins the types the console ships, so responses do not depend
// on the host's MIME database (a minimal container image has none).
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json",
	".txt":   "text/plain; charset=utf-8",
	".woff2": "font/woff2",
	".png":   "image/png",
	".ico":   "image/x-icon",
}

func load(root fs.FS) map[string]asset {
	assets := make(map[string]asset)
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		ext := strings.ToLower(path.Ext(name))
		contentType := contentTypes[ext]
		if contentType == "" {
			contentType = mime.TypeByExtension(ext)
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		sum := sha256.Sum256(raw)
		a := asset{raw: raw, contentType: contentType, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
		// Text compresses to about a third; fonts and images are already packed.
		if strings.HasPrefix(contentType, "text/") || ext == ".svg" || ext == ".json" {
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			if _, err := zw.Write(raw); err == nil && zw.Close() == nil && buf.Len() < len(raw) {
				a.gzipped = buf.Bytes()
			}
		}
		assets[name] = a
		return nil
	})
	if err != nil {
		panic(err)
	}
	return assets
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(coding, "gzip") && strings.TrimSpace(params) != "q=0" {
			return true
		}
	}
	return false
}

// Handler serves the console. Files are answered from memory, compressed when
// the client allows it. Any path that is not a file is a page inside the
// single-page app (/records, /queries?range=7d, /settings/upstreams), so it
// gets the app shell and the client-side router takes it from there; that is
// what makes every page bookmarkable and shareable.
func Handler() http.Handler {
	root, err := fs.Sub(bundle, "dist")
	if err != nil {
		panic(err)
	}
	assets := load(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		a, found := assets[name]
		if !found {
			// A missing file must stay a 404: answering it with HTML would hand
			// a script or stylesheet request a page it cannot parse.
			if strings.Contains(path.Base(name), ".") {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
			if a, found = assets[name]; !found {
				http.NotFound(w, r)
				return
			}
		}
		header := w.Header()
		header.Set("Content-Type", a.contentType)
		header.Set("ETag", a.etag)
		header.Add("Vary", "Accept-Encoding")
		if strings.HasPrefix(name, "assets/") {
			// Bundled assets carry a content hash in their name and never change.
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			header.Set("Cache-Control", "no-cache")
		}
		body := a.raw
		if a.gzipped != nil && acceptsGzip(r) {
			header.Set("Content-Encoding", "gzip")
			body = a.gzipped
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	})
}
