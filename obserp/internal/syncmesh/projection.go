// Package syncmesh implements obserp's zstd+CBOR binary synchronization codec,
// strict #662/#773/branch privacy firewall, 72h hardware-wrapped key lease,
// CryptoErase tombstones, and DPoP/Ed25519 offline intent executor.
package syncmesh

import (
	"errors"
	"slices"
	"strings"
)

var (
	// ErrDisallowedEntity rejects sync entities outside the offline-safe allowlist.
	ErrDisallowedEntity = errors.New("syncmesh: entity is not allowlisted for mobile sync")
	// ErrForbiddenSensitiveField blocks #662 clinical SOAP notes and #773 tax/national IDs.
	ErrForbiddenSensitiveField = errors.New("syncmesh: record contains protected #662 clinical or #773 tax/national ID field")
)

var allowedSyncEntities = map[string]struct{}{
	"product":          {},
	"customer_card":    {},
	"appointment_slot": {},
	"approval_summary": {},
	"pos_menu_item":    {},
	"crypto_erase":     {},
}

// Blocked field markers from #662 (clinical SOAP notes) and #773 (protected tax/national IDs).
var forbiddenFieldMarkers = []string{
	"soap",
	"subjective",
	"objective",
	"assessment",
	"clinical_note",
	"clinical_notes",
	"diagnosis",
	"chart_body",
	"medical_record",
	"protected_clinical_values",
	"tax_id",
	"national_id",
	"citizen_id",
	"passport_no",
	"protected_tax_ids",
	"bank_account_number",
}

// SyncRecord is one projected offline record scoped strictly to OrgID and optional BranchID.
type SyncRecord struct {
	Entity    string         `cbor:"1,keyasint" json:"entity"`
	ID        string         `cbor:"2,keyasint" json:"id"`
	OrgID     string         `cbor:"3,keyasint" json:"org_id"`
	BranchID  string         `cbor:"4,keyasint,omitempty" json:"branch_id,omitempty"`
	UpdatedAt int64          `cbor:"5,keyasint" json:"updated_at"`
	Fields    map[string]any `cbor:"6,keyasint" json:"fields"`
}

// DeviceScope captures an enrolled mobile device's tenant and branch authorization boundary.
type DeviceScope struct {
	DeviceID        string
	OrgID           string
	UserID          string
	AllowedBranches []string
}

func isForbiddenKey(key string) bool {
	norm := strings.ToLower(strings.TrimSpace(key))
	if norm == "" {
		return true
	}
	if norm == "plan" {
		return true
	}
	for _, marker := range forbiddenFieldMarkers {
		if strings.Contains(norm, marker) {
			return true
		}
	}
	return false
}

func scanFields(fields map[string]any) error {
	for k, v := range fields {
		if isForbiddenKey(k) {
			return ErrForbiddenSensitiveField
		}
		if nested, ok := v.(map[string]any); ok {
			if err := scanFields(nested); err != nil {
				return err
			}
		}
		if nestedAny, ok := v.(map[any]any); ok {
			for nk := range nestedAny {
				if ks, ok := nk.(string); ok && isForbiddenKey(ks) {
					return ErrForbiddenSensitiveField
				}
			}
		}
	}
	return nil
}

// ValidateRecord enforces the offline entity allowlist and rejects all #662/#773 protected fields.
func ValidateRecord(rec SyncRecord) error {
	if _, ok := allowedSyncEntities[rec.Entity]; !ok {
		return ErrDisallowedEntity
	}
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.OrgID) == "" {
		return errors.New("syncmesh: record ID and OrgID required")
	}
	return scanFields(rec.Fields)
}

// FilterForDevice validates every candidate record and keeps only those strictly inside scope
// (matching OrgID and, when BranchID is set, AllowedBranches).
func FilterForDevice(records []SyncRecord, scope DeviceScope) ([]SyncRecord, error) {
	if strings.TrimSpace(scope.OrgID) == "" {
		return nil, errors.New("syncmesh: scope OrgID required")
	}
	out := make([]SyncRecord, 0, len(records))
	for _, rec := range records {
		if err := ValidateRecord(rec); err != nil {
			return nil, err
		}
		if rec.OrgID != scope.OrgID {
			continue
		}
		if rec.BranchID != "" && !slices.Contains(scope.AllowedBranches, rec.BranchID) {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}
