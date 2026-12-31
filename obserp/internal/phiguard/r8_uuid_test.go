package phiguard

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type r8Execer struct{}

func (r8Execer) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return driver.RowsAffected(1), nil
}

type r8Tx struct{}

func (r8Tx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}
func (r8Tx) QueryRow(context.Context, string, ...any) pgx.Row { return r8Row{} }

type r8Row struct{}

func (r8Row) Scan(...any) error { return nil }

// r8: an org, user or note UUID the server issued is never read as a national ID on the write path, in
// every place that screens a write; patient data next to one still refuses.
func TestR8ServerUUIDNeverReadAsNationalID(t *testing.T) {
	const org = "abcdefa1-1017-4023-8700-abcdef012345" // "1-1017-4023-8700" is a checksum-valid 13-digit run
	const note = "0f1e2d3c-3109-9001-2345-3abcdefabcde"
	const digits = "65118700-abcd-4000-a000-0123456789ab" // r9: the reviewer's filename stem
	for _, id := range []string{org, note} {
		if Check(Field{Name: "x", Text: id}) == nil {
			t.Fatalf("fixture %s no longer looks like an ID to the bare check; the pass rows prove nothing", id)
		}
	}
	ctx := context.Background()
	places := map[string]func(t *testing.T, s string) error{
		"WriteFile data": func(t *testing.T, s string) error { return WriteFile(t.TempDir(), "f.json", []byte(s), 0o600) },
		"WriteFile name": func(t *testing.T, s string) error { return WriteFile(t.TempDir(), s+".md", []byte("ok"), 0o600) },
		"WriteDerived":   func(t *testing.T, s string) error { return WriteDerived(t.TempDir(), "f.png", []byte{1}, 0o600, s) },
		"AppendFile":     func(t *testing.T, s string) error { return AppendFile(t.TempDir(), "a.log", []byte(s), 0o600) },
		"Exec": func(_ *testing.T, s string) error {
			_, err := Exec(ctx, r8Execer{}, "insert into n values ($1)", s)
			return err
		},
		"ExecPG": func(_ *testing.T, s string) error {
			_, err := ExecPG(ctx, r8Tx{}, "insert into n values ($1)", s)
			return err
		},
		"ExecPG with ids": func(_ *testing.T, s string) error { _, err := ExecPG(ctx, r8Tx{}, "q", org, s, note); return err },
		"QueryRowPG": func(_ *testing.T, s string) error {
			return QueryRowPG(ctx, r8Tx{}, "insert returning id", org, s, note).Scan()
		},
		"Send": func(_ *testing.T, s string) error { return Send(io.Discard, []byte(s)) },
	}
	pass := []string{
		org,
		note,
		org + " " + note,
		`{"org_id":"` + org + `","note_id":"` + note + `","uploader_id":"` + org + `"}`,
		"บันทึกของ " + org + " เรียบร้อย",
		"ราคา 1,250.50 บาท",
		// r9: a UUID whose groups are digits, with no label before it.
		digits,
		`{"note_id":"` + digits + `"}`,
		"abcdefa1-abcd-4000-a000-012345678901",
	}
	refuse := []string{
		"3109900123453",
		"HN 651187",
		org + " HN 651187",
		"HN " + org + " 651187",
		org + " 3109900123453 " + note,
		`{"org_id":"` + org + `","citizen":"3-1099-00123-45-3"}`,
		"เลขบัตร 3109900123453 ของ " + note,
		// r9 class B: caller text shaped like a UUID still reads as what it says.
		"HN " + digits,
		"HN " + digits + ".txt",
		"HN:" + digits,
		"เลขที่ HN " + digits,
	}
	for name, place := range places {
		for i, s := range pass {
			if err := place(t, s); err != nil {
				t.Errorf("%s pass[%d] %.60q: %v", name, i, s, err)
			}
		}
		for i, s := range refuse {
			if err := place(t, s); !errors.Is(err, ErrBlocked) {
				t.Errorf("%s refuse[%d] %.60q: got %v", name, i, s, err)
			}
		}
	}
}
