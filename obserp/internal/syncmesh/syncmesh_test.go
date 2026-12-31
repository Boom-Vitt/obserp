package syncmesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func TestZstdCBORWireReductionAndRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 15, 0, 0, time.UTC)
	records := make([]SyncRecord, 0, 150)
	for i := range 150 {
		records = append(records, SyncRecord{
			Entity:    "product",
			ID:        fmt.Sprintf("prod-%04d", i),
			OrgID:     "org-1",
			BranchID:  "branch-bkk-01",
			UpdatedAt: now.Unix(),
			Fields: map[string]any{
				"sku":          fmt.Sprintf("SKU-OBSERP-%04d", i),
				"display_name": "ตัวอย่างสินค้าและบริการคลินิก / Obserp Service Item",
				"price_satang": 149000 + i*100,
				"currency":     "THB",
				"category":     "aesthetics",
			},
		})
	}
	batch := PullChangesBatch{
		Version:        WireVersion,
		OrgID:          "org-1",
		Cursor:         42,
		LeaseExpiresAt: now.Add(DefaultLeaseTTL).Unix(),
		Changes:        records,
		Tombstones: []CryptoEraseTombstone{
			{OrgID: "org-1", EntityKind: "client", SubjectID: "cust-deleted", ErasedAt: now.Unix(), Nonce: "erase-1"},
		},
	}

	jsonBytes, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	wireBytes, err := EncodeBatch(batch)
	if err != nil {
		t.Fatalf("EncodeBatch failed: %v", err)
	}
	ratio := float64(len(jsonBytes)) / float64(len(wireBytes))
	t.Logf("sync wire size: JSON=%d bytes zstd+CBOR=%d bytes ratio=%.1fx", len(jsonBytes), len(wireBytes), ratio)
	if ratio < 5.0 {
		t.Fatalf("expected >=5x compression vs JSON, got %.2fx", ratio)
	}

	decoded, err := DecodeBatch(wireBytes)
	if err != nil {
		t.Fatalf("DecodeBatch failed: %v", err)
	}
	if decoded.Cursor != 42 || len(decoded.Changes) != 150 || len(decoded.Tombstones) != 1 {
		t.Fatalf("unexpected decoded batch metadata: cursor=%d changes=%d tombstones=%d",
			decoded.Cursor, len(decoded.Changes), len(decoded.Tombstones))
	}
}

func TestZstdDecompressionBombBlocked(t *testing.T) {
	// Compress 10 MiB of zeros (far above the 4 MiB uncompressed limit).
	zeros := make([]byte, 10*1024*1024)
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = enc.Write(zeros)
	_ = enc.Close()

	if _, err := DecodeBatch(buf.Bytes()); !errors.Is(err, ErrDecompressionBomb) {
		t.Fatalf("expected ErrDecompressionBomb on 10 MiB bomb, got %v", err)
	}
}

func TestSyncFirewallBlocksSOAPTaxIDAndForeignBranch(t *testing.T) {
	scope := DeviceScope{
		DeviceID:        "ipad-bkk-01",
		OrgID:           "org-1",
		UserID:          "user-1",
		AllowedBranches: []string{"branch-bkk"},
	}

	// #662 clinical SOAP fields and #773 tax_id/national_id must fail closed.
	badFields := []map[string]any{
		{"soap_note": "Patient headache"},
		{"subjective": "Chest pain"},
		{"assessment": "Migraine"},
		{"clinical_notes": "Private"},
		{"tax_id": "0105551234567"},
		{"national_id": "1100800123456"},
		{"nested": map[string]any{"vendor_tax_id": "0105550000001"}},
	}
	for _, fields := range badFields {
		rec := SyncRecord{
			Entity: "customer_card",
			ID:     "rec-1",
			OrgID:  "org-1",
			Fields: fields,
		}
		if err := ValidateRecord(rec); !errors.Is(err, ErrForbiddenSensitiveField) {
			t.Fatalf("firewall allowed forbidden fields %+v: err=%v", fields, err)
		}
	}

	if err := ValidateRecord(SyncRecord{
		Entity: "protected_clinical_values",
		ID:     "rec-2",
		OrgID:  "org-1",
		Fields: map[string]any{"ok": true},
	}); !errors.Is(err, ErrDisallowedEntity) {
		t.Fatalf("firewall allowed forbidden entity: %v", err)
	}

	filtered, err := FilterForDevice([]SyncRecord{
		{Entity: "pos_menu_item", ID: "ok-1", OrgID: "org-1", BranchID: "branch-bkk", Fields: map[string]any{"name": "Latte", "price_satang": 12000}},
		{Entity: "pos_menu_item", ID: "other-branch", OrgID: "org-1", BranchID: "branch-cnx", Fields: map[string]any{"name": "Tea"}},
		{Entity: "pos_menu_item", ID: "other-org", OrgID: "org-2", BranchID: "branch-bkk", Fields: map[string]any{"name": "Leak"}},
	}, scope)
	if err != nil || len(filtered) != 1 || filtered[0].ID != "ok-1" {
		t.Fatalf("FilterForDevice leaked cross-org or cross-branch record: filtered=%+v err=%v", filtered, err)
	}
}

func TestKeyLeaseAndEd25519IntentReplay(t *testing.T) {
	hubPub, hubPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	devPub, devPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dek := make([]byte, 32)
	wrapKey := make([]byte, 32)
	_, _ = rand.Read(dek)
	_, _ = rand.Read(wrapKey)

	now := time.Date(2026, 11, 25, 3, 15, 0, 0, time.UTC)
	scope := DeviceScope{
		DeviceID:        "iphone-pos-1",
		OrgID:           "org-1",
		UserID:          "user-1",
		AllowedBranches: []string{"branch-bkk"},
	}

	lease, err := IssueKeyLease(scope, dek, wrapKey, hubPriv, DefaultLeaseTTL, now)
	if err != nil {
		t.Fatalf("IssueKeyLease failed: %v", err)
	}
	unwrapped, err := ValidateAndUnwrapLease(lease, wrapKey, hubPub, now.Add(71*time.Hour))
	if err != nil || !bytes.Equal(unwrapped, dek) {
		t.Fatalf("ValidateAndUnwrapLease within 72h failed: err=%v", err)
	}
	if _, err := ValidateAndUnwrapLease(lease, wrapKey, hubPub, now.Add(73*time.Hour)); !errors.Is(err, ErrLeaseExpired) {
		t.Fatalf("expected ErrLeaseExpired past 72h, got %v", err)
	}

	tamperedLease := lease
	tamperedLease.AllowedBranches = []string{"branch-admin"}
	if _, err := ValidateAndUnwrapLease(tamperedLease, wrapKey, hubPub, now.Add(time.Hour)); !errors.Is(err, ErrLeaseInvalid) {
		t.Fatalf("expected ErrLeaseInvalid on tampered lease branch, got %v", err)
	}

	// Sender-constrained DPoP/Ed25519 intent execution + nonce replay prevention.
	exec := NewIntentExecutor()
	if err := exec.RegisterDevice(EnrolledDevice{Scope: scope, PublicKey: devPub}); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"item":"espresso","qty":2,"total_satang":24000}`)
	intent, err := SignIntent(SignedIntent{
		IntentID:  "int-1",
		DeviceID:  scope.DeviceID,
		OrgID:     scope.OrgID,
		BranchID:  "branch-bkk",
		Kind:      "pos_sale_draft",
		Nonce:     "nonce-12345678",
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Hour).Unix(),
	}, payload, devPriv)
	if err != nil {
		t.Fatal(err)
	}

	// Valid consumption succeeds once.
	if err := exec.VerifyAndConsume(intent, payload, now.Add(time.Minute)); err != nil {
		t.Fatalf("VerifyAndConsume failed: %v", err)
	}
	// Exact replay fails with ErrNonceReplay.
	if err := exec.VerifyAndConsume(intent, payload, now.Add(2*time.Minute)); !errors.Is(err, ErrNonceReplay) {
		t.Fatalf("expected ErrNonceReplay, got %v", err)
	}

	// Unauthorized branch fails closed.
	badBranch, _ := SignIntent(SignedIntent{
		IntentID:  "int-2",
		DeviceID:  scope.DeviceID,
		OrgID:     scope.OrgID,
		BranchID:  "branch-foreign",
		Kind:      "pos_sale_draft",
		Nonce:     "nonce-22345678",
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Hour).Unix(),
	}, payload, devPriv)
	if err := exec.VerifyAndConsume(badBranch, payload, now.Add(time.Minute)); !errors.Is(err, ErrBranchUnauthorized) {
		t.Fatalf("expected ErrBranchUnauthorized, got %v", err)
	}

	// Revoked device fails closed.
	exec.RevokeDevice(scope.DeviceID)
	validRevoked, _ := SignIntent(SignedIntent{
		IntentID:  "int-3",
		DeviceID:  scope.DeviceID,
		OrgID:     scope.OrgID,
		BranchID:  "branch-bkk",
		Kind:      "pos_sale_draft",
		Nonce:     "nonce-32345678",
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Hour).Unix(),
	}, payload, devPriv)
	if err := exec.VerifyAndConsume(validRevoked, payload, now.Add(time.Minute)); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("expected ErrDeviceRevoked, got %v", err)
	}
}
