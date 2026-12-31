package ocrreview

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

type entry struct {
	org, user string
	snapshot  json.RawMessage
	expires   time.Time
	sequence  uint64
	timer     *time.Timer
}
type Vault struct {
	mu       sync.Mutex
	entries  map[string]entry
	sequence uint64
}

var Default = &Vault{}

func (v *Vault) Issue(org, user string, snapshot json.RawMessage, now time.Time) (string, error) {
	if uuid.Validate(org) != nil || uuid.Validate(user) != nil || !json.Valid(snapshot) || len(snapshot) > 200_000 {
		return "", errors.New("Invalid OCR review snapshot")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.entries == nil {
		v.entries = map[string]entry{}
	}
	for key, item := range v.entries {
		if item.expires.Before(now) {
			item.timer.Stop()
			delete(v.entries, key)
		}
	}
	if len(v.entries) >= 100 {
		oldest := ""
		var sequence uint64
		for key, item := range v.entries {
			if oldest == "" || item.sequence < sequence {
				oldest, sequence = key, item.sequence
			}
		}
		v.entries[oldest].timer.Stop()
		delete(v.entries, oldest)
	}
	v.sequence++
	key := token.String()
	timer := time.AfterFunc(30*time.Minute, func() { v.mu.Lock(); defer v.mu.Unlock(); delete(v.entries, key) })
	v.entries[key] = entry{org: org, user: user, snapshot: append(json.RawMessage{}, snapshot...), expires: now.Add(30 * time.Minute), sequence: v.sequence, timer: timer}
	return token.String(), nil
}

func (v *Vault) Read(token, org, user string, now time.Time) json.RawMessage {
	v.mu.Lock()
	defer v.mu.Unlock()
	item, ok := v.entries[token]
	if !ok || item.org != org || item.user != user {
		return nil
	}
	if item.expires.Before(now) {
		item.timer.Stop()
		delete(v.entries, token)
		return nil
	}
	return append(json.RawMessage{}, item.snapshot...)
}
