package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/raster"
	"github.com/google/uuid"
)

type storedBrandLogo struct {
	Data []byte
	MIME string
	Hash string
}

var allowedLogoExtensions = []struct {
	ext  string
	mime string
}{
	{ext: ".png", mime: "image/png"},
	{ext: ".jpg", mime: "image/jpeg"},
	{ext: ".webp", mime: "image/webp"},
}

func extForLogoMIME(mimeType string) (string, bool) {
	for _, spec := range allowedLogoExtensions {
		if spec.mime == mimeType {
			return spec.ext, true
		}
	}
	return "", false
}

func hashLogoBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func (rt *daemonRuntime) brandDir() string {
	if strings.TrimSpace(rt.dataDir) == "" {
		return ""
	}
	return filepath.Join(rt.dataDir, "branding")
}

func (rt *daemonRuntime) loadOrgBrandLogo(orgID string) (storedBrandLogo, bool) {
	if uuid.Validate(orgID) != nil {
		return storedBrandLogo{}, false
	}
	if dir := rt.brandDir(); dir != "" {
		for _, spec := range allowedLogoExtensions {
			path := filepath.Join(dir, orgID+spec.ext)
			info, err := os.Stat(path)
			if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > raster.MaxBytes {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			return storedBrandLogo{
				Data: data,
				MIME: spec.mime,
				Hash: hashLogoBytes(data),
			}, true
		}
	}
	rt.brandMu.RLock()
	defer rt.brandMu.RUnlock()
	logo, ok := rt.brandLogos[orgID]
	return logo, ok
}

func (rt *daemonRuntime) saveOrgBrandLogo(orgID string, data []byte, mimeType string) (storedBrandLogo, error) {
	if uuid.Validate(orgID) != nil {
		return storedBrandLogo{}, errors.New("invalid organization id")
	}
	ext, ok := extForLogoMIME(mimeType)
	if !ok {
		return storedBrandLogo{}, errors.New("unsupported logo mime type")
	}
	entry := storedBrandLogo{
		Data: append([]byte(nil), data...),
		MIME: mimeType,
		Hash: hashLogoBytes(data),
	}
	if dir := rt.brandDir(); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return storedBrandLogo{}, err
		}
		target := filepath.Join(dir, orgID+ext)
		tmp, err := os.CreateTemp(dir, orgID+".tmp-*")
		if err != nil {
			return storedBrandLogo{}, err
		}
		tmpPath := tmp.Name()
		if _, err := tmp.Write(entry.Data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return storedBrandLogo{}, err
		}
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return storedBrandLogo{}, err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return storedBrandLogo{}, err
		}
		if err := os.Rename(tmpPath, target); err != nil {
			_ = os.Remove(tmpPath)
			return storedBrandLogo{}, err
		}
		for _, spec := range allowedLogoExtensions {
			if spec.ext != ext {
				_ = os.Remove(filepath.Join(dir, orgID+spec.ext))
			}
		}
		return entry, nil
	}
	rt.brandMu.Lock()
	if rt.brandLogos == nil {
		rt.brandLogos = make(map[string]storedBrandLogo)
	}
	rt.brandLogos[orgID] = entry
	rt.brandMu.Unlock()
	return entry, nil
}

func (rt *daemonRuntime) deleteOrgBrandLogo(orgID string) error {
	if uuid.Validate(orgID) != nil {
		return errors.New("invalid organization id")
	}
	if dir := rt.brandDir(); dir != "" {
		for _, spec := range allowedLogoExtensions {
			err := os.Remove(filepath.Join(dir, orgID+spec.ext))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	rt.brandMu.Lock()
	delete(rt.brandLogos, orgID)
	rt.brandMu.Unlock()
	return nil
}

func (rt *daemonRuntime) readOrgProfile(ctx context.Context, actor erpwire.Actor) (name, slug string) {
	name = strings.TrimSpace(actor.OrgName())
	if rt.erpStore == nil {
		return name, ""
	}
	_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		sel, err := tx.Select(ctx, erpwire.Select{
			Table:   "organizations",
			Columns: []string{"id", "name", "slug"},
			Where:   []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Limit:   1,
		})
		if err != nil || len(sel.Rows) == 0 {
			return err
		}
		if v, ok := sel.Rows[0]["name"].(string); ok && strings.TrimSpace(v) != "" {
			name = strings.TrimSpace(v)
		}
		if v, ok := sel.Rows[0]["slug"].(string); ok {
			slug = strings.TrimSpace(v)
		}
		return nil
	})
	return name, slug
}

func (rt *daemonRuntime) handleWorkspaceBrand(w http.ResponseWriter, r *http.Request) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	canEdit := actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin

	switch r.Method {
	case http.MethodGet:
		rt.writeWorkspaceBrandResponse(w, ctx, actor, canEdit)
		return
	case http.MethodPost, http.MethodPatch:
		if !canEdit {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
				"error":   "forbidden",
				"message": "Only organization owners or admins can update company branding.",
			})
			return
		}
		rt.updateWorkspaceBrand(w, r, ctx, actor, canEdit)
		return
	default:
		rpcutil.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func (rt *daemonRuntime) writeWorkspaceBrandResponse(w http.ResponseWriter, ctx context.Context, actor erpwire.Actor, canEdit bool) {
	name, slug := rt.readOrgProfile(ctx, actor)
	logo, hasLogo := rt.loadOrgBrandLogo(actor.OrgID())
	logoURL := ""
	if hasLogo {
		logoURL = "/api/v2/workspace/brand/logo?v=" + logo.Hash
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"org_id":    actor.OrgID(),
		"org_name":  name,
		"slug":      slug,
		"has_logo":  hasLogo,
		"logo_url":  logoURL,
		"logo_hash": logo.Hash,
		"logo_mime": logo.MIME,
		"role":      string(actor.Role()),
		"can_edit":  canEdit,
	})
}

type brandUpdatePayload struct {
	Name       string `json:"name"`
	OrgName    string `json:"org_name"`
	LogoBase64 string `json:"logo_base64"`
	ClearLogo  bool   `json:"clear_logo"`
}

func decodeLogoPayloadBytes(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "data:") {
		idx := strings.Index(trimmed, ",")
		if idx <= 0 {
			return nil, errors.New("malformed data URL")
		}
		meta := strings.ToLower(trimmed[:idx])
		if !strings.Contains(meta, ";base64") {
			return nil, errors.New("logo upload must be base64-encoded PNG, JPEG, or WebP")
		}
		trimmed = trimmed[idx+1:]
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding} {
		if decoded, err := enc.DecodeString(trimmed); err == nil {
			return decoded, nil
		}
	}
	return nil, errors.New("invalid base64 logo payload")
}

func (rt *daemonRuntime) updateWorkspaceBrand(w http.ResponseWriter, r *http.Request, ctx context.Context, actor erpwire.Actor, canEdit bool) {
	var (
		nextName  string
		clearLogo bool
		logoBytes []byte
	)

	logoName := "logo"
	ct := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, raster.MaxBytes+256*1024)
		if err := r.ParseMultipartForm(raster.MaxBytes + 128*1024); err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_upload", "message": "Logo upload exceeds 3 MiB limit or malformed multipart body."})
			return
		}
		nextName = strings.TrimSpace(r.FormValue("name"))
		if nextName == "" {
			nextName = strings.TrimSpace(r.FormValue("org_name"))
		}
		clearLogo = r.FormValue("clear_logo") == "true" || r.FormValue("clear_logo") == "1"
		if file, header, err := r.FormFile("logo"); err == nil {
			logoName = header.Filename
			defer file.Close()
			logoBytes, err = io.ReadAll(io.LimitReader(file, raster.MaxBytes+1))
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_upload", "message": "Failed to read uploaded logo file."})
				return
			}
		} else if file, header, err2 := r.FormFile("file"); err2 == nil {
			logoName = header.Filename
			defer file.Close()
			logoBytes, err2 = io.ReadAll(io.LimitReader(file, raster.MaxBytes+1))
			if err2 != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_upload", "message": "Failed to read uploaded logo file."})
				return
			}
		}
	} else {
		var payload brandUpdatePayload
		if err := rpcutil.DecodeJSON(r, 5*1024*1024, &payload); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		nextName = strings.TrimSpace(payload.Name)
		if nextName == "" {
			nextName = strings.TrimSpace(payload.OrgName)
		}
		clearLogo = payload.ClearLogo
		if strings.TrimSpace(payload.LogoBase64) != "" {
			var err error
			logoBytes, err = decodeLogoPayloadBytes(payload.LogoBase64)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_logo", "message": err.Error()})
				return
			}
		}
	}

	var logoMIME string
	if len(logoBytes) > 0 && !clearLogo {
		res := raster.Validate(logoBytes)
		if !res.OK {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_logo_" + res.Code, "message": fmt.Sprintf("Logo must be a valid PNG, JPEG, or WebP image (<= 3 MiB, <= 2400px); check failed: %s.", res.Code)})
			return
		}
		prepared, err := rt.scanAttachment(ctx, actor, logoBytes, attachmentScanOptions{Filename: logoName, Scope: "prepare_image"})
		if err != nil {
			writePhotoError(w, err)
			return
		}
		var ok bool
		ctx, actor, ok = rt.currentMediaActor(w, r, actor, "brand")
		if !ok {
			return
		}
		logoBytes, logoMIME = prepared.Data, prepared.MIME
	}
	if nextName != "" {
		cleanName, okName := rpcutil.CleanText(nextName, 100, false)
		if !okName || cleanName == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_name", "message": "Company name must be 1-100 characters."})
			return
		}
		if err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			_, err := tx.Update(
				ctx,
				"organizations",
				erpwire.Row{"name": cleanName},
				[]erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: actor.OrgID()}},
				[]string{"id", "name", "slug"},
			)
			return err
		}); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if rt.memAuth != nil {
			rt.memAuth.UpdateOrgName(actor.OrgID(), cleanName)
		}
	}

	if clearLogo {
		if err := rt.deleteOrgBrandLogo(actor.OrgID()); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "logo_delete_failed"})
			return
		}
	} else if len(logoBytes) > 0 {
		if _, err := rt.saveOrgBrandLogo(actor.OrgID(), logoBytes, logoMIME); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "logo_save_failed"})
			return
		}
	}

	rt.writeWorkspaceBrandResponse(w, ctx, actor, canEdit)
}

func (rt *daemonRuntime) handleWorkspaceBrandLogo(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	_, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	logo, ok := rt.loadOrgBrandLogo(actor.OrgID())
	if !ok || len(logo.Data) == 0 {
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "logo_not_found"})
		return
	}
	w.Header().Set("Content-Type", logo.MIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(logo.Data)
}
