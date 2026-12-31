// Package workspace implements the native Go /api/v2/workspace/ RPC handlers
// covering summary, chat, notes, drive, meetings, learn, assistant, network, and company-world.
package workspace

import (
	"net/http"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// Handler serves workspace domain RPC endpoints under /api/v2/workspace/.
type Handler struct {
	store     erpwire.ReadStore
	resolve   rpcutil.ActorResolver
	now       func() time.Time
	scanDrive DriveScanner
	filesRoot string
	casRoot   string
	mux       *http.ServeMux
}

// NewHandler builds a workspace RPC router bound to an erpwire.ReadStore and ActorResolver.
func NewHandler(store erpwire.ReadStore, resolve rpcutil.ActorResolver, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	h := &Handler{
		store:   store,
		resolve: resolve,
		now:     now,
		mux:     http.NewServeMux(),
	}
	h.mux.HandleFunc("/api/v2/workspace/summary", h.handleSummary)
	h.mux.HandleFunc("/api/v2/workspace/chat", h.handleChat)
	h.mux.HandleFunc("/api/v2/workspace/chat/channels", h.handleChatChannels)
	h.mux.HandleFunc("/api/v2/workspace/chat/open", h.handleChatOpen)
	h.mux.HandleFunc("/api/v2/workspace/notes", h.handleNotes)
	h.mux.HandleFunc("/api/v2/workspace/notes/{id}", h.handleNoteDetail)
	h.mux.HandleFunc("/api/v2/workspace/drive", h.editable("drive", h.handleSelect("drive_files", []string{"id", "org_id", "name", "mime_type", "size_bytes", "updated_at", "site_code"})))
	h.mux.HandleFunc("/api/v2/workspace/drive/{id}", h.editable("drive", h.handleDriveDownload))
	h.mux.HandleFunc("/api/v2/workspace/meetings", h.editable("meetings", h.handleSelect("meetings", []string{"id", "org_id", "title", "starts_at", "room", "attendees_count", "ends_at", "room_name", "updated_at", "site_code"})))
	h.mux.HandleFunc("/api/v2/workspace/meetings/{id}", h.editable("meetings", nil))
	h.mux.HandleFunc("/api/v2/workspace/learn", h.handleSelect("learn_modules", []string{"id", "org_id", "title", "title_th", "title_en", "summary", "track", "completion_pct", "lesson_count", "lessons"}))
	h.mux.HandleFunc("/api/v2/workspace/assistant", h.handleRPC("assistant_workspace_profiles", ""))
	h.mux.HandleFunc("/api/v2/workspace/network", h.handleSelect("network_peers", []string{"id", "org_id", "label", "transport", "latency_ms", "status"}))
	h.mux.HandleFunc("/api/v2/workspace/company-world", h.handleRPC("company_arcade_snapshot", ""))
	h.mux.HandleFunc("/api/v2/workspace/acl", h.handleRPC("workspace_acl", "team:manage"))
	h.mux.HandleFunc("/api/v2/workspace/branches", h.handleBranches)
	h.mux.HandleFunc("/api/v2/workspace/branches/current", h.handleCurrentBranch)
	h.mux.HandleFunc("/api/v2/workspace/menu-pins", h.handleMenuPins)
	return h
}

// WithFilesRoot sets the local drive attachments directory used to stream drive file downloads.
func (h *Handler) WithFilesRoot(dir string) *Handler {
	h.filesRoot = strings.TrimSpace(dir)
	return h
}

// WithCASRoot sets the base directory for per-organisation CAS repositories used for dual-read
// drive downloads (preferring verified CAS blobs, falling back to legacy filesRoot blobs).
func (h *Handler) WithCASRoot(dir string) *Handler {
	h.casRoot = strings.TrimSpace(dir)
	return h
}

// ServeHTTP dispatches /api/v2/workspace/* requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleSummary(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, h.now(), "")
	if !ok {
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var chats, notes erpwire.Selection
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		if actor.AuthorizeModule("chat", "access", h.now()) == nil {
			where, err := visibleChatFilter(ctx, actor, tx, "")
			if err != nil {
				return err
			}
			chats, txErr = tx.Select(ctx, rpcutil.OrgSelect("chat_messages", []string{"id", "org_id", "channel"}, actor, where, nil, 5, 0, true))
			if txErr != nil {
				return txErr
			}
		}
		notes, txErr = tx.Select(ctx, rpcutil.OrgSelect("notes", []string{"id", "org_id", "title"}, actor, nil, nil, 5, 0, true))
		return txErr
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"org_id":       actor.OrgID(),
		"org_name":     actor.OrgName(),
		"role":         actor.Role(),
		"chat_count":   chats.Total,
		"notes_count":  notes.Total,
		"recent_chats": chats.Rows,
		"recent_notes": notes.Rows,
	})
}

func (h *Handler) handleSelect(table string, cols []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		var where []erpwire.Predicate
		if q != "" && len(cols) > 2 {
			where = append(where, erpwire.Predicate{Column: cols[2], Op: erpwire.ILike, Value: "%" + q + "%"})
		}
		rpcutil.ReadList(w, r, h.store, h.resolve, h.now(), table, cols, where, nil, 100, 0, nil)
	}
}

func (h *Handler) handleRPC(rpcName string, capability erpwire.Capability) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ReadRPC(w, r, h.store, h.resolve, h.now(), rpcName, capability)
	}
}

type createNoteRequest struct {
	Title string `json:"title"`
	Tags  string `json:"tags"`
}

var noteColumns = []string{"id", "org_id", "title", "tags", "updated_at"}

func (h *Handler) handleNotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleSelect("notes", noteColumns)(w, r)
	case http.MethodPost:
		now := h.now()
		var req createNoteRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, now,
			"notes", noteColumns, nil, &req,
			func(_ erpwire.Actor) (erpwire.Row, error) {
				title, ok := rpcutil.CleanText(req.Title, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				tags, ok := rpcutil.CleanText(req.Tags, 200, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				return erpwire.Row{
					"title":      title,
					"tags":       tags,
					"updated_at": now.UTC().Format("2006-01-02"),
				}, nil
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}
