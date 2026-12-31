package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

type chatChannel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Joined bool   `json:"joined"`
	PeerID string `json:"peer_id,omitempty"`
}

type chatPerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) chatActor(w http.ResponseWriter, r *http.Request) (context.Context, erpwire.Actor, bool) {
	action, capability := "access", erpwire.Capability("")
	if r.Method == http.MethodPost {
		action, capability = "create", "record:write"
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, capability)
	if !ok {
		return ctx, actor, false
	}
	if err := actor.AuthorizeModule("chat", action, now); err != nil {
		rpcutil.WriteError(w, err)
		return ctx, actor, false
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return ctx, actor, false
	}
	return ctx, actor, true
}

func chatID(id string) bool {
	return len(id) == 36 && uuid.Validate(id) == nil && id != uuid.Nil.String()
}

type chatRPC func(context.Context, string, erpwire.Row) (json.RawMessage, error)

// The directory is workspace-wide, so check chat access before calling it. It
// also includes inactive people for historic assignees; never offer them here.
func chatPeople(ctx context.Context, actor erpwire.Actor, rpc chatRPC) ([]chatPerson, error) {
	raw, err := rpc(ctx, "record_activity_assignees", erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID     string `json:"user_id"`
		Name   string `json:"full_name"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	people := make([]chatPerson, 0, len(rows))
	for _, p := range rows {
		if !p.Active || !chatID(p.ID) || p.ID == actor.UserID() {
			continue
		}
		name, valid := rpcutil.CleanText(p.Name, 200, true)
		if !valid || strings.Contains(name, "@") {
			name = "#" + p.ID[28:]
		}
		people = append(people, chatPerson{ID: p.ID, Name: name})
	}
	return people, nil
}

func chatPersonName(people []chatPerson, id string) string {
	for _, p := range people {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// chat_create_channel stores the two UUIDs in lexical order. Never return
// dm_key, or infer the peer from a display name or a message's author.
func chatPeer(row erpwire.Row, me string) string {
	key, _ := row["dm_key"].(string)
	a, b, ok := strings.Cut(key, ":")
	if !ok || a >= b {
		return ""
	}
	if a == me {
		return b
	}
	if b == me {
		return a
	}
	return ""
}

var chatRoomColumns = []string{"id", "kind", "name", "dm_key"}

func joinedChannels(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx, people []chatPerson) ([]chatChannel, error) {
	channels := []chatChannel{}
	// RLS only lists joined rooms. Discovery lists unjoined public rooms
	// without changing membership or exposing their activity.
	q := rpcutil.OrgSelect("chat_channels", chatRoomColumns, actor, []erpwire.Predicate{{Column: "archived", Op: erpwire.Equal, Value: false}}, []erpwire.Order{{Column: "name"}, {Column: "id"}}, 500, 0, false)
	for {
		page, err := tx.Select(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, row := range page.Rows {
			c := chatChannel{Joined: true}
			c.ID, _ = row["id"].(string)
			c.Name, _ = row["name"].(string)
			c.Kind, _ = row["kind"].(string)
			if c.Kind == "dm" {
				if people == nil {
					people, err = chatPeople(ctx, actor, tx.ReadRPC)
					if err != nil {
						return nil, err
					}
				}
				c.PeerID = chatPeer(row, actor.UserID())
				c.Name = chatPersonName(people, c.PeerID)
				if c.Name == "" {
					continue
				}
			}
			channels = append(channels, c)
		}
		if !page.HasMore {
			break
		}
		q.Offset += q.Limit
	}
	return channels, nil
}

// The legacy feed and its total must use the same visible rooms as the picker,
// including when no room remains after deactivation or archival.
func visibleChatFilter(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx, search string) ([]erpwire.Predicate, error) {
	rooms, err := joinedChannels(ctx, actor, tx, nil)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rooms))
	for _, room := range rooms {
		if search == "" || strings.Contains(strings.ToLower(room.Name), strings.ToLower(search)) {
			ids = append(ids, room.ID)
		}
	}
	return []erpwire.Predicate{{Column: "channel_id", Op: erpwire.In, Value: ids}, {Column: "deleted_at", Op: erpwire.Is}}, nil
}

func (h *Handler) handleChatChannels(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := h.chatActor(w, r)
	if !ok {
		return
	}
	var people []chatPerson
	channels := []chatChannel{}
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var err error
		people, err = chatPeople(ctx, actor, tx.ReadRPC)
		if err != nil {
			return err
		}
		channels, err = joinedChannels(ctx, actor, tx, people)
		if err != nil {
			return err
		}
		raw, err := tx.ReadRPC(ctx, "chat_discover", erpwire.Row{"p_org_id": actor.OrgID()})
		if err != nil {
			return err
		}
		var open []chatChannel
		if err = json.Unmarshal(raw, &open); err != nil {
			return err
		}
		for _, room := range open {
			channels = append(channels, chatChannel{ID: room.ID, Name: room.Name, Kind: "public"})
		}
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"user_id": actor.UserID(), "channels": channels, "people": people})
}

type chatReader interface {
	Select(context.Context, erpwire.Select) (erpwire.Selection, error)
}

// Resolve the exact room in the same authenticated snapshot as the messages.
// An absent membership, archived room or inactive DM target is indistinguishable
// from an unknown ID. No discovery, joins or room creation on this path.
func joinedChat(ctx context.Context, actor erpwire.Actor, tx chatReader, rpc chatRPC, id string) (chatChannel, error) {
	page, err := tx.Select(ctx, rpcutil.OrgSelect("chat_channels", chatRoomColumns, actor, []erpwire.Predicate{
		{Column: "id", Op: erpwire.Equal, Value: id}, {Column: "archived", Op: erpwire.Equal, Value: false},
	}, nil, 1, 0, false))
	if err != nil {
		return chatChannel{}, err
	}
	if len(page.Rows) != 1 || page.Rows[0]["id"] != id {
		return chatChannel{}, erpwire.ErrNotFound
	}
	row := page.Rows[0]
	c := chatChannel{ID: id, Joined: true}
	c.Kind, _ = row["kind"].(string)
	c.Name, _ = row["name"].(string)
	if c.Kind == "dm" {
		people, err := chatPeople(ctx, actor, rpc)
		if err != nil {
			return chatChannel{}, err
		}
		c.PeerID = chatPeer(row, actor.UserID())
		c.Name = chatPersonName(people, c.PeerID)
		if c.Name == "" {
			return chatChannel{}, erpwire.ErrNotFound
		}
	}
	return c, nil
}

func (h *Handler) handleChatOpen(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := h.chatActor(w, r)
	if !ok {
		return
	}
	store, ok := h.store.(erpwire.Store)
	if !ok {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var req struct {
		UserID    json.RawMessage `json:"user_id"`
		ChannelID json.RawMessage `json:"channel_id"`
	}
	if rpcutil.DecodeJSON(r, 1024, &req) != nil || (req.UserID == nil) == (req.ChannelID == nil) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	target := req.ChannelID
	if req.UserID != nil {
		target = req.UserID
	}
	var id string
	if json.Unmarshal(target, &id) != nil || !chatID(id) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	id = strings.ToLower(id)
	var channelID string
	err := rpcutil.WriteRetry(ctx, store, actor, func(tx erpwire.WriteTx) error {
		if req.UserID != nil {
			if id == actor.UserID() {
				return erpwire.ErrBadArguments
			}
			people, err := chatPeople(ctx, actor, tx.Command)
			if err != nil {
				return err
			}
			if chatPersonName(people, id) == "" {
				return erpwire.ErrNotFound
			}
			// The unique DM key and ON CONFLICT in chat_create_channel also
			// handle the other person opening the same conversation.
			raw, err := tx.Command(ctx, "chat_create_channel", erpwire.Row{"p_org_id": actor.OrgID(), "p_kind": "dm", "p_name": "", "p_member_ids": []string{id}})
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &channelID); err != nil || !chatID(channelID) {
				return erpwire.ErrNotFound
			}
			return nil
		}
		raw, err := tx.Command(ctx, "chat_discover", erpwire.Row{"p_org_id": actor.OrgID()})
		if err != nil {
			return err
		}
		var open []chatChannel
		if err = json.Unmarshal(raw, &open); err != nil {
			return err
		}
		for _, room := range open {
			if room.ID == id {
				_, err := tx.Insert(ctx, erpwire.Insert{Table: "chat_channel_members", Rows: []erpwire.Row{{"org_id": actor.OrgID(), "channel_id": id, "user_id": actor.UserID()}}, IgnoreConflicts: true, NoReturning: true})
				if err != nil {
					return err
				}
				break
			}
		}
		// A retried join may already be complete.
		room, err := joinedChat(ctx, actor, tx, tx.Command, id)
		if err != nil {
			return err
		}
		if room.Kind != "public" {
			return erpwire.ErrNotFound
		}
		channelID = id
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]string{"channel_id": channelID})
}

var chatColumns = []string{"id", "org_id", "channel", "author_name", "body", "created_at"}
var scopedChatColumns = append(chatColumns, "channel_id", "author_id")

func (h *Handler) handleChat(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	ctx, actor, ok := h.chatActor(w, r)
	if !ok {
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	ids, scoped := params["channel_id"]
	if err != nil || scoped && (r.Method != http.MethodGet || len(ids) != 1 || !chatID(ids[0])) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if r.Method == http.MethodPost {
		h.sendChat(ctx, w, r, actor)
		return
	}
	cols := chatColumns
	var where []erpwire.Predicate
	var id string
	if scoped {
		id = strings.ToLower(ids[0])
		cols = scopedChatColumns
		where = []erpwire.Predicate{{Column: "channel_id", Op: erpwire.Equal, Value: id}, {Column: "deleted_at", Op: erpwire.Is}}
	} else {
		// Preserve the first visit for older clients without a room picker.
		if joiner, ok := h.store.(interface {
			JoinOpenChat(context.Context, erpwire.Actor) error
		}); ok && actor.AuthorizeModule("chat", "create", h.now()) == nil {
			_ = joiner.JoinOpenChat(ctx, actor)
		}
	}
	var result erpwire.Selection
	err = h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var err error
		if scoped {
			_, err = joinedChat(ctx, actor, tx, tx.ReadRPC, id)
		} else {
			where, err = visibleChatFilter(ctx, actor, tx, strings.TrimSpace(params.Get("q")))
		}
		if err != nil {
			return err
		}
		order := []erpwire.Order{{Column: "created_at", Descending: true}, {Column: "id", Descending: true}}
		result, err = tx.Select(ctx, rpcutil.OrgSelect("chat_messages", cols, actor, where, order, 100, 0, true))
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if result.Rows == nil {
		result.Rows = []erpwire.Row{}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": result.Rows, "total": result.Total, "has_more": result.HasMore, "org_id": actor.OrgID()})
}

func (h *Handler) sendChat(ctx context.Context, w http.ResponseWriter, r *http.Request, actor erpwire.Actor) {
	store, ok := h.store.(erpwire.Store)
	if !ok {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var req struct {
		ChannelID json.RawMessage `json:"channel_id"`
		Channel   string          `json:"channel"`
		Body      string          `json:"body"`
	}
	if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	body, valid := rpcutil.CleanText(req.Body, 4000, true)
	channel, ok := rpcutil.CleanText(req.Channel, 80, false)
	if !valid || !ok {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var id string
	if req.ChannelID != nil {
		if req.Channel != "" || json.Unmarshal(req.ChannelID, &id) != nil || !chatID(id) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
	} else if uuid.Validate(channel) == nil {
		if !chatID(channel) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		id = channel
	} else if channel == "" {
		channel = "general"
	}
	id = strings.ToLower(id)
	var item erpwire.Row
	err := rpcutil.WriteRetry(ctx, store, actor, func(tx erpwire.WriteTx) error {
		cols := chatColumns
		row := erpwire.Row{"org_id": actor.OrgID(), "body": body, "created_at": h.now().UTC().Format(time.RFC3339)}
		if id != "" {
			room, err := joinedChat(ctx, actor, tx, tx.Command, id)
			if err != nil {
				return err
			}
			cols = scopedChatColumns
			row["channel_id"], row["author_id"] = room.ID, actor.UserID()
		} else {
			row["channel"] = channel
		}
		inserted, err := tx.Insert(ctx, erpwire.Insert{Table: "chat_messages", Rows: []erpwire.Row{row}, Returning: cols})
		if err != nil {
			return err
		}
		if len(inserted) != 1 {
			return erpwire.ErrNotFound
		}
		item = inserted[0]
		if id != "" && (item["channel_id"] != id || item["author_id"] != actor.UserID()) {
			return erpwire.ErrNotFound
		}
		item["author_name"] = ""
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusCreated, map[string]any{"item": item})
}
