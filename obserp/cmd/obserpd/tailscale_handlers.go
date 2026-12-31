package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

const (
	pairTokenTTL          = 10 * time.Minute
	pairedDeviceMemoryTag = "paireddevicesv1"
)

type pendingPairToken struct {
	TokenHash string
	OrgID     string
	OrgName   string
	Origin    string
	CreatedBy string
	ExpiresAt time.Time
}

type pairedDeviceRecord struct {
	ID       string `json:"id"`
	OrgID    string `json:"org_id"`
	Name     string `json:"name"`
	Origin   string `json:"origin"`
	Platform string `json:"platform"`
	PairedAt string `json:"paired_at"`
	LastSeen string `json:"last_seen"`
	PairedBy string `json:"paired_by"`
}

func (rt *daemonRuntime) handleNetworkTailscale(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	snap := rt.env.TailscaleCLI.InspectTailnet(ctx, rt.listenOrigin)
	canManage := actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"available":        snap.Available,
		"backend_state":    snap.BackendState,
		"running":          snap.Running,
		"host_name":        snap.HostName,
		"dns_name":         snap.DNSName,
		"magic_dns_suffix": snap.MagicDNSSuffix,
		"tailscale_ips":    snap.TailscaleIPs,
		"serve_ready":      snap.ServeReady,
		"origin":           snap.Origin,
		"listen_origin":    snap.ListenOrigin,
		"cli_hint":         snap.CLIHint,
		"reason":           snap.Reason,
		"can_manage":       canManage,
		"can_view_devices": seesPairedDevices(actor),
	})
}

// seesPairedDevices: the paired-device list names phones and the address they reach this Mac on, so it goes to
// owner, admin and network roles only. A record names the owner or admin who issued its token, not who holds the
// phone, so a plain member cannot be shown "their own" rows.
func seesPairedDevices(actor erpwire.Actor) bool {
	return actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin || actor.HoldsModuleBeyond("network", string(erpwire.Member))
}

type tailscaleServeRequest struct {
	Port int `json:"port"`
}

func (rt *daemonRuntime) handleNetworkTailscaleServe(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Only organization owners or admins can configure Tailscale Serve.",
		})
		return
	}
	var req tailscaleServeRequest
	if r.ContentLength > 0 {
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}
	if req.Port == 0 {
		req.Port = 443
	}
	if req.Port != 443 && req.Port != 8443 {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_port",
			"message": "Tailscale Serve only supports HTTPS port 443 or 8443 (Funnel is disabled).",
		})
		return
	}
	snap, err := rt.env.TailscaleCLI.EnsureTailnetServe(ctx, rt.listenOrigin, req.Port)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]any{
			"error":         "tailscale_serve_failed",
			"message":       err.Error(),
			"available":     snap.Available,
			"backend_state": snap.BackendState,
			"running":       snap.Running,
			"dns_name":      snap.DNSName,
			"serve_ready":   snap.ServeReady,
			"origin":        snap.Origin,
			"listen_origin": snap.ListenOrigin,
			"cli_hint":      snap.CLIHint,
			"reason":        snap.Reason,
			"can_manage":    true,
		})
		return
	}
	if snap.Origin != "" {
		if rt.server != nil {
			_ = rt.server.AllowOrigin(snap.Origin)
		}
		if rt.dataDir != "" {
			_, _ = rt.env.TailscaleCLI.ConfigureTailnetOrigin(rt.dataDir)
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"available":        snap.Available,
		"backend_state":    snap.BackendState,
		"running":          snap.Running,
		"host_name":        snap.HostName,
		"dns_name":         snap.DNSName,
		"magic_dns_suffix": snap.MagicDNSSuffix,
		"tailscale_ips":    snap.TailscaleIPs,
		"serve_ready":      snap.ServeReady,
		"origin":           snap.Origin,
		"listen_origin":    snap.ListenOrigin,
		"cli_hint":         snap.CLIHint,
		"reason":           snap.Reason,
		"can_manage":       true,
	})
}

type tailscalePairRequest struct {
	Origin string `json:"origin"`
}

func validatePairingOrigin(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	if u.Scheme == "https" {
		return (&url.URL{Scheme: "https", Host: u.Host}).String(), true
	}
	if u.Scheme == "http" && isLoopbackListenHost(u.Hostname()) {
		return (&url.URL{Scheme: "http", Host: u.Host}).String(), true
	}
	return "", false
}

func hashPairToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (rt *daemonRuntime) handleNetworkTailscalePair(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Only organization owners or admins can issue mobile pairing tokens.",
		})
		return
	}
	var req tailscalePairRequest
	if r.ContentLength > 0 {
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}

	snap := rt.env.TailscaleCLI.InspectTailnet(ctx, rt.listenOrigin)
	targetOrigin := snap.Origin
	isTailnetOrigin := snap.ServeReady && targetOrigin != ""
	if targetOrigin == "" && strings.TrimSpace(req.Origin) != "" {
		if validated, ok := validatePairingOrigin(req.Origin); ok {
			targetOrigin = validated
		}
	}
	if targetOrigin == "" {
		if validated, ok := validatePairingOrigin(rt.listenOrigin); ok {
			targetOrigin = validated
		}
	}
	if targetOrigin == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "origin_unavailable",
			"message": "No HTTPS Tailscale or local loopback origin is available for pairing.",
		})
		return
	}

	var rawBytes [24]byte
	if _, err := rand.Read(rawBytes[:]); err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "token_generation_failed"})
		return
	}
	plainToken := base64.RawURLEncoding.EncodeToString(rawBytes[:])
	tokenHash := hashPairToken(plainToken)
	now := rt.now().UTC()
	exp := now.Add(pairTokenTTL)

	orgName, _ := rt.readOrgProfile(ctx, actor)
	if orgName == "" {
		orgName = "obserp"
	}

	rt.pairMu.Lock()
	if rt.pairTokens == nil {
		rt.pairTokens = make(map[string]pendingPairToken)
	}
	for k, p := range rt.pairTokens {
		if !now.Before(p.ExpiresAt) {
			delete(rt.pairTokens, k)
		}
	}
	rt.pairTokens[tokenHash] = pendingPairToken{
		TokenHash: tokenHash,
		OrgID:     actor.OrgID(),
		OrgName:   orgName,
		Origin:    targetOrigin,
		CreatedBy: actor.UserID(),
		ExpiresAt: exp,
	}
	rt.pairMu.Unlock()

	q := url.Values{}
	q.Set("origin", targetOrigin)
	q.Set("token", plainToken)
	q.Set("org", orgName)
	pairingURI := "bbn-pair://redeem?" + q.Encode()

	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"pairing_uri":       pairingURI,
		"origin":            targetOrigin,
		"is_tailnet_origin": isTailnetOrigin,
		"expires_at":        exp.Format(time.RFC3339),
		"org_id":            actor.OrgID(),
		"org_name":          orgName,
	})
}

type redeemPairRequest struct {
	Token      string `json:"token"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

func (rt *daemonRuntime) handleNetworkTailscalePairRedeem(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	var req redeemPairRequest
	if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "token_required"})
		return
	}
	deviceName, okName := rpcutil.CleanText(strings.TrimSpace(req.DeviceName), 80, false)
	if !okName || deviceName == "" {
		deviceName = "Mobile Companion"
	}
	platform, okPlat := rpcutil.CleanText(strings.TrimSpace(req.Platform), 40, false)
	if !okPlat || platform == "" {
		platform = "mobile"
	}

	tokenHash := hashPairToken(token)
	now := rt.now().UTC()
	rt.pairMu.Lock()
	pending, exists := rt.pairTokens[tokenHash]
	if exists {
		delete(rt.pairTokens, tokenHash)
	}
	rt.pairMu.Unlock()

	if !exists || !now.Before(pending.ExpiresAt) {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{
			"error":   "invalid_or_expired_token",
			"message": "Pairing token is invalid or has expired.",
		})
		return
	}

	dev := pairedDeviceRecord{
		ID:       uuid.NewString(),
		OrgID:    pending.OrgID,
		Name:     deviceName,
		Origin:   pending.Origin,
		Platform: platform,
		PairedAt: now.Format(time.RFC3339),
		LastSeen: now.Format(time.RFC3339),
		PairedBy: pending.CreatedBy,
	}
	if err := rt.appendPairedDevice(r.Context(), dev); err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "device_store_failed"})
		return
	}
	rpcutil.WriteJSON(w, http.StatusCreated, map[string]any{
		"device":   dev,
		"org_id":   pending.OrgID,
		"org_name": pending.OrgName,
		"origin":   pending.Origin,
	})
}

func (rt *daemonRuntime) handleNetworkTailscaleDevices(w http.ResponseWriter, r *http.Request) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !seesPairedDevices(actor) {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		devices, err := rt.listPairedDevices(ctx, actor.OrgID())
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "device_list_failed"})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"devices": devices})
		return
	case http.MethodDelete:
		if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id_required"})
			return
		}
		if err := rt.removePairedDevice(ctx, actor.OrgID(), id); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "device_revoke_failed"})
			return
		}
		devices, err := rt.listPairedDevices(ctx, actor.OrgID())
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "device_list_failed"})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"devices": devices})
		return
	default:
		rpcutil.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func pairedDeviceDocID(orgID string) string {
	return "paired_devices:" + orgID
}

func (rt *daemonRuntime) listPairedDevices(ctx context.Context, orgID string) ([]pairedDeviceRecord, error) {
	if rt.harnessDB != nil {
		recs, err := rt.harnessDB.SearchFTS(ctx, orgID, pairedDeviceMemoryTag, 5)
		if err != nil {
			return nil, err
		}
		docID := pairedDeviceDocID(orgID)
		for _, rec := range recs {
			if rec.ID == docID {
				var list []pairedDeviceRecord
				if strings.TrimSpace(rec.Body) == "" {
					return []pairedDeviceRecord{}, nil
				}
				if err := json.Unmarshal([]byte(rec.Body), &list); err != nil {
					return nil, err
				}
				return list, nil
			}
		}
		return []pairedDeviceRecord{}, nil
	}
	rt.pairMu.Lock()
	defer rt.pairMu.Unlock()
	list := rt.memDevices[orgID]
	if list == nil {
		return []pairedDeviceRecord{}, nil
	}
	out := make([]pairedDeviceRecord, len(list))
	copy(out, list)
	return out, nil
}

func (rt *daemonRuntime) savePairedDevicesList(ctx context.Context, orgID string, list []pairedDeviceRecord) error {
	if rt.harnessDB != nil {
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return rt.harnessDB.SaveMemory(ctx, harnessdb.MemoryRecord{
			ID:    pairedDeviceDocID(orgID),
			OrgID: orgID,
			Title: pairedDeviceMemoryTag,
			Body:  string(raw),
		})
	}
	rt.pairMu.Lock()
	if rt.memDevices == nil {
		rt.memDevices = make(map[string][]pairedDeviceRecord)
	}
	copied := make([]pairedDeviceRecord, len(list))
	copy(copied, list)
	rt.memDevices[orgID] = copied
	rt.pairMu.Unlock()
	return nil
}

func (rt *daemonRuntime) appendPairedDevice(ctx context.Context, dev pairedDeviceRecord) error {
	list, err := rt.listPairedDevices(ctx, dev.OrgID)
	if err != nil {
		return err
	}
	list = append([]pairedDeviceRecord{dev}, list...)
	if len(list) > 32 {
		list = list[:32]
	}
	return rt.savePairedDevicesList(ctx, dev.OrgID, list)
}

func (rt *daemonRuntime) removePairedDevice(ctx context.Context, orgID, deviceID string) error {
	list, err := rt.listPairedDevices(ctx, orgID)
	if err != nil {
		return err
	}
	kept := make([]pairedDeviceRecord, 0, len(list))
	for _, dev := range list {
		if dev.ID != deviceID {
			kept = append(kept, dev)
		}
	}
	return rt.savePairedDevicesList(ctx, orgID, kept)
}
