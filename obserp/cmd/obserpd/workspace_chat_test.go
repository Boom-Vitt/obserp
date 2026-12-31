package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

func TestWorkspaceChatCompatExactRoom(t *testing.T) {
	actor := compatTestActor(t, time.Now(), "chat:access", "chat:create")
	ctx := context.Background()
	room, other := uuid.NewString(), uuid.NewString()
	write := func(rec *recordingStore, row erpwire.Row) error {
		return newPGCompatStore(rec).Write(ctx, actor, func(tx erpwire.WriteTx) error {
			rows, err := tx.Insert(ctx, erpwire.Insert{Table: "chat_messages", Rows: []erpwire.Row{row}, Returning: []string{"id", "channel_id", "author_id", "body"}})
			if err == nil && (len(rows) != 1 || rows[0]["channel_id"] != room || rows[0]["author_id"] != actor.UserID()) {
				t.Fatalf("incorrect receipt %v", rows)
			}
			return err
		})
	}
	rec := &recordingStore{
		selectRows: []erpwire.Row{{"id": other, "kind": "private", "name": room}},
		insertRows: []erpwire.Row{{"id": uuid.NewString(), "channel_id": room, "author_id": actor.UserID(), "body": "hello"}},
	}
	if err := write(rec, erpwire.Row{"channel_id": room, "author_id": other, "org_id": other, "body": "hello"}); err != nil {
		t.Fatal(err)
	}
	want := []erpwire.Row{{"channel_id": room, "author_id": actor.UserID(), "org_id": actor.OrgID(), "body": "hello"}}
	if !reflect.DeepEqual(rec.lastInsert.Rows, want) || rec.lastCommandName != "" || rec.lastSelect.Table != "" {
		t.Fatalf("explicit ID was re-resolved: %+v", rec)
	}
	for _, row := range []erpwire.Row{
		{"channel_id": nil}, {"channel_id": ""}, {"channel_id": "unknown"}, {"channel_id": room, "channel": "general"}, {"channel": room},
	} {
		rec := &recordingStore{}
		if err := write(rec, row); !errors.Is(err, erpwire.ErrBadArguments) || rec.lastCommandName != "" || rec.lastInsert.Table != "" {
			t.Errorf("bad channel %v: %v %+v", row, err, rec)
		}
	}
	for _, kind := range []string{"group", "private"} {
		rec := &recordingStore{selectRows: []erpwire.Row{{"id": room, "kind": kind, "name": "Ops", "archived": false}}}
		if err := write(rec, erpwire.Row{"channel": "Ops", "body": "hidden"}); !errors.Is(err, erpwire.ErrNotFound) || rec.lastCommandName != "" || rec.lastInsert.Table != "" {
			t.Errorf("private room selected by label: %v %+v", err, rec)
		}
	}
}
