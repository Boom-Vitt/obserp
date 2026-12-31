package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

type DriveUpload struct {
	Name, MIME string
	Data       []byte
}
type DriveScanner func(http.ResponseWriter, *http.Request, erpwire.Actor) (DriveUpload, bool)

func (h *Handler) WithDriveScanner(scan DriveScanner) *Handler {
	h.scanDrive = scan
	return h
}

type meetingInput struct {
	Title  string `json:"title"`
	Room   string `json:"room_name"`
	Starts string `json:"starts_at"`
	Ends   string `json:"ends_at"`
}

func (m meetingInput) fields() (erpwire.Row, error) {
	title, ok := rpcutil.CleanText(m.Title, 200, true)
	room, valid := rpcutil.CleanText(m.Room, 120, false)
	starts, a := time.Parse(time.RFC3339, m.Starts)
	ends, b := time.Parse(time.RFC3339, m.Ends)
	if !ok || !valid || a != nil || b != nil || !ends.After(starts) || starts.Year() < 1 ||
		phiguard.Check(phiguard.Field{Name: "meeting", Text: title + "\n" + room}) != nil {
		return nil, erpwire.ErrBadArguments
	}
	return erpwire.Row{"title": title, "room_name": room, "scheduled_start": starts.UTC().Format(time.RFC3339), "scheduled_end": ends.UTC().Format(time.RFC3339),
		"scheduled_date": starts.In(time.FixedZone("ICT", 7*60*60)).Format(time.DateOnly)}, nil
}

func validFileLabel(name string) bool {
	return name != "" && len(name) <= 255 && name == strings.TrimSpace(name) && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0 &&
		phiguard.CheckName(name) == nil
}

// Keep list and download on their existing read paths. All changes require
// a live module grant, as well as the row policies inside Store.Write.
func (h *Handler) editable(module string, read http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && read != nil {
			read(w, r)
			return
		}
		id := r.PathValue("id")
		action := "create"
		if id != "" {
			if !rpcutil.RequireMethod(w, r, http.MethodPatch, http.MethodDelete) {
				return
			}
			if !isLowerUUID(id) {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
			action = "edit"
			if r.Method == http.MethodDelete {
				action = "delete"
			}
		} else if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		now := h.now()
		ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "record:write")
		if !ok {
			return
		}
		site := actor.SiteSelection()
		if actor.AuthorizeModule(module, action, now) != nil || site.State == erpwire.SiteRevoked ||
			(site.Site != "" && actor.AuthorizeScope(module, action, site.Site, "", now) != nil) ||
			(site.Site == "" && len(site.Eligible) > 0 && actor.AuthorizeOrgWide(module, action, "", now) != nil) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		store, ok := h.store.(erpwire.Store)
		if !ok {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		table := "video_meetings"
		values := erpwire.Row{}
		where := []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}, {Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}}
		if module == "drive" {
			table = "drive_files"
			where = append(where, erpwire.Predicate{Column: "trashed_at", Op: erpwire.Is, Value: nil})
			switch action {
			case "create":
				if h.scanDrive == nil || h.casRoot == "" {
					rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
					return
				}
				upload, ok := h.scanDrive(w, r, actor)
				if !ok {
					return
				}
				if !validFileLabel(upload.Name) || !allowedDriveContentTypes[upload.MIME] || len(upload.Data) == 0 {
					rpcutil.WriteJSON(w, 422, map[string]string{"error": "unsafe_or_unsupported_file"})
					return
				}
				h.addDriveFile(ctx, w, store, actor, upload)
				return
			case "edit":
				var label struct {
					Name     string `json:"name"`
					Previous string `json:"previous_name"`
				}
				if rpcutil.DecodeJSON(r, 2048, &label) != nil || !validFileLabel(label.Name) || label.Previous == "" || !strings.EqualFold(filepath.Ext(label.Name), filepath.Ext(label.Previous)) {
					rpcutil.WriteError(w, erpwire.ErrBadArguments)
					return
				}
				where = append(where, erpwire.Predicate{Column: "name", Op: erpwire.Equal, Value: label.Previous})
				values["name"] = label.Name
			case "delete":
				values["trashed_at"] = now.UTC().Format(time.RFC3339Nano)
			}
		} else {
			where = append(where, erpwire.Predicate{Column: "status", Op: erpwire.Equal, Value: "scheduled"})
			if action == "delete" {
				values["status"] = "cancelled"
			} else {
				var req meetingInput
				if rpcutil.DecodeJSON(r, 4096, &req) != nil {
					rpcutil.WriteError(w, erpwire.ErrBadArguments)
					return
				}
				fields, err := req.fields()
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				values = fields
				if action == "create" {
					values["org_id"] = actor.OrgID()
					values["organizer_id"] = actor.UserID()
					values["allow_recording"] = false
				}
			}
			if action != "create" {
				updated := r.Header.Get("X-Record-Updated-At")
				if _, err := time.Parse(time.RFC3339Nano, updated); err != nil {
					rpcutil.WriteError(w, erpwire.ErrBadArguments)
					return
				}
				where = append(where, erpwire.Predicate{Column: "updated_at", Op: erpwire.Equal, Value: updated})
				values["updated_at"] = now.UTC().Format(time.RFC3339Nano)
			}
		}
		var saved erpwire.Row
		err := store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			var rows []erpwire.Row
			var err error
			if action == "create" {
				rows, err = tx.Insert(ctx, erpwire.Insert{Table: table, Rows: []erpwire.Row{values}, Returning: []string{"id"}})
			} else {
				rows, err = tx.Update(ctx, table, values, where, []string{"id"})
			}
			if err != nil {
				return err
			}
			if len(rows) != 1 {
				return erpwire.ErrNotFound
			}
			saved = rows[0]
			return nil
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		code := http.StatusOK
		if action == "create" {
			code = http.StatusCreated
		}
		rpcutil.WriteJSON(w, code, map[string]any{"item": saved})
	}
}

func (h *Handler) addDriveFile(ctx context.Context, w http.ResponseWriter, store erpwire.Store, actor erpwire.Actor, f DriveUpload) {
	version := uuid.NewString()
	var id string
	err := store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		raw, err := tx.Command(ctx, "workspace_drive_commit", erpwire.Row{
			"p_org": actor.OrgID(), "p_name": f.Name, "p_version": version, "p_type": f.MIME, "p_size": int64(len(f.Data)), "p_sha256": fmt.Sprintf("%x", sha256.Sum256(f.Data)),
		})
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, &id) != nil || !isLowerUUID(id) {
			return erpwire.ErrAuthUnavailable
		}
		// Commit the metadata only after the exact version is readable from CAS.
		return cas.PutOrgBlob(ctx, h.casRoot, actor.OrgID(), "drive/"+id+"/"+version, f.Data)
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, 201, map[string]any{"item": erpwire.Row{"id": id, "name": f.Name}})
}
