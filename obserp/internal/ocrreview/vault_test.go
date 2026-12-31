package ocrreview

import (
	"encoding/json"
	"testing"
	"time"
)

func TestVaultBindsSnapshotsToActorAndExpiryAndCopiesBytes(t *testing.T) {
	v := &Vault{}
	org, user := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	now := time.Now()
	snapshot := json.RawMessage(`{"value":"original"}`)
	token, err := v.Issue(org, user, snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	snapshot[2] = 'x'
	if string(v.Read(token, org, user, now)) != `{"value":"original"}` || v.Read(token, user, org, now) != nil {
		t.Fatal("snapshot ownership or original bytes changed")
	}
	read := v.Read(token, org, user, now)
	read[2] = 'x'
	if string(v.Read(token, org, user, now)) != `{"value":"original"}` {
		t.Fatal("read mutated snapshot")
	}
	for range 100 {
		if _, err := v.Issue(org, user, json.RawMessage(`{}`), now); err != nil {
			t.Fatal(err)
		}
	}
	if v.Read(token, org, user, now) != nil || len(v.entries) != 100 {
		t.Fatal("oldest entry was not evicted")
	}
	if v.Read(token, org, user, now.Add(time.Hour)) != nil {
		t.Fatal("expired entry remained available")
	}
	active, err := v.Issue(org, user, json.RawMessage(`{}`), now)
	if err != nil || v.Read(active, org, user, now.Add(31*time.Minute)) != nil {
		t.Fatal("active snapshot did not expire")
	}
}

func TestVaultRemovesIdleExpiredSnapshot(t *testing.T) {
	v := &Vault{}
	key, err := v.Issue("11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", json.RawMessage(`{"value":"synthetic"}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	v.entries[key].timer.Reset(time.Millisecond)
	v.mu.Unlock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		v.mu.Lock()
		remaining := len(v.entries)
		v.mu.Unlock()
		if remaining == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("idle snapshot was not removed by expiry timer")
}
