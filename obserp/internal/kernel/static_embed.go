package kernel

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed all:uidist
var embeddedUIDist embed.FS

var staticAssetExtensions = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".map": true,
	".svg": true, ".png": true, ".jpg": true, ".jpeg": true,
	".webp": true, ".ico": true, ".woff": true, ".woff2": true,
	".json": true, ".wasm": true, ".txt": true,
}

var contentTypesByExt = map[string]string{
	".js":    "application/javascript; charset=utf-8",
	".mjs":   "application/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json; charset=utf-8",
	".wasm":  "application/wasm",
	".html":  "text/html; charset=utf-8",
	".woff2": "font/woff2",
	".png":   "image/png",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
}

// NewEmbeddedSPAHandler serves the compiled Vite SPA embedded into obserpd.
func NewEmbeddedSPAHandler() http.Handler {
	sub, err := fs.Sub(embeddedUIDist, "uidist")
	if err != nil {
		return http.NotFoundHandler()
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		// uidist is git-ignored: a Go-only build embeds just the committed placeholder page.
		return &spaHandler{fsys: sub, index: "placeholder.html"}
	}
	return NewSPAHandlerFromFS(sub)
}

// NewSPAHandlerFromFS serves static assets with immutable caching under /assets/
// and falls back to nonce-injected index.html for client-side SPA navigation.
func NewSPAHandlerFromFS(fsys fs.FS) http.Handler {
	if fsys == nil {
		return http.NotFoundHandler()
	}
	return &spaHandler{fsys: fsys, index: "index.html"}
}

var compressibleStaticExtensions = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".svg": true,
}

type cachedStaticAsset struct {
	raw  []byte
	gzip []byte
}

type spaHandler struct {
	fsys  fs.FS
	index string
	mu    sync.RWMutex
	cache map[string]*cachedStaticAsset
}

func (h *spaHandler) loadAsset(rel, ext string) (*cachedStaticAsset, bool) {
	h.mu.RLock()
	asset, ok := h.cache[rel]
	h.mu.RUnlock()
	if ok {
		return asset, true
	}

	info, err := fs.Stat(h.fsys, rel)
	if err != nil || info.IsDir() {
		return nil, false
	}
	data, err := fs.ReadFile(h.fsys, rel)
	if err != nil {
		return nil, false
	}
	entry := &cachedStaticAsset{raw: data}
	if compressibleStaticExtensions[ext] {
		var buf bytes.Buffer
		if zw, zErr := gzip.NewWriterLevel(&buf, gzip.DefaultCompression); zErr == nil {
			if _, wErr := zw.Write(data); wErr == nil && zw.Close() == nil {
				entry.gzip = buf.Bytes()
			}
		}
	}

	h.mu.Lock()
	if h.cache == nil {
		h.cache = make(map[string]*cachedStaticAsset)
	}
	if existing, exists := h.cache[rel]; exists {
		h.mu.Unlock()
		return existing, true
	}
	h.cache[rel] = entry
	h.mu.Unlock()
	return entry, true
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rawPath := r.URL.Path
	if strings.Contains(rawPath, "..") || strings.ContainsRune(rawPath, '\\') || strings.IndexByte(rawPath, 0) >= 0 {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}

	rel := strings.TrimPrefix(path.Clean("/"+rawPath), "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}

	if rel != "index.html" {
		ext := strings.ToLower(path.Ext(rel))
		if asset, ok := h.loadAsset(rel, ext); ok {
			if ct, ok := contentTypesByExt[ext]; ok {
				w.Header().Set("Content-Type", ct)
			} else if guessed := mime.TypeByExtension(ext); guessed != "" {
				w.Header().Set("Content-Type", guessed)
			}
			if strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if compressibleStaticExtensions[ext] {
				addVaryAcceptEncoding(w.Header())
				if len(asset.gzip) > 0 && acceptsGzip(r) && r.Header.Get("Range") == "" {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Length", strconv.Itoa(len(asset.gzip)))
					w.WriteHeader(http.StatusOK)
					if r.Method == http.MethodGet {
						_, _ = w.Write(asset.gzip)
					}
					return
				}
			}
			http.ServeContent(w, r, path.Base(rel), time.Time{}, bytes.NewReader(asset.raw))
			return
		}
		if isStaticAssetRequest(rel) {
			http.NotFound(w, r)
			return
		}
	}

	indexBytes, err := fs.ReadFile(h.fsys, h.index)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	nonce := sanitizeDirectiveToken(CSPNonce(r.Context()))
	rendered := injectCSPNonce(string(indexBytes), nonce)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Accept-Encoding")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(rendered))
	}
}

func isStaticAssetRequest(rel string) bool {
	if rel == "assets" || strings.HasPrefix(rel, "assets/") {
		return true
	}
	return staticAssetExtensions[strings.ToLower(path.Ext(rel))]
}

func injectCSPNonce(htmlText, nonce string) string {
	if nonce == "" {
		return strings.ReplaceAll(htmlText, "{{CSP_NONCE}}", "")
	}
	out := strings.ReplaceAll(htmlText, "{{CSP_NONCE}}", nonce)
	attr := ` nonce="` + nonce + `"`
	out = strings.ReplaceAll(out, "<script ", "<script"+attr+" ")
	out = strings.ReplaceAll(out, `<link rel="stylesheet"`, `<link rel="stylesheet"`+attr)
	return out
}
