// Package gworkspace integrates obserp with a hospital's Google Workspace
// without sending patient data across the border: an outbound Zero-PHI DLP
// guard, a TLS-only SMTP relay client, and Directory API auto-offboarding.
// Nothing here requests a restricted Gmail or Drive scope.
package gworkspace

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AuditEvent mirrors the public.security_events columns (docs/SECURITY_EVENTS.md).
// Meta carries rule names and counters only, never payload text.
type AuditEvent struct {
	At         time.Time         `json:"at"`
	OrgID      string            `json:"org_id,omitempty"`
	Source     string            `json:"source"`
	Event      string            `json:"event"`
	Outcome    string            `json:"outcome"`
	ActorID    string            `json:"actor_id,omitempty"`
	TargetType string            `json:"target_type,omitempty"`
	TargetID   string            `json:"target_id,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
}

// AuditSink receives security events from the DLP guard and the offboarding sync.
type AuditSink interface {
	RecordSecurityEvent(ctx context.Context, ev AuditEvent) error
}

const auditRecentCap = 100

// ErrAuditChainBroken reports an audit file whose hash chain no longer verifies.
var ErrAuditChainBroken = errors.New("gworkspace: audit log hash chain is broken")

// AuditLog is an append-only AuditSink for a single writer. With a path it
// writes one JSON line per event, each carrying the SHA-256 of the line
// before it, so an entry edited or removed from the middle is detectable
// with VerifyAuditLog. Cutting entries off the end, or deleting the file,
// is only detectable against a Head recorded somewhere else. With an empty
// path it only keeps the most recent events in memory (fixture mode, tests).
type AuditLog struct {
	mu     sync.Mutex
	path   string
	prev   string
	count  int
	recent []AuditEvent
}

type auditLine struct {
	Prev  string          `json:"prev"`
	Hash  string          `json:"hash"`
	Event json.RawMessage `json:"event"`
}

func chainHash(prev string, event []byte) string {
	sum := sha256.Sum256(append([]byte(prev+"\n"), event...))
	return hex.EncodeToString(sum[:])
}

// OpenAuditLog opens (or creates) the chained log at path and refuses to
// extend a chain that no longer verifies.
func OpenAuditLog(path string) (*AuditLog, error) {
	l := &AuditLog{path: path}
	if path == "" {
		return l, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	n, last, err := verifyAuditFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l.prev, l.count = last, n
	return l, nil
}

// VerifyAuditLog walks the hash chain and returns the number of valid entries.
func VerifyAuditLog(path string) (int, error) {
	n, _, err := verifyAuditFile(path)
	return n, err
}

func verifyAuditFile(path string) (n int, last string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var line auditLine
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Prev != last || line.Hash != chainHash(last, line.Event) {
			return n, last, fmt.Errorf("%w at entry %d", ErrAuditChainBroken, n+1)
		}
		last = line.Hash
		n++
	}
	return n, last, sc.Err()
}

// RecordSecurityEvent appends ev. A write failure is returned, never swallowed.
func (l *AuditLog) RecordSecurityEvent(_ context.Context, ev AuditEvent) error {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	ev.At = ev.At.UTC()
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.path != "" {
		hash := chainHash(l.prev, raw)
		line, err := json.Marshal(auditLine{Prev: l.prev, Hash: hash, Event: raw})
		if err != nil {
			return err
		}
		f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		before, err := f.Stat()
		if err == nil {
			if _, err = f.Write(append(line, '\n')); err == nil {
				err = f.Sync()
			}
			if err != nil {
				// A torn line would break the chain for every later entry.
				_ = f.Truncate(before.Size())
			}
		}
		_ = f.Close() // the entry is already synced, or already rolled back
		if err != nil {
			return err
		}
		l.prev = hash
	}
	l.count++
	l.recent = append(l.recent, ev)
	if len(l.recent) > auditRecentCap {
		l.recent = l.recent[len(l.recent)-auditRecentCap:]
	}
	return nil
}

// Head returns the number of entries and the hash of the newest one. Record
// both outside this machine (a backup report, a SIEM) to be able to show
// later that nothing was cut off the end.
func (l *AuditLog) Head() (entries int, hash string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.count, l.prev
}

// Recent returns a copy of the most recent events, oldest first.
func (l *AuditLog) Recent() []AuditEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]AuditEvent(nil), l.recent...)
}
