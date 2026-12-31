package harnessdb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/vfs"
)

// MemoryRecord represents one FTS5-indexed harness memory document.
type MemoryRecord struct {
	ID        string
	OrgID     string
	Title     string
	Body      string
	CreatedAt string
}

// DB wraps a single-process encrypted SQLite database protected at rest by 4 KB Page-AEAD.
type DB struct {
	sqlDB   *sql.DB
	vfsName string
	aeadVFS *aeadVFS
}

// Open mounts a 4 KB Page-AEAD VFS instance and opens path in exclusive WAL mode.
func Open(path string, masterKey []byte) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("harnessdb: database path required")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	avfs, err := newAEADVFS(masterKey)
	if err != nil {
		return nil, err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		clear(avfs.masterKey)
		return nil, err
	}
	vfsName := "obserp_aead_" + hex.EncodeToString(suffix[:])
	vfs.Register(vfsName, avfs)

	u := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absPath),
		RawQuery: "vfs=" + url.QueryEscape(vfsName),
	}).String()
	db, err := driver.Open(u, fts5.Register)
	if err != nil {
		vfs.Unregister(vfsName)
		clear(avfs.masterKey)
		return nil, err
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		`PRAGMA locking_mode = EXCLUSIVE`,
		`PRAGMA page_size = 4096`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA secure_delete = ON`,
		`PRAGMA foreign_keys = ON`,
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			vfs.Unregister(vfsName)
			clear(avfs.masterKey)
			return nil, err
		}
	}

	schema := []string{
		`CREATE TABLE IF NOT EXISTS harness_memories (
			id TEXT PRIMARY KEY,
			org_id TEXT NOT NULL,
			title TEXT NOT NULL,
			body TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
		)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS harness_fts USING fts5(id UNINDEXED, title, body)`,
	}
	for _, stmt := range schema {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			vfs.Unregister(vfsName)
			clear(avfs.masterKey)
			return nil, err
		}
	}

	return &DB{sqlDB: db, vfsName: vfsName, aeadVFS: avfs}, nil
}

// SaveMemory atomically writes rec into harness_memories and its FTS5 index.
func (d *DB) SaveMemory(ctx context.Context, rec MemoryRecord) error {
	if rec.ID == "" || rec.OrgID == "" {
		return errors.New("harnessdb: memory ID and OrgID required")
	}
	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := phiguard.GatedExec(ctx, tx,
		`INSERT INTO harness_memories(id, org_id, title, body) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET org_id=excluded.org_id, title=excluded.title, body=excluded.body`,
		rec.ID, rec.OrgID, rec.Title, rec.Body,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM harness_fts WHERE id = ?`, rec.ID); err != nil {
		return err
	}
	if _, err := phiguard.GatedExec(ctx, tx, `INSERT INTO harness_fts(id, title, body) VALUES (?, ?, ?)`, rec.ID, rec.Title, rec.Body); err != nil {
		return err
	}
	return tx.Commit()
}

// SearchFTS executes a parameterized FTS5 MATCH query within orgID.
func (d *DB) SearchFTS(ctx context.Context, orgID, query string, limit int) ([]MemoryRecord, error) {
	return d.SearchFTSPage(ctx, orgID, query, limit, 0)
}

// SearchFTSPage provides stable pages for callers that resolve candidate IDs under live ERP row policies.
func (d *DB) SearchFTSPage(ctx context.Context, orgID, query string, limit, offset int) ([]MemoryRecord, error) {
	if orgID == "" || strings.TrimSpace(query) == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// Quote query as a phrase/token search to prevent raw FTS5 syntax injection.
	safeQuery := `"` + strings.ReplaceAll(strings.TrimSpace(query), `"`, `""`) + `"`
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT m.id, m.org_id, m.title, m.body, m.created_at
		FROM harness_fts f
		JOIN harness_memories m ON m.id = f.id
		WHERE m.org_id = ? AND harness_fts MATCH ?
		ORDER BY f.rowid LIMIT ? OFFSET ?`, orgID, safeQuery, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemoryRecord
	for rows.Next() {
		var r MemoryRecord
		if err := rows.Scan(&r.ID, &r.OrgID, &r.Title, &r.Body, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteMemory removes rec from both harness_memories and harness_fts (scrubbed via secure_delete).
func (d *DB) DeleteMemory(ctx context.Context, orgID, id string) error {
	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM harness_memories WHERE org_id = ? AND id = ?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM harness_fts WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteByOrgPrefix removes all memories and FTS5 entries whose org_id starts with orgPrefix.
// Callers must pass a scoped namespace prefix ending in ":" (and for bot_mem:, at least
// "bot_mem:<org>:<bot>:") so an empty or broad prefix can never wipe unrelated entries.
func (d *DB) DeleteByOrgPrefix(ctx context.Context, orgPrefix string) error {
	prefix := strings.TrimSpace(orgPrefix)
	if prefix == "" || !strings.HasSuffix(prefix, ":") || strings.ContainsAny(prefix, "%*?") {
		return errors.New("harnessdb: valid scoped org prefix required")
	}
	parts := strings.Split(strings.TrimSuffix(prefix, ":"), ":")
	if len(parts) < 2 || slices.Contains(parts, "") {
		return errors.New("harnessdb: scoped org prefix must contain non-empty segments")
	}
	if parts[0] == "bot_mem" && len(parts) < 3 {
		return errors.New("harnessdb: bot_mem prefix must include org and bot id")
	}
	// Exact lexicographic upper bound for prefix ending in ':' (0x3a -> ';' 0x3b), avoiding LIKE wildcards.
	upper := prefix[:len(prefix)-1] + ";"
	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM harness_fts WHERE id IN (SELECT id FROM harness_memories WHERE org_id >= ? AND org_id < ?)`,
		prefix, upper,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM harness_memories WHERE org_id >= ? AND org_id < ?`,
		prefix, upper,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// Checkpoint flushes WAL pages into the main encrypted DB file.
func (d *DB) Checkpoint(ctx context.Context) error {
	_, err := d.sqlDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Close closes SQLite, unregisters the transient VFS, and zeroes key material.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	err := d.sqlDB.Close()
	vfs.Unregister(d.vfsName)
	if d.aeadVFS != nil {
		clear(d.aeadVFS.masterKey)
	}
	return err
}
