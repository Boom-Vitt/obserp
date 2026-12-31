package phiguard_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// recorder stands in for *sql.DB and *sql.Tx and remembers whether anything reached it.
type recorder struct{ calls int }

func (r *recorder) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	r.calls++
	return nil, nil
}

func (r *recorder) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	r.calls++
	return nil, nil
}

// Exec and QueryRow make recorder a pgx transaction too.
func (r *recorder) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	r.calls++
	return pgconn.CommandTag{}, nil
}

func (r *recorder) QueryRow(context.Context, string, ...any) pgx.Row {
	r.calls++
	return nil
}

// columns splits a labelled row at its first space or break, as a writer that stores a label and its
// value in two columns would. A number alone is not split: digits in two cells stay apart by design.
func columns(text string) []any {
	if i := strings.IndexAny(text, " \n\r\t"); i > 0 && strings.ContainsFunc(text[:i], unicode.IsLetter) {
		return []any{text[:i], strings.TrimSpace(text[i:])}
	}
	return []any{text}
}

func args(cols []any) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.(string)
	}
	return out
}

// D3h: every guarded save and send refuses each blocked corpus row in every place a row can sit
// (file name, file bytes, SQL value, values in two columns, request URL and body, JSON body, process
// argument, model prompt) and nothing reaches the disk, database, network or process.
func TestGuardedAPIRefusesEveryBlockedRow(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, row := range phiguardtest.Blocked() {
		text := row.Text
		jsonBody, _ := json.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": text}}})
		db := &recorder{}
		called := false
		attempts := map[string]error{
			"WriteFile name": phiguard.WriteFile(dir, strings.ReplaceAll(text, "/", "_")+".txt", []byte("ok"), 0o600),
			"WriteFile data": phiguard.WriteFile(dir, "data.txt", []byte(text), 0o600),
			"WriteDerived":   phiguard.WriteDerived(dir, "page.png", []byte{0x89, 'P', 'N', 'G'}, 0o600, text),
			"AppendFile":     phiguard.AppendFile(dir, "log.jsonl", []byte(text+"\n"), 0o600),
			"symlink target": phiguard.SymlinkInNewDir(dir, "models", text, "chat"),
			"symlink alias":  phiguard.SymlinkInNewDir(dir, "models", "model", text),
			"MkdirAll":       phiguard.MkdirAll(dir, strings.ReplaceAll(text, "\n", " "), 0o700),
			"Rename":         phiguard.Rename(dir, "missing", strings.ReplaceAll(text, "/", "_")),
			"Command":        errOf(phiguard.Command(ctx, "/Users/x", "true", "--input", text)),
			"Command split":  errOf(phiguard.Command(ctx, "/Users/x", "true", args(columns(text))...)),
			"JailCommand":    errOf(phiguard.JailCommand(ctx, osjail.Policy{}, "/Users/x", "/usr/bin/true", "-c", text)),
			"QueryRowPG":     phiguard.QueryRowPG(ctx, db, "INSERT INTO t(a) VALUES($1) RETURNING id", text).Scan(),
			"Do": phiguard.Do([]string{"system", text}, func() error {
				called = true
				return nil
			}),
		}
		_, attempts["Exec"] = phiguard.Exec(ctx, db, "INSERT INTO t(a) VALUES(?)", text)
		_, attempts["Exec columns"] = phiguard.Exec(ctx, db, "INSERT INTO t(a,b) VALUES(?,?)", columns(text)...)
		_, attempts["Exec bytes"] = phiguard.Exec(ctx, db, "INSERT INTO t(a) VALUES(?)", []byte(text))
		_, attempts["GatedExec"] = phiguard.GatedExec(phiguard.Gate(ctx), db, "INSERT INTO t(a) VALUES(?)", text)
		_, attempts["ExecPG"] = phiguard.ExecPG(ctx, db, "INSERT INTO t(a,b) VALUES($1,$2)", columns(text)...)
		_, attempts["Query"] = phiguard.Query(ctx, db, "INSERT INTO t(a) VALUES(?) RETURNING id", text)
		attempts["QueryRow"] = phiguard.QueryRow(ctx, db, "INSERT INTO t(a) VALUES(?) RETURNING id", text).Scan()
		_, attempts["NewRequest body"] = phiguard.NewRequest(ctx, "POST", "http://127.0.0.1:1/v1/chat", []byte(text))
		_, attempts["NewRequest json"] = phiguard.NewRequest(ctx, "POST", "http://127.0.0.1:1/v1/chat", jsonBody)
		_, attempts["NewRequest url"] = phiguard.NewRequest(ctx, "GET", "http://127.0.0.1:1/search?q="+url.QueryEscape(text), nil)
		_, attempts["Call"] = phiguard.Call([]string{text}, func() (string, error) {
			called = true
			return "", nil
		})
		for where, err := range attempts {
			if !errors.Is(err, phiguard.ErrBlocked) {
				t.Errorf("%s: %s passed (err %v)", where, row.Name, err)
			}
		}
		if db.calls != 0 || called {
			t.Errorf("%s reached the database or the callback", row.Name)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("refused rows left files behind: %v", left)
	}
}

// Must pass: allowed rows, everyday row values, base64 images in a request body and a temp folder whose
// digits would join into an ID if the store root were screened.
func TestGuardedAPIPassesAllowedRows(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "1341766125", "005")
	for _, row := range phiguardtest.Allowed() {
		db := &recorder{}
		if err := phiguard.WriteFile(dir, "out.txt", []byte(row.Text), 0o600); err != nil {
			t.Errorf("WriteFile %s: %v", row.Name, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "out.txt")); string(got) != row.Text {
			t.Errorf("WriteFile %s wrote %q", row.Name, got)
		}
		if _, err := phiguard.Exec(ctx, db, "INSERT INTO t(a,b) VALUES(?,?)", "note", row.Text); err != nil || db.calls != 1 {
			t.Errorf("Exec %s: %v, %d calls", row.Name, err, db.calls)
		}
		if _, err := phiguard.NewRequest(ctx, "POST", "http://127.0.0.1:1/v1/chat", []byte(row.Text)); err != nil {
			t.Errorf("NewRequest %s: %v", row.Name, err)
		}
		if _, err := phiguard.Call([]string{row.Text}, func() (int, error) { return 1, nil }); err != nil {
			t.Errorf("Call %s: %v", row.Name, err)
		}
		if _, err := phiguard.GatedExec(phiguard.Gate(ctx), db, "INSERT INTO t(a) VALUES(?)", row.Text); err != nil {
			t.Errorf("GatedExec %s: %v", row.Name, err)
		}
		if _, err := phiguard.ExecPG(ctx, db, "INSERT INTO t(a) VALUES($1)", row.Text); err != nil || db.calls != 3 {
			t.Errorf("ExecPG %s: %v, %d calls", row.Name, err, db.calls)
		}
		jail := osjail.Policy{DenyPaths: []string{"/private/var/empty"}}
		if _, err := phiguard.JailCommand(ctx, jail, dir, "/usr/bin/true", "-c", row.Text); err != nil {
			t.Errorf("JailCommand %s: %v", row.Name, err)
		}
	}
	db := &recorder{}
	if _, err := phiguard.Exec(ctx, db, "INSERT INTO t VALUES(?,?,?,?,?,?)", "node-12", "เอกสาร", 3, 0.5,
		time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC), phiguard.Opaque([]byte("HN 651187 inside an embedding blob"))); err != nil {
		t.Errorf("everyday row with an opaque blob: %v", err)
	}
	img := make([]byte, 1<<20)
	rand.New(rand.NewSource(12)).Read(img)
	b64 := base64.StdEncoding.EncodeToString(img)
	for _, body := range []string{
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + b64 + `"}}]}]}`,
		`{"model":"ocr","prompt":"Read this page","images":["` + b64 + `"]}`,
	} {
		if _, err := phiguard.NewRequest(ctx, "POST", "http://127.0.0.1:1/api/generate", []byte(body)); err != nil {
			t.Errorf("image body refused: %v", err)
		}
	}
	if _, err := phiguard.Command(ctx, dir, "true", filepath.Join(dir, "model.bin"), filepath.Join(os.TempDir(), "TestX1341766125", "005", "m")); err != nil {
		t.Errorf("absolute path argument refused: %v", err)
	}
	ungated := &recorder{}
	if _, err := phiguard.GatedExec(ctx, ungated, "INSERT INTO t(a) VALUES(?)", phiguardtest.Blocked()[0].Text); err != nil || ungated.calls != 1 {
		t.Errorf("GatedExec on an ungated context screened its row: %v, %d calls", err, ungated.calls)
	}
	if err := phiguard.MkdirAll(dir, "media/ab", 0o700); err != nil {
		t.Errorf("MkdirAll: %v", err)
	}
	if err := phiguard.Rename(dir, "out.txt", "media/ab/out.txt"); err != nil {
		t.Errorf("Rename: %v", err)
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestSymlinkInNewDir(t *testing.T) {
	root := t.TempDir()
	if err := phiguard.SymlinkInNewDir(root, "models", "model", "../outside"); !errors.Is(err, os.ErrInvalid) {
		t.Fatal(err)
	}
	if err := phiguard.SymlinkInNewDir(root, "models", "model", "chat"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(root, "models", "chat")); err != nil || got != "model" {
		t.Fatal(got, err)
	}
	if err := phiguard.SymlinkInNewDir(root, "models", "model", "second"); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
}
