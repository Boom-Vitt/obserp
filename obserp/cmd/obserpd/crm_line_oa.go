package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LINE Official Account adapter. Threads land in the same inbox_threads as Facebook and
// Instagram (inbox_connections.channel = 'line'). The channel secret and access token are
// sealed in inbox_credentials like the Meta app secret, as metaCredentials.AppSecret and
// metaCredentials.PageAccessToken; they never come from code or environment.
const lineChannel = "line"

// lineAPIBaseURL is the Messaging API origin; tests point it at a fake server.
var lineAPIBaseURL = "https://api.line.me"

var (
	lineSecretRe      = regexp.MustCompile(`^[a-f0-9]{32}$`)
	lineTokenRe       = regexp.MustCompile(`^[A-Za-z0-9+/=._-]{20,1000}$`)
	inboxWebhookKeyRe = regexp.MustCompile(`^[a-f0-9]{48}$`)
)

func registerLineOARoutes(routes map[string]http.Handler, rt *daemonRuntime) {
	routes["/api/v2/commercial/inbox/line/config"] = http.HandlerFunc(rt.handleInboxLineConfig)
	routes["/api/v2/commercial/inbox/line/webhook"] = http.HandlerFunc(rt.handleInboxLineWebhook)
}

func lineSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (rt *daemonRuntime) callLine(ctx context.Context, method, path, token, retryKey string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(lineAPIBaseURL, "/")+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if retryKey != "" {
		req.Header.Set("X-Line-Retry-Key", retryKey) // LINE drops a repeated push with the same key
	}
	res, err := rt.graphHTTP().Do(req)
	if err != nil {
		return nil, errors.New("LINE Messaging API unreachable")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	// 409 means LINE already accepted this retry key.
	if res.StatusCode/100 != 2 && res.StatusCode != http.StatusConflict {
		return nil, fmt.Errorf("LINE Messaging API returned %d", res.StatusCode)
	}
	return raw, nil
}

// pushLineText sends an agent reply. Reply tokens expire within a minute, so replies use push.
func (rt *daemonRuntime) pushLineText(ctx context.Context, token, to, requestID, text string) (*string, error) {
	raw, err := rt.callLine(ctx, http.MethodPost, "/v2/bot/message/push", token, requestID, map[string]any{
		"to": to, "messages": []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return nil, err
	}
	var receipt struct {
		SentMessages []struct {
			ID string `json:"id"`
		} `json:"sentMessages"`
	}
	if json.Unmarshal(raw, &receipt) == nil && len(receipt.SentMessages) > 0 && receipt.SentMessages[0].ID != "" {
		id := receipt.SentMessages[0].ID
		return &id, nil
	}
	id := "line-retry:" + requestID // accepted without a message id (older API or 409 replay)
	return &id, nil
}

type lineConfigRequest struct {
	ChannelSecret string `json:"channel_secret"`
	AccessToken   string `json:"access_token"`
}

// GET reports the connection (never its secrets); POST stores credentials after the token
// passes GET /v2/bot/info and enables the channel. Owner or admin only, like Meta setup.
func (rt *daemonRuntime) handleInboxLineConfig(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now().UTC(), "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if r.Method == http.MethodPost {
		var req lineConfigRequest
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if !lineSecretRe.MatchString(req.ChannelSecret) || !lineTokenRe.MatchString(req.AccessToken) {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_line_credentials"})
			return
		}
		if _, err := rt.callLine(ctx, http.MethodGet, "/v2/bot/info", req.AccessToken, "", nil); err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "line_token_rejected", "message": err.Error()})
			return
		}
		connID, rev, _, _, _, _, err := rt.loadWorkerConnection(ctx, r, actor, lineChannel)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "line_config_failed"})
			return
		}
		var expected *string
		if connID == "" {
			connID = uuid.NewString()
		} else {
			expected = &rev
		}
		creds := metaCredentials{AppSecret: req.ChannelSecret, PageAccessToken: req.AccessToken}
		if rev, err = rt.saveInboxConnection(ctx, r, actor, lineChannel, connID, creds, expected); err == nil {
			err = rt.markLineConnected(ctx, r, actor, connID, rev)
		}
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "line_config_failed", "message": err.Error()})
			return
		}
	}
	connID, _, key, enabled, status, _, err := rt.loadWorkerConnection(ctx, r, actor, lineChannel)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "line_config_failed"})
		return
	}
	view := map[string]any{"configured": connID != "", "enabled": enabled, "status": status}
	if key != "" {
		view["webhook_path"] = "/api/v2/commercial/inbox/line/webhook?key=" + url.QueryEscape(key)
	}
	rpcutil.WriteJSON(w, http.StatusOK, view)
}

func (rt *daemonRuntime) markLineConnected(ctx context.Context, r *http.Request, actor erpwire.Actor, connID, rev string) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		c := s.connections[actor.OrgID()+":"+lineChannel]
		if c == nil || c.ID != connID || c.Revision != rev {
			return errors.New("Connection changed; reload")
		}
		now := rt.now().UTC()
		c.Status, c.TestedRevision, c.TestedAt, c.ErrorCode, c.Enabled = "connected", c.Revision, &now, nil, true
		return nil
	}
	if err := rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT public.record_inbox_test($1::uuid, $2::uuid, $3::uuid, $4::uuid, NULL, NULL)`, actor.OrgID(), connID, actor.UserID(), rev)
		return err
	}); err != nil {
		return err
	}
	return rt.withInboxAuthTx(ctx, r, actor, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT public.enable_inbox_connection($1::uuid, $2::uuid, true)`, actor.OrgID(), connID)
		return err
	})
}

type lineWebhookBody struct {
	Events []struct {
		Type      string `json:"type"`
		Timestamp int64  `json:"timestamp"`
		Source    struct {
			UserID  string `json:"userId"`
			GroupID string `json:"groupId"`
			RoomID  string `json:"roomId"`
		} `json:"source"`
		Message *struct {
			ID        string `json:"id"`
			Type      string `json:"type"`
			Text      string `json:"text"`
			PackageID string `json:"packageId"`
			StickerID string `json:"stickerId"`
		} `json:"message"`
	} `json:"events"`
}

// handleInboxLineWebhook verifies X-Line-Signature (base64 HMAC-SHA256 of the raw body with the
// channel secret) before parsing or storing anything; a bad signature gets 401 and no write.
func (rt *daemonRuntime) handleInboxLineWebhook(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	key := r.URL.Query().Get("key")
	if !inboxWebhookKeyRe.MatchString(key) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	connID, orgID, rev, enabled, ciphertext, err := rt.lookupWebhookConnection(r.Context(), key)
	if err != nil || connID == "" || !enabled {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	creds, err := rt.openCredentials(ciphertext, orgID, connID)
	got := r.Header.Get("X-Line-Signature")
	if err != nil || creds.AppSecret == "" || got == "" || !hmac.Equal([]byte(lineSignature(creds.AppSecret, raw)), []byte(got)) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	var body lineWebhookBody
	if err := json.Unmarshal(raw, &body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	now := rt.now().UTC()
	cutoff, upper := now.Add(-6*24*time.Hour-23*time.Hour).UnixMilli(), now.Add(4*time.Minute).UnixMilli()
	var events []normalizedInboundEvent
	for _, ev := range body.Events {
		m := ev.Message
		if ev.Type != "message" || m == nil || m.ID == "" || ev.Source.UserID == "" || ev.Timestamp < cutoff || ev.Timestamp > upper {
			continue
		}
		conv := ev.Source.UserID
		if ev.Source.GroupID != "" {
			conv = "group:" + ev.Source.GroupID
		} else if ev.Source.RoomID != "" {
			conv = "room:" + ev.Source.RoomID
		}
		kind, text := "unsupported", "[Message]"
		switch m.Type {
		case "text":
			kind, text = "text", m.Text
		case "image":
			kind, text = "image", "[Image attachment]"
		case "sticker":
			text = "[Sticker " + m.PackageID + "/" + m.StickerID + "]"
		}
		events = append(events, normalizedInboundEvent{ID: m.ID, UserID: ev.Source.UserID, ConversationID: conv, Kind: kind, Text: text, Timestamp: ev.Timestamp})
	}
	if len(events) > 0 {
		inserted, err := rt.ingestChannelEvents(r.Context(), lineChannel, orgID, connID, rev, key, "", events, nil)
		if errors.Is(err, errMetaAccountNotOwned) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "ingest failed", http.StatusInternalServerError)
			return
		}
		if rt.wsBus != nil && inserted > 0 {
			rt.wsBus.Publish(kernel.Event{Channel: "inbox_messages", OrgID: orgID, Table: "inbox_messages", Op: "INSERT", EmittedAt: now})
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
