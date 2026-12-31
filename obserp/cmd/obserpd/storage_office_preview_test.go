package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestOfficePreviewPrivacy(t *testing.T) {
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	rt := &daemonRuntime{now: time.Now, casRoot: t.TempDir(), memERP: newBlankMemoryERPStore(nil, "")}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
	png, err := base64.StdEncoding.DecodeString(stripBase64DataURL(makeValidPNGDataURL(32, 32)))
	if err != nil {
		t.Fatal(err)
	}
	ct, err := base64.StdEncoding.DecodeString(stripBase64DataURL(grayPNG(256, ctSlice)))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	rt.photoReviewer = func(ctx context.Context, a erpwire.Actor, b []byte, held bool) (photoReview, error) {
		calls++
		if a.UserID() != actor.UserID() || a.OrgID() != actor.OrgID() {
			t.Fatal("incorrect review actor")
		}
		return fixturePhotoReview(ctx, a, b, held)
	}
	type part struct {
		name string
		data []byte
	}
	safe := part{"word/media/first.png", png}
	for _, tc := range []struct {
		label         string
		extra         part
		status, reads int
	}{
		{"two figures", part{"word/media/second.png", png}, 200, 2},
		{"private second figure", part{"word/media/second.png", ct}, 422, 2},
		{"private XML", part{"docProps/core.xml", []byte("<title>Patient HN 651187</title>")}, 422, 0},
		{"not a still", part{"word/media/audio.wav", png}, 422, 0},
		{"outside media", part{"word/embeddings/other.png", png}, 422, 0},
		{"duplicate", safe, 422, 0},
		{"macro", part{"word/vbaProject.bin", png}, 422, 0},
		{"too many", part{}, 422, 0},
		{"scanner down", part{}, 503, 0},
		{"scanner detection", part{}, 422, 0},
		{"reader down", part{}, 503, 1},
	} {
		t.Run(tc.label, func(t *testing.T) {
			calls = 0
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			add := func(p part) {
				w, err := z.Create(p.name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write(p.data); err != nil {
					t.Fatal(err)
				}
			}
			add(part{"[Content_Types].xml", []byte("<Types/>")})
			add(part{"word/document.xml", []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Paper 245.00</w:t></w:r></w:p></w:body></w:document>`)})
			add(safe)
			if tc.extra.name != "" {
				add(tc.extra)
			}
			switch tc.label {
			case "too many":
				for i := range 8 {
					add(part{fmt.Sprintf("word/media/%d.png", i), png})
				}
			case "scanner down", "scanner detection":
				if runtime.GOOS == "windows" {
					t.Skip("POSIX scanner fixture")
				}
				dir := t.TempDir()
				t.Setenv("PATH", dir)
				exit := "2"
				if tc.label == "scanner detection" {
					exit = "1"
				}
				if err := os.WriteFile(filepath.Join(dir, "clamscan"), []byte("#!/bin/sh\n/bin/cat >\"$TRACE\"\nexit "+exit+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("TRACE", filepath.Join(dir, "trace"))
			case "reader down":
				old := rt.photoReviewer
				defer func() { rt.photoReviewer = old }()
				rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
					calls++
					return photoReview{}, errPhotoReviewUnavailable
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			rt.prepareOCRDocument(t.Context(), actor, w, httptest.NewRequest("POST", storageFilesPath, nil), "bill.docx", buf.Bytes())
			if w.Code != tc.status || calls != tc.reads || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d calls=%d", w.Code, calls)
			}
			if tc.status == 200 {
				if string(bytes.TrimSpace(w.Body.Bytes())) != `{"text":"Paper 245.00"}` {
					t.Fatal("expected only business text")
				}
			} else if bytes.Contains(w.Body.Bytes(), []byte("Paper")) || bytes.Contains(w.Body.Bytes(), []byte("651187")) {
				t.Fatal("leaked rejected document")
			}
			if tc.label == "scanner down" || tc.label == "scanner detection" {
				got, err := os.ReadFile(os.Getenv("TRACE"))
				if err != nil || !bytes.Equal(got, buf.Bytes()) {
					t.Fatal("ClamAV did not receive original archive")
				}
			}
			checkNoOCRFiles(t, rt)
		})
	}
}
