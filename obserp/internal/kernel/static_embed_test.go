package kernel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var cspNoncePattern = regexp.MustCompile(`'nonce-([^']+)'`)

func TestStaticSPAHandlerSecurityCachingAndRouting(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html><head><link rel="stylesheet" crossorigin href="/assets/app-123.css"></head><body><div id="root"></div><script type="module" crossorigin src="/assets/main-123.js"></script></body></html>`),
		},
		"assets/main-123.js": &fstest.MapFile{
			Data: []byte(`console.log("cream-ledger");`),
		},
		"assets/app-123.css": &fstest.MapFile{
			Data: []byte(`body { background: #f4efe4; }`),
		},
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "legacy:"+r.URL.Path)
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	srv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1", "localhost"},
		Upstream:     upstreamURL,
		NativePrefixes: map[string]http.Handler{
			"/api/v2/finance/": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"module":"finance"}`)
			}),
			"/api/v2/": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"module":"generic"}`)
			}),
		},
		StaticSPA: NewSPAHandlerFromFS(fsys),
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	// 1. Root & deep client routes return 200 HTML with no-store & distinct per-request CSP nonces.
	nonces := make([]string, 0, 2)
	for _, route := range []string{"/", "/clients", "/finance", "/company-world"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+route, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d, want 200", route, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET %s Cache-Control=%q, want no-store", route, cc)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "unsafe-inline") {
			t.Fatalf("CSP must not allow unsafe-eval/unsafe-inline: %q", csp)
		}
		m := cspNoncePattern.FindStringSubmatch(csp)
		if len(m) != 2 || m[1] == "" {
			t.Fatalf("CSP missing nonce: %q", csp)
		}
		nonce := m[1]
		body := rec.Body.String()
		if !strings.Contains(body, `<script nonce="`+nonce+`" type="module"`) {
			t.Fatalf("script tag missing matching nonce %q in %s", nonce, body)
		}
		if !strings.Contains(body, `<link rel="stylesheet" nonce="`+nonce+`" crossorigin`) {
			t.Fatalf("stylesheet link missing matching nonce %q in %s", nonce, body)
		}
		nonces = append(nonces, nonce)
	}
	if nonces[0] == nonces[1] {
		t.Fatalf("expected unique CSP nonces across requests, both were %q", nonces[0])
	}

	// 2. Immutable asset caching + Content-Type.
	for _, asset := range []struct {
		path string
		ct   string
	}{
		{"/assets/main-123.js", "application/javascript"},
		{"/assets/app-123.css", "text/css"},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+asset.path, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d, want 200", asset.path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Fatalf("GET %s Cache-Control=%q", asset.path, cc)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, asset.ct) {
			t.Fatalf("GET %s Content-Type=%q, want substring %q", asset.path, ct, asset.ct)
		}
	}

	// 3. Missing asset returns 404 (not index.html) and path traversal is refused.
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/assets/missing.js", http.StatusNotFound},
		{"/favicon.ico", http.StatusNotFound},
		{"/../etc/passwd", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+tc.path, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("GET %s returned %d, want %d", tc.path, rec.Code, tc.want)
		}
	}

	// 4. NativePrefixes longest-match precedence & strangler /api/* fallback.
	reqFin := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/v2/finance/overview", nil)
	recFin := httptest.NewRecorder()
	srv.ServeHTTP(recFin, reqFin)
	if recFin.Code != http.StatusOK || !strings.Contains(recFin.Body.String(), `"finance"`) {
		t.Fatalf("expected longest prefix /api/v2/finance/, got code=%d body=%q", recFin.Code, recFin.Body.String())
	}

	reqLegacy := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/legacy/ping", nil)
	recLegacy := httptest.NewRecorder()
	srv.ServeHTTP(recLegacy, reqLegacy)
	if recLegacy.Code != http.StatusOK || recLegacy.Body.String() != "legacy:/api/legacy/ping" {
		t.Fatalf("expected strangler upstream fallback for /api/legacy/ping, got code=%d body=%q", recLegacy.Code, recLegacy.Body.String())
	}

	// 5. Embedded UIDist handler compiles and serves valid HTML.
	embedded := NewEmbeddedSPAHandler()
	reqEmb := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/", nil)
	recEmb := httptest.NewRecorder()
	embedded.ServeHTTP(recEmb, reqEmb)
	if recEmb.Code != http.StatusOK || !strings.Contains(strings.ToLower(recEmb.Body.String()), "<!doctype html>") {
		t.Fatalf("embedded SPA handler failed: code=%d", recEmb.Code)
	}
}

func TestNewServerRejectsInvalidNativePrefix(t *testing.T) {
	if _, err := NewServer(Config{
		NativePrefixes: map[string]http.Handler{
			"/no-trailing-slash": http.NotFoundHandler(),
		},
	}); err == nil {
		t.Fatal("expected error for prefix without trailing slash")
	}
}

func TestServerFetchSiteNavigationAndCSRFGuards(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte(`<!doctype html><html><body></body></html>`)},
		"assets/app.js": &fstest.MapFile{Data: []byte(`console.log("ok");`)},
	}
	srv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1"},
		StaticSPA:    NewSPAHandlerFromFS(fsys),
		NativePrefixes: map[string]http.Handler{
			"/api/v2/": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Browser top-level navigation (Sec-Fetch-Site: none, Sec-Fetch-Mode: navigate) succeeds.
	navReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/clients", nil)
	navReq.Header.Set("Sec-Fetch-Site", "none")
	navReq.Header.Set("Sec-Fetch-Mode", "navigate")
	navRec := httptest.NewRecorder()
	srv.ServeHTTP(navRec, navReq)
	if navRec.Code != http.StatusOK {
		t.Fatalf("browser top-level navigation got %d, want 200", navRec.Code)
	}

	// Wails splash (wails://wails/) and OIDC redirects navigate with Sec-Fetch-Site: cross-site/same-site,
	// Sec-Fetch-Mode: navigate, Sec-Fetch-Dest: document to the static SPA entrypoint -> 200 OK.
	for _, tc := range []struct {
		target string
		site   string
	}{
		{"/", "cross-site"},
		{"/dashboard?code=oidc-code", "cross-site"},
		{"/clients", "same-site"},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+tc.target, nil)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "document")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s (%s document navigate) got %d, want 200", tc.target, tc.site, rec.Code)
		}
	}

	// Cross-site GET without document destination, Sec-Fetch-Site: none on /api/v2/, iframes,
	// cross-site static assets, explicit evil Origin, or POST must fail closed (403).
	for _, tc := range []struct {
		method string
		path   string
		site   string
		mode   string
		dest   string
		origin string
	}{
		{http.MethodGet, "/clients", "cross-site", "navigate", "", ""},
		{http.MethodGet, "/api/v2/finance/invoices", "none", "navigate", "", ""},
		{http.MethodPost, "/api/v2/commercial/clients", "none", "cors", "", ""},
		{http.MethodGet, "/", "cross-site", "navigate", "iframe", ""},
		{http.MethodGet, "/assets/app.js", "cross-site", "navigate", "document", ""},
		{http.MethodGet, "/api/v2/finance/invoices", "cross-site", "navigate", "document", ""},
		{http.MethodGet, "/", "cross-site", "navigate", "document", "https://evil.test"},
		{http.MethodPost, "/", "cross-site", "navigate", "document", ""},
	} {
		req := httptest.NewRequest(tc.method, "http://127.0.0.1:3100"+tc.path, nil)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		req.Header.Set("Sec-Fetch-Mode", tc.mode)
		if tc.dest != "" {
			req.Header.Set("Sec-Fetch-Dest", tc.dest)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s (%s/%s/%s origin=%s) got %d, want 403", tc.method, tc.path, tc.site, tc.mode, tc.dest, tc.origin, rec.Code)
		}
	}

	// Proxy-only Server (StaticSPA: nil) must refuse cross-site top-level document navigation -> 403.
	proxyOnlySrv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	proxyNavReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/", nil)
	proxyNavReq.Header.Set("Sec-Fetch-Site", "cross-site")
	proxyNavReq.Header.Set("Sec-Fetch-Mode", "navigate")
	proxyNavReq.Header.Set("Sec-Fetch-Dest", "document")
	proxyNavRec := httptest.NewRecorder()
	proxyOnlySrv.ServeHTTP(proxyNavRec, proxyNavReq)
	if proxyNavRec.Code != http.StatusForbidden {
		t.Fatalf("proxy-only cross-site document nav got %d, want 403", proxyNavRec.Code)
	}
}

func TestStaticSPAGzipCachingAndVary(t *testing.T) {
	jsPayload := []byte(strings.Repeat(`export function ledgerRow(i){return "obserp-cream-ledger-"+i;}`+"\n", 80))
	cssPayload := []byte(strings.Repeat(`.cream-ledger-card{background:#f4efe4;color:#1c1917;padding:12px;}`+"\n", 60))
	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat(`<rect width="10" height="10"/>`, 40) + `</svg>`)
	pngPayload := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("A", 128))

	fsys := fstest.MapFS{
		"index.html":         &fstest.MapFile{Data: []byte(`<!doctype html><html><body></body></html>`)},
		"assets/main-abc.js": &fstest.MapFile{Data: jsPayload},
		"assets/app-abc.css": &fstest.MapFile{Data: cssPayload},
		"logo.svg":           &fstest.MapFile{Data: svgPayload},
		"assets/pic.png":     &fstest.MapFile{Data: pngPayload},
	}
	handler := NewSPAHandlerFromFS(fsys)

	// 1. Compressible assets (.js, .css, .svg) return gzipped bytes + Vary when client accepts gzip,
	//    and serve cached identical bytes on subsequent hits.
	for _, tc := range []struct {
		path string
		want []byte
	}{
		{"/assets/main-abc.js", jsPayload},
		{"/assets/app-abc.css", cssPayload},
		{"/logo.svg", svgPayload},
	} {
		for hit := 1; hit <= 2; hit++ {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+tc.path, nil)
			req.Header.Set("Accept-Encoding", "br, gzip;q=0.9")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s hit %d status=%d, want 200", tc.path, hit, rec.Code)
			}
			if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
				t.Fatalf("%s hit %d Content-Encoding=%q, want gzip", tc.path, hit, got)
			}
			if vary := rec.Header().Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
				t.Fatalf("%s hit %d Vary=%q, want Accept-Encoding", tc.path, hit, vary)
			}
			if rec.Body.Len() >= len(tc.want) {
				t.Fatalf("%s hit %d expected compressed size < %d, got %d", tc.path, hit, len(tc.want), rec.Body.Len())
			}
			zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
			if err != nil {
				t.Fatalf("%s hit %d gzip.NewReader: %v", tc.path, hit, err)
			}
			plain, err := io.ReadAll(zr)
			_ = zr.Close()
			if err != nil || !bytes.Equal(plain, tc.want) {
				t.Fatalf("%s hit %d decompressed mismatch: err=%v len=%d want=%d", tc.path, hit, err, len(plain), len(tc.want))
			}
		}

		// HEAD with Accept-Encoding: gzip reports Content-Encoding: gzip and empty body.
		headReq := httptest.NewRequest(http.MethodHead, "http://127.0.0.1:3100"+tc.path, nil)
		headReq.Header.Set("Accept-Encoding", "gzip")
		headRec := httptest.NewRecorder()
		handler.ServeHTTP(headRec, headReq)
		if headRec.Code != http.StatusOK || headRec.Header().Get("Content-Encoding") != "gzip" || headRec.Body.Len() != 0 {
			t.Fatalf("HEAD %s: code=%d ce=%q bodyLen=%d", tc.path, headRec.Code, headRec.Header().Get("Content-Encoding"), headRec.Body.Len())
		}

		// Without Accept-Encoding (or gzip;q=0) serves uncompressed bytes identically.
		for _, ae := range []string{"", "gzip;q=0"} {
			rawReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+tc.path, nil)
			if ae != "" {
				rawReq.Header.Set("Accept-Encoding", ae)
			}
			rawRec := httptest.NewRecorder()
			handler.ServeHTTP(rawRec, rawReq)
			if rawRec.Code != http.StatusOK || rawRec.Header().Get("Content-Encoding") != "" {
				t.Fatalf("%s ae=%q: code=%d ce=%q, want uncompressed 200", tc.path, ae, rawRec.Code, rawRec.Header().Get("Content-Encoding"))
			}
			if !bytes.Equal(rawRec.Body.Bytes(), tc.want) {
				t.Fatalf("%s ae=%q: raw body mismatch", tc.path, ae)
			}
			if vary := rawRec.Header().Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
				t.Fatalf("%s ae=%q: Vary=%q, want Accept-Encoding", tc.path, ae, vary)
			}
		}
	}

	// 2. Already-compressed binary asset (.png) is never gzipped.
	pngReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/assets/pic.png", nil)
	pngReq.Header.Set("Accept-Encoding", "gzip")
	pngRec := httptest.NewRecorder()
	handler.ServeHTTP(pngRec, pngReq)
	if pngRec.Code != http.StatusOK || pngRec.Header().Get("Content-Encoding") != "" || !bytes.Equal(pngRec.Body.Bytes(), pngPayload) {
		t.Fatalf("png must remain uncompressed: code=%d ce=%q", pngRec.Code, pngRec.Header().Get("Content-Encoding"))
	}

	// 3. Range request serves uncompressed byte range cleanly.
	rangeReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/assets/main-abc.js", nil)
	rangeReq.Header.Set("Accept-Encoding", "gzip")
	rangeReq.Header.Set("Range", "bytes=0-9")
	rangeRec := httptest.NewRecorder()
	handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent || rangeRec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rangeRec.Body.Bytes(), jsPayload[:10]) {
		t.Fatalf("range request failed: code=%d ce=%q body=%q", rangeRec.Code, rangeRec.Header().Get("Content-Encoding"), rangeRec.Body.String())
	}
}
