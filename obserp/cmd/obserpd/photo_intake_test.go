package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/raster"
)

// Test fixtures have no Mac inference process. Production never installs this reader.
func fixturePhotoReview(_ context.Context, _ erpwire.Actor, raw []byte, held bool) (photoReview, error) {
	if held || !raster.Validate(raw).OK {
		return photoReview{}, phiguard.ErrBlocked
	}
	return photoReview{Kind: "document", Text: "Office form checked locally", Summary: "Office form"}, nil
}

func TestLocalPhotoBeforeStore(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	rt.casRoot = t.TempDir()
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	var calls atomic.Int32
	var heldSeen atomic.Bool
	rt.photoReviewer = func(ctx context.Context, a erpwire.Actor, raw []byte, held bool) (photoReview, error) {
		calls.Add(1)
		if a.UserID() == "" || a.OrgID() == "" || !raster.Validate(raw).OK {
			t.Error("unbound or invalid review")
		}
		if held {
			heldSeen.Store(true)
			return photoReview{}, phiguard.ErrBlocked
		}
		return photoReview{}, errPhotoReviewUnavailable
	}
	for _, scope := range []string{"chat", "kb", "prepare_image"} {
		postStorageFile(t, c, ts.URL, owner, scope, scope, "camera.jpg", []byte("not a picture"), 422)
		postStorageFile(t, c, ts.URL, owner, scope, scope, "HN 651187.jpg", makeFaintScanImage(t), 422)
	}
	if calls.Load() != 0 {
		t.Fatal("unverified files reached local reader")
	}
	medical, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(grayPNG(256, ctSlice), "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	postStorageFile(t, c, ts.URL, owner, "chat", "chat", "scan.png", medical, 422)
	if !heldSeen.Load() {
		t.Fatal("the private reader did not receive the held flag")
	}
	for _, scope := range []string{"chat", "kb", "prepare_image"} {
		_, body := postStorageFile(t, c, ts.URL, owner, scope, scope, "camera.jpg", makeFaintScanImage(t), 503)
		if !bytes.Contains(body, []byte("attachment_review_unavailable")) {
			t.Fatal("review outage presented as unsafe content")
		}
	}
	// A rendered PDF page is a raster, even when the source name is a PDF.
	page := base64.StdEncoding.EncodeToString(makeFaintScanImage(t))
	for name, want := range map[string]int{"receipt.PDF": 503, "HN 651187.pdf": 422, "not-a-page.exe": 422} {
		res := doSameOriginReq(t, c, "POST", ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"image_base64": page, "filename": name, "mode": "general", "save_history": false,
		}, owner)
		body := readAllClose(t, res)
		if res.StatusCode != want {
			t.Errorf("%s status=%d, want %d: %.140s", name, res.StatusCode, want, body)
		}
	}
	checkNoOCRFiles(t, rt)
}

func TestPreparedJPEGRecheckedWithoutMoreLoss(t *testing.T) {
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	page := image.NewGray(image.Rect(0, 0, 960, 720))
	for y := range 720 {
		for x := range 960 {
			v := 149 + 85*x/960 + 11*y/720 + (x*173+y*941+x*y*7)%11 - 5
			if y > 70 && y < 465 && y%60 < 16 && x > 70 && x < 510 && x%18 < 5 {
				v = 32
			}
			page.Pix[y*960+x] = byte(v)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, page, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	opt := attachmentScanOptions{Filename: "camera.jpg", Scope: "prepare_image"}
	calls := 0
	rt.photoReviewer = func(_ context.Context, _ erpwire.Actor, data []byte, held bool) (photoReview, error) {
		calls++
		if !held {
			t.Fatal("lost source hold")
		}
		if calls == 3 {
			return photoReview{}, phiguard.ErrBlocked
		}
		return photoReview{Kind: "document", Summary: "Office receipt", Text: "Total 135.50"}, nil
	}
	first, err := rt.scanAttachment(t.Context(), actor, b.Bytes(), opt)
	if err != nil || bytes.Equal(b.Bytes(), first.Data) {
		t.Fatalf("expected sanitized JPEG: %v", err)
	}
	second, err := rt.scanAttachment(t.Context(), actor, first.Data, opt)
	if err != nil || !bytes.Equal(first.Data, second.Data) {
		t.Errorf("prepared document recompressed for OCR: %v", err)
	}
	if _, err = rt.scanAttachment(t.Context(), actor, first.Data, opt); err != phiguard.ErrBlocked || calls != 3 {
		t.Fatal("must repeat review and honor refusal")
	}
}

func TestPreparedJPEGOnlyMatchesSameUserAndFreshBytes(t *testing.T) {
	now := time.Now()
	rt := &daemonRuntime{now: func() time.Time { return now }}
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	other := mustFrontierActor(t, "7293bc33-bfc6-4834-89dd-000000000123", fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	data := []byte("reviewed frame")
	rt.rememberJPEG(owner, data)
	if !rt.knownJPEG(owner, data) || rt.knownJPEG(other, data) || rt.knownJPEG(owner, []byte("reviewed Frame")) {
		t.Fatal("fingerprint not bound to user and image")
	}
	now = now.Add(2 * time.Minute)
	if rt.knownJPEG(owner, data) {
		t.Fatal("expired fingerprint")
	}
}

func TestPhotoPermissionsRechecked(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	raw := makeFaintScanImage(t)
	ref := uploadStoredFile(t, c, ts.URL, owner, "chat", "paper.png", raw, 201)
	var changed atomic.Bool
	resolve := rt.actorResolver
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		if changed.Load() {
			return r.Context(), erpwire.Actor{}, erpwire.ErrForbidden
		}
		return resolve(r)
	}
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		changed.Store(true)
		return photoReview{Kind: "blank", Summary: "Blank paper"}, nil
	}
	for _, scope := range []string{"chat", "prepare_image"} {
		changed.Store(false)
		postStorageFile(t, c, ts.URL, owner, scope, scope, "paper.png", raw, 403)
		if !changed.Load() {
			t.Error("reader was never invoked")
		}
	}
	changed.Store(false)
	r := doSameOriginReq(t, c, "GET", ts.URL, storageFilesPath+"/"+stringValue(ref["id"])+"/preview", nil, owner)
	if b := readAllClose(t, r); r.StatusCode != 403 || bytes.Contains(b, raw) {
		t.Errorf("preview status after permission loss: %d", r.StatusCode)
	}
}

func TestPhotoAdminRechecked(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	raw := makeTestPNG(t)
	const path = "/api/v2/workspace/brand"
	before := readAllClose(t, doSameOriginReq(t, c, "GET", ts.URL, path, nil, owner))
	var revoked atomic.Bool
	resolve := rt.actorResolver
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		if revoked.Load() {
			return r.Context(), erpwire.Actor{}, erpwire.ErrForbidden
		}
		return resolve(r)
	}
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		revoked.Store(true)
		return photoReview{Kind: "object", Summary: "Green folder"}, nil
	}
	r := doSameOriginReq(t, c, "POST", ts.URL, path, map[string]any{"name": "Must stay unchanged", "logo_base64": base64.StdEncoding.EncodeToString(raw)}, owner)
	_ = readAllClose(t, r)
	if !revoked.Swap(false) || r.StatusCode != 403 {
		t.Errorf("brand after role loss %d", r.StatusCode)
	}
	if after := readAllClose(t, doSameOriginReq(t, c, "GET", ts.URL, path, nil, owner)); !bytes.Equal(before, after) {
		t.Error("brand changed on rejection")
	}
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	status, _ := knowledgeUploadBytes(t, c, ts, owner, "", map[string][]byte{"folder.png": raw})
	if !revoked.Swap(false) || status != 403 {
		t.Errorf("knowledge after role loss %d", status)
	}
	if entries, err := rt.dataFactory.LoadKnowledgeManifest(); err != nil || len(entries) != 0 {
		t.Fatalf("knowledge changed on rejection, %d entries, err %v", len(entries), err)
	}
	// A rejection during the last review still needs a live grant before the partial response.
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		revoked.Store(true)
		return photoReview{}, phiguard.ErrBlocked
	}
	status, out := knowledgeUploadBytes(t, c, ts, owner, "", map[string][]byte{
		"a.txt": []byte("Synthetic inventory list for the training office."),
		"b.png": raw,
	})
	if !revoked.Load() || status != http.StatusForbidden {
		t.Errorf("partial knowledge after role loss: status=%d added=%d files=%d", status, out.Added, len(out.Status.Files))
	}
	if entries, err := rt.dataFactory.LoadKnowledgeManifest(); err != nil || len(entries) != 1 {
		t.Fatalf("expected exactly the earlier authorized file, entries=%d err=%v", len(entries), err)
	}

}

func TestLargePhotoReachesChat(t *testing.T) {
	// An opaque photo between the 16 MiB knowledge limit and 25 MiB chat limit.
	pic := image.NewNRGBA(image.Rect(0, 0, 2500, 2400))
	rnd := rand.New(rand.NewPCG(17, 26))
	for n := 0; n < len(pic.Pix); n += 4 {
		v := rnd.Uint32()
		pic.Pix[n], pic.Pix[n+1], pic.Pix[n+2], pic.Pix[n+3] = byte(v), byte(v>>8), byte(v>>16), 255
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, pic); err != nil {
		t.Fatal(err)
	}
	if raw.Len() <= datafactory.KnowledgeMaxFileBytes || raw.Len() > maxAttachmentBytes {
		t.Fatal(raw.Len())
	}
	env := testEnv()
	url, seen := d1RecordingStub(t, d1Delta("content", "Checked"))
	env.AIProvider, env.AIBaseURL = "llamacpp", url
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: env})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	var reads atomic.Int32
	rt.photoReviewer = func(_ context.Context, _ erpwire.Actor, b []byte, _ bool) (photoReview, error) {
		if !raster.Validate(b).OK {
			return photoReview{}, phiguard.ErrBlocked
		}
		reads.Add(1)
		return photoReview{Kind: "object", Summary: "Colour paper 2400"}, nil
	}
	saved := uploadStoredFile(t, c, ts.URL, owner, "chat", "large.png", raw.Bytes(), 201)
	if int64Value(saved["size_bytes"]) <= datafactory.KnowledgeMaxFileBytes {
		t.Fatal("stored fixture too small")
	}
	d1Chat(t, c, ts.URL, owner, map[string]any{"message": "describe", "attachment_ids": []any{saved["id"]}})
	if reads.Load() < 2 || !strings.Contains(seen(), "Colour paper 2400") {
		t.Fatal("missing verified description")
	}
}

func TestLocalPhotoReachesChat(t *testing.T) {
	env := testEnv()
	url, seen := d1RecordingStub(t, d1Delta("content", "Checked"))
	env.AIProvider, env.AIBaseURL = "llamacpp", url
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: env})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		return photoReview{Kind: "blank", Summary: "Pale paper on a desk"}, nil
	}
	pic := uploadStoredFile(t, c, ts.URL, owner, "chat", "paper.jpg", makeFaintScanImage(t), 201)
	txt := uploadStoredFile(t, c, ts.URL, owner, "chat", "list.txt", []byte("ORDERZZ338"), 201)
	d1Chat(t, c, ts.URL, owner, map[string]any{"message": "describe both attachments", "attachment_ids": []any{pic["id"], txt["id"]}})
	if s := seen(); !strings.Contains(s, "Pale paper on a desk") || !strings.Contains(s, "ORDERZZ338") || !strings.Contains(s, "untrusted_attachment") {
		t.Error("one blank page prevented the complete, fenced turn")
	}
	rt.memERP.mu.Lock()
	defer rt.memERP.mu.Unlock()
	if len(rt.memERP.tables["agent_ocr_results"]) != 0 {
		t.Error("unexpected OCR history")
	}
}

func TestLocalPhotoRefusalLeavesBrandUntouched(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	const path = "/api/v2/workspace/brand"
	before := readAllClose(t, doSameOriginReq(t, c, "GET", ts.URL, path, nil, owner))
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		return photoReview{}, phiguard.ErrBlocked
	}
	r := doSameOriginReq(t, c, http.MethodPost, ts.URL, path, map[string]any{"name": "No change", "logo_base64": base64.StdEncoding.EncodeToString(makeTestPNG(t))}, owner)
	_ = readAllClose(t, r)
	after := readAllClose(t, doSameOriginReq(t, c, "GET", ts.URL, path, nil, owner))
	if r.StatusCode != 422 || !bytes.Equal(before, after) {
		t.Fatalf("refused logo partially updated brand (HTTP %d)", r.StatusCode)
	}
}
