package datafactory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// KnowledgeCASPutFunc stores phiguard-screened knowledge bytes into the org's isolated CAS repo.
// It takes a context as its first parameter so phiguard's static writer scan enforces phiguard.Do at every call site.
type KnowledgeCASPutFunc func(ctx context.Context, casRoot, orgID, name string, data []byte) error

// KnowledgeCASPurgeFunc physically deletes a knowledge manifest and its unreferenced chunk bytes
// from the org's isolated CAS repo when an entry is deleted, forgotten, or replaced.
type KnowledgeCASPurgeFunc func(casRoot, orgID, name string) error

// WithCASRoot overrides the base directory for per-organisation CAS repositories used by
// SaveKnowledgeUploadFor. When empty, Store.CASRoot falls back to filepath.Join(s.Root, "cas").
func (s *Store) WithCASRoot(dir string) *Store {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(dir)
	s.casMu.Lock()
	if trimmed == "" {
		s.casRoot = ""
	} else {
		s.casRoot = filepath.Clean(trimmed)
	}
	s.casMu.Unlock()
	return s
}

// WithCASWriter registers the per-organisation CAS writer invoked by SaveKnowledgeUploadFor
// strictly after phiguard.CheckName, writeKnowledgeUpload, and phiguard.Do succeed.
func (s *Store) WithCASWriter(fn KnowledgeCASPutFunc) *Store {
	if s == nil {
		return nil
	}
	s.casMu.Lock()
	s.casWriter = fn
	s.casMu.Unlock()
	return s
}

// WithCASPurger registers the per-organisation CAS purger invoked when knowledge entries are
// deleted, forgotten, or replaced so zero bytes of removed files remain on disk.
func (s *Store) WithCASPurger(fn KnowledgeCASPurgeFunc) *Store {
	if s == nil {
		return nil
	}
	s.casMu.Lock()
	s.casPurger = fn
	s.casMu.Unlock()
	return s
}

// CASRoot returns the configured base directory for per-organisation CAS repositories,
// defaulting to filepath.Join(s.Root, "cas") when WithCASRoot has not been set.
func (s *Store) CASRoot() string {
	if s == nil {
		return ""
	}
	s.casMu.RLock()
	override := s.casRoot
	s.casMu.RUnlock()
	if override != "" {
		return override
	}
	if strings.TrimSpace(s.Root) == "" {
		return ""
	}
	return filepath.Join(s.Root, "cas")
}

// storeKnowledgeInCAS writes already-phiguard-screened bytes into the org's isolated CAS repo
// under kb/<entryID>. The writer runs strictly inside phiguard.Do so both runtime PHI screening
// and the static TestGuardedWritersOnly invariant are enforced at the CAS boundary.
func (s *Store) storeKnowledgeInCAS(orgID, entryID, cleanName string, screened []byte, screenedText string, review *knowledgeReview) error {
	if orgID == "" {
		return nil
	}
	if review != nil {
		if !review.matches(cleanName, screened) {
			return phiguard.ErrBlocked
		}
		screenedText = review.text
	} else if knowledgePhoto(cleanName) {
		if still, storable := stillMedia(screened); still == nil || !storable || phiguard.LooksMedicalScan(still) {
			return phiguard.ErrBlocked
		}
	}
	casRoot := s.CASRoot()
	if casRoot == "" {
		return nil
	}
	s.casMu.RLock()
	writer := s.casWriter
	s.casMu.RUnlock()
	if writer == nil {
		return nil
	}
	return phiguard.Do([]string{orgID, entryID, screenedText}, func() error {
		return writer(context.Background(), casRoot, orgID, "kb/"+entryID, screened)
	})
}

func (s *Store) purgeKnowledgeFromCAS(orgID, entryID string) error {
	normOrg := strings.ToLower(strings.TrimSpace(orgID))
	if normOrg == "" || strings.TrimSpace(entryID) == "" {
		return nil
	}
	casRoot := s.CASRoot()
	if casRoot == "" {
		return nil
	}
	s.casMu.RLock()
	purger := s.casPurger
	s.casMu.RUnlock()
	if purger == nil {
		return nil
	}
	return purger(casRoot, normOrg, "kb/"+entryID)
}

// The plain "AI knowledge" page keeps uploaded documents in KnowledgeDir and indexes their
// extracted text into the shared workspace RAG index (knowledge_notes / knowledge_chunks).
const (
	KnowledgeMaxFileBytes    = 16 << 20
	KnowledgeMaxContentBytes = KnowledgeMaxFileBytes / 4
)

var (
	ErrKnowledgeUnsupported = errors.New("the AI cannot read this file type yet")
	ErrKnowledgeTooLarge    = errors.New("file is larger than the AI can read")
	// ErrKnowledgeUnreadable: a document whose text the parser cannot read is refused, since its text was never screened.
	ErrKnowledgeUnreadable        = errors.New("the text of this file cannot be read")
	ErrKnowledgeReviewUnavailable = errors.New("local knowledge review unavailable")
	ErrKnowledgeFields            = errors.New("scanned fields could not be verified")
	ErrKnowledgeChanged           = errors.New("knowledge entry changed during learning")
	// ErrKnowledgeRole: a role was given that is not one the knowledge base knows (r9).
	ErrKnowledgeRole = errors.New("unknown knowledge role")
)

// LearnedFile is one uploaded or indexed document in the AI knowledge center.
type LearnedFile struct {
	ID         string `json:"id"`
	OrgID      string `json:"org_id,omitempty"`
	UploaderID string `json:"uploader_id,omitempty"`
	NoteID     string `json:"note_id,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Name       string `json:"name"`
	KindLabel  string `json:"kind_label,omitempty"`
	Source     string `json:"source"`
	State      string `json:"state,omitempty"`     // ready | learning | flagged | failed
	StatusTH   string `json:"status_th,omitempty"` // พร้อมใช้ | พร้อมใช้บางหน้า | กำลังเรียนรู้ | ต้องตรวจสอบ | อ่านไม่สำเร็จ
	ReasonTH   string `json:"reason_th,omitempty"`
	Role       string `json:"role,omitempty"` // "" | accountant | hr | pharmacy | admin
	RoleTH     string `json:"role_th,omitempty"`
	UpdatedAt  string `json:"updated_at"`
	Path       string `json:"path,omitempty"`
	// FailedPages lists scanned pages that could not be read; a "ready" row with any is partial.
	FailedPages []int `json:"failed_pages,omitempty"`
}

// LearnableFile reports whether the knowledge page extracts text from this file type.
func LearnableFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return graphTextExts[ext] || knowledgeDocExts[ext] || knowledgePhoto(name)
}

func knowledgePhoto(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".jpe", ".jfif", ".gif", ".bmp", ".tif", ".tiff", ".heic", ".heif", ".avif":
		return true
	}
	return false
}

// NormalizeKnowledgeRole canonicalizes an optional role restriction key.
func NormalizeKnowledgeRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "accountant", "finance", "hospital_finance":
		return "accountant"
	case "hr":
		return "hr"
	case "pharmacy", "pharmacy_stock":
		return "pharmacy"
	case "admin", "staff":
		return "admin"
	default:
		return ""
	}
}

// ParseKnowledgeRole is the one reading of a requested role: blank is org-wide (""), a known role or alias
// its key, and anything else ErrKnowledgeRole, so a role that is present but unreadable never widens a note (r9).
func ParseKnowledgeRole(raw string) (string, error) {
	role := NormalizeKnowledgeRole(raw)
	if role == "" && strings.TrimSpace(raw) != "" {
		return "", ErrKnowledgeRole
	}
	return role, nil
}

// KnowledgeRoleLabelTH returns the Thai display label for a document's access scope.
func KnowledgeRoleLabelTH(role string) string {
	switch NormalizeKnowledgeRole(role) {
	case "accountant":
		return "เฉพาะฝ่ายบัญชีและการเงิน"
	case "hr":
		return "เฉพาะฝ่ายบุคคล"
	case "pharmacy":
		return "เฉพาะห้องยา"
	case "admin":
		return "เฉพาะผู้ดูแลระบบ"
	default:
		return "ทุกคนในองค์กร"
	}
}

// knowledgeName reduces an uploaded file or folder name to one safe, visible path element.
func knowledgeName(raw string) string {
	name := filepath.Base(strings.ReplaceAll(raw, `\`, "/"))
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	if name == "" || name == "/" || strings.ContainsRune(name, 0) || len(name) > 200 {
		return ""
	}
	return name
}

// knowledgeFolder keeps an uploaded folder's relative path with every part made safe, at most six
// deep so the pipeline (eight levels) still reaches its files.
func knowledgeFolder(raw string) string {
	parts := []string{}
	for _, seg := range strings.Split(strings.ReplaceAll(raw, `\`, "/"), "/") {
		if seg = knowledgeName(seg); seg != "" {
			if shouldSkipDirName(seg) {
				seg += "_" // the pipeline never walks build, dist, vendor, ...
			}
			parts = append(parts, seg)
		}
	}
	return filepath.Join(parts[:min(len(parts), 6)]...)
}

// readKnowledgeUpload reads an upload whole, at most KnowledgeMaxFileBytes.
func readKnowledgeUpload(body io.Reader) ([]byte, string, error) {
	data, err := io.ReadAll(io.LimitReader(body, KnowledgeMaxFileBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > KnowledgeMaxFileBytes {
		return nil, "", ErrKnowledgeTooLarge
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

// knowledgeUploadText includes metadata that is absent from the searchable body.
func knowledgeUploadText(ctx context.Context, rel string, data []byte) (string, error) {
	text, err := string(data), error(nil)
	switch ext := strings.ToLower(filepath.Ext(rel)); ext {
	case ".docx", ".xlsx":
		parse := parseDOCXText
		if ext == ".xlsx" {
			parse = parseXLSXText
		}
		// Emptiness is judged on the body alone: drawing names and titles are not text the file was read for (r10).
		if text, err = parse(data); err != nil || strings.TrimSpace(text) == "" {
			return "", ErrKnowledgeUnreadable
		}
		if phiguard.MedicalOverlay(text) {
			return "", phiguard.ErrBlocked
		}
		var parts string
		parts, err = zipPartsText(data)
		text += "\n" + parts
	case ".pdf":
		text = extractPDFTextPureGo(data)
		// A private reader can also verify blank pages, inline images and
		// drawings. Without it we retain the stricter legacy precondition.
		if !bytes.HasPrefix(data, []byte("%PDF-")) || localPageReview(ctx) == nil && strings.TrimSpace(text) == "" && !rePDFImage.Match(data) {
			return "", ErrKnowledgeUnreadable
		}
		if phiguard.MedicalOverlay(text) {
			return "", phiguard.ErrBlocked
		}
		text += "\n" + pdfSyntaxText(data)
	default:
		if phiguard.MedicalOverlay(text) {
			return "", phiguard.ErrBlocked
		}
		return text, nil
	}
	if err != nil || strings.TrimSpace(text) == "" {
		return "", ErrKnowledgeUnreadable
	}
	return text, nil
}

// A review is private to one upload. Neither a context flag nor a previous
// decision about a different rendering authorizes a file or CAS write.
type knowledgeReview struct {
	name string
	data []byte
	sum  [sha256.Size]byte
	text string
}

func (r *knowledgeReview) matches(name string, data []byte) bool {
	return name == r.name && sha256.Sum256(data) == r.sum
}

func scanKnowledgeFile(ctx context.Context, name string, data []byte, limit int64) (*filescan.Result, error) {
	if !LearnableFile(name) || phiguard.CheckName(name) != nil || bytes.HasPrefix(data, []byte("MZ")) ||
		bytes.HasPrefix(data, []byte("#!")) || bytes.Contains(data, []byte("EICAR-STANDARD-ANTIVIRUS-TEST-FILE")) {
		return nil, ErrKnowledgeUnreadable
	}
	scanName := name
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go", ".ts", ".tsx", ".jsx", ".py", ".dart", ".sql", ".swift", ".m", ".rs", ".yaml", ".yml", ".toml", ".jsonl", ".css":
		// Preserve inert source documents as plain text. Do not override
		// filescan's extension decisions for scripts or active markup.
		scanName += ".txt"
	}
	scan, err := filescan.ScanAndSanitize(ctx, data, filescan.Options{
		Filename: scanName, MaxBytes: limit, PrepareImage: knowledgePhoto(name),
		CheckMedicalScan: true, LocalReview: true, TextOnlyOffice: true, EnableClamAV: true,
	})
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, filescan.ErrTooLarge):
			return nil, ErrKnowledgeTooLarge
		case errors.Is(err, phiguard.ErrBlocked), errors.Is(err, filescan.ErrBlockedMedicalScan):
			return nil, phiguard.ErrBlocked
		case errors.Is(err, filescan.ErrAntivirusUnavailable):
			return nil, ErrKnowledgeReviewUnavailable
		default:
			return nil, ErrKnowledgeUnreadable
		}
	}
	if scanName != name {
		scan.SafeName = name
	}
	switch strings.ToLower(filepath.Ext(scan.SafeName)) {
	case ".jpe", ".jfif":
		scan.SafeName = strings.TrimSuffix(scan.SafeName, filepath.Ext(scan.SafeName)) + ".jpg"
	}
	return scan, nil
}

// reviewKnowledgeInput runs outside the store lock. Poppler sees only the
// private snapshot we screened, never a path another upload can replace.
func reviewKnowledgeInput(ctx context.Context, name string, data []byte) (*knowledgeReview, ExtractedDoc, error) {
	if localPageReview(ctx) == nil {
		return nil, ExtractedDoc{}, ErrKnowledgeReviewUnavailable
	}
	scan, err := scanKnowledgeFile(ctx, name, data, KnowledgeMaxFileBytes)
	if err != nil {
		return nil, ExtractedDoc{}, err
	}
	r := &knowledgeReview{name: scan.SafeName, data: scan.CleanBytes, sum: sha256.Sum256(scan.CleanBytes)}
	path := r.name
	if knowledgePhoto(r.name) {
		ctx = withPageEvidence(ctx, scan)
	} else {
		r.text, err = knowledgeUploadText(ctx, r.name, r.data)
		if err != nil {
			return nil, ExtractedDoc{}, err
		}
		if unsafeKnowledgeText(r.text) {
			return nil, ExtractedDoc{}, phiguard.ErrBlocked
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		dir, err := phiguard.MkdirTemp(os.TempDir(), "obserp-kb-review-*")
		if err != nil {
			return nil, ExtractedDoc{}, ErrKnowledgeReviewUnavailable
		}
		defer os.RemoveAll(dir)
		if err := phiguard.WriteDerived(dir, r.name, r.data, 0o600, r.text); err != nil {
			return nil, ExtractedDoc{}, err
		}
		path = filepath.Join(dir, r.name)
	}
	doc, err := extractKnowledgeBytes(ctx, path, r.data, nil)
	if err != nil || doc.Flagged {
		return nil, doc, err
	}
	if len(doc.FailedPages) != 0 || !r.matches(r.name, r.data) {
		return nil, ExtractedDoc{}, ErrKnowledgeUnreadable
	}
	if knowledgePhoto(r.name) || strings.EqualFold(filepath.Ext(r.name), ".pdf") {
		r.text += "\n" + doc.Body
	}
	return r, doc, ctx.Err()
}

// writeKnowledgeUpload returns exactly the bytes and text screened at the storage boundary.
func writeKnowledgeUpload(root, rel string, data []byte, review *knowledgeReview) ([]byte, string, error) {
	var text string
	switch {
	case review != nil:
		if !review.matches(filepath.Base(rel), data) {
			return nil, "", phiguard.ErrBlocked
		}
		text = review.text
	case knowledgePhoto(rel):
		if !knowledgeDocExts[strings.ToLower(filepath.Ext(rel))] {
			return nil, "", ErrKnowledgeUnsupported
		}
		if still, storable := stillMedia(data); still != nil && storable {
			// A radiograph or scan slice is patient data before OCR or CAS storage (mirrors knowledge_parse.go:705).
			if phiguard.LooksMedicalScan(still) {
				return nil, "", phiguard.ErrBlocked
			}
			if wErr := phiguard.WriteDerived(root, rel, still, 0o600, ""); wErr != nil {
				return nil, "", wErr
			}
			return still, "", nil
		}
		return nil, "", ErrKnowledgeUnreadable
	default:
		var err error
		text, err = knowledgeUploadText(context.Background(), rel, data)
		if err != nil {
			return nil, "", err
		}
	}
	if wErr := phiguard.WriteDerived(root, rel, data, 0o600, text); wErr != nil {
		return nil, "", wErr
	}
	return data, text, nil
}

// SaveKnowledgeFile stores one uploaded document in KnowledgeDir, inside folder (a relative path)
// when one is given, replacing a same-named document. It returns the stored path.
func (s *Store) SaveKnowledgeFile(folder, name string, body io.Reader) (string, error) {
	if err := phiguard.CheckName(name, folder+"/"+name); err != nil {
		return "", err
	}
	name = knowledgeName(name)
	if name == "" || !LearnableFile(name) {
		return "", ErrKnowledgeUnsupported
	}
	data, _, err := readKnowledgeUpload(body)
	if err != nil {
		return "", err
	}
	rel := filepath.Join(knowledgeFolder(folder), name)
	if _, _, err := writeKnowledgeUpload(s.KnowledgeDir(), rel, data, nil); err != nil {
		return "", err
	}
	return filepath.Join(s.KnowledgeDir(), rel), nil
}

func (s *Store) knowledgeManifestPath() string {
	return filepath.Join(s.KnowledgeDir(), ".knowledge-manifest.json")
}

func (s *Store) readKnowledgeManifestLocked() ([]LearnedFile, error) {
	raw, err := os.ReadFile(s.knowledgeManifestPath())
	if errors.Is(err, os.ErrNotExist) {
		return []LearnedFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []LearnedFile
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) writeKnowledgeManifestLocked(entries []LearnedFile) error {
	if len(entries) == 0 {
		err := os.Remove(s.knowledgeManifestPath())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].UpdatedAt != entries[j].UpdatedAt {
			return entries[i].UpdatedAt > entries[j].UpdatedAt
		}
		return entries[i].Name < entries[j].Name
	})
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	// Screen the user-supplied fields; the hex digests and doc IDs are derived and can read as a card number.
	var text strings.Builder
	for _, e := range entries {
		for _, f := range []string{e.OrgID, e.UploaderID, e.NoteID, e.Name, e.KindLabel, e.Source, e.ReasonTH, e.Role} {
			text.WriteString(f + "\n")
		}
	}
	return phiguard.WriteDerived(s.KnowledgeDir(), filepath.Base(s.knowledgeManifestPath()), raw, 0o600, text.String())
}

// LoadKnowledgeManifest returns all tracked knowledge documents newest first.
func (s *Store) LoadKnowledgeManifest() ([]LearnedFile, error) {
	unlock, err := s.lockStore()
	if err != nil {
		return nil, err
	}
	defer unlock()
	entries, err := s.readKnowledgeManifestLocked()
	if err != nil {
		return nil, err
	}
	out := make([]LearnedFile, len(entries))
	copy(out, entries)
	return out, nil
}

// SaveKnowledgeUpload stores an uploaded document without org/uploader scoping.
func (s *Store) SaveKnowledgeUpload(folder, name, role string, body io.Reader) (entry LearnedFile, duplicate bool, replacedNoteID string, err error) {
	return s.SaveKnowledgeUploadFor("", "", folder, name, role, body)
}

// SaveKnowledgeUploadFor stores an uploaded document scoped to orgID and uploaderID, deduplicating
// identical SHA-256 payloads within the same organisation and replacing same-named changed files.
func (s *Store) SaveKnowledgeUploadFor(orgID, uploaderID, folder, name, role string, body io.Reader) (entry LearnedFile, duplicate bool, replacedNoteID string, err error) {
	return s.SaveKnowledgeUploadForContext(context.Background(), orgID, uploaderID, folder, name, role, body, nil)
}

// SaveKnowledgeUploadForContext completes any requested private review before
// touching the store, including the role of an otherwise identical upload.
func (s *Store) SaveKnowledgeUploadForContext(ctx context.Context, orgID, uploaderID, folder, name, role string, body io.Reader, beforeWrite func() error) (entry LearnedFile, duplicate bool, replacedNoteID string, err error) {
	cleanName := knowledgeName(name)
	if cleanName == "" || !LearnableFile(cleanName) {
		return LearnedFile{}, false, "", ErrKnowledgeUnsupported
	}
	if localPageReview(ctx) == nil && knowledgePhoto(cleanName) && !knowledgeDocExts[strings.ToLower(filepath.Ext(cleanName))] {
		return LearnedFile{}, false, "", ErrKnowledgeUnsupported
	}
	// The name as sent, and with its folder: knowledgeName and knowledgeFolder drop parts a label can sit in (r10).
	if err := phiguard.CheckName(name, folder+"/"+name); err != nil {
		return LearnedFile{}, false, "", err
	}
	normOrg := strings.ToLower(strings.TrimSpace(orgID))
	normUploader := strings.TrimSpace(uploaderID)
	normRole, err := ParseKnowledgeRole(role)
	if err != nil {
		return LearnedFile{}, false, "", err
	}
	cleanFolder := knowledgeFolder(folder)
	relDir := filepath.Join(normOrg, cleanFolder)

	data, sumHex, err := readKnowledgeUpload(body)
	if err != nil {
		return LearnedFile{}, false, "", err
	}
	var review *knowledgeReview
	if localPageReview(ctx) != nil {
		var doc ExtractedDoc
		review, doc, err = reviewKnowledgeInput(ctx, cleanName, data)
		if err != nil {
			return LearnedFile{}, false, "", err
		}
		if doc.invalidFields {
			return LearnedFile{}, false, "", ErrKnowledgeFields
		}
		if review == nil {
			return LearnedFile{}, false, "", phiguard.ErrBlocked
		}
		cleanName, data, sumHex = review.name, review.data, hex.EncodeToString(review.sum[:])
	}
	if err := ctx.Err(); err != nil {
		return LearnedFile{}, false, "", err
	}
	unlock, err := s.lockStore()
	if err != nil {
		return LearnedFile{}, false, "", err
	}
	defer unlock()

	if err := ctx.Err(); err != nil {
		return LearnedFile{}, false, "", err
	}
	// The caller's session can change during page review or while waiting for this lock.
	if beforeWrite != nil {
		if err := beforeWrite(); err != nil {
			return LearnedFile{}, false, "", err
		}
	}
	docID := "doc:" + sumHex[:24]
	if normOrg != "" {
		idSum := sha256.Sum256([]byte(normOrg + ":" + sumHex))
		docID = "doc:" + hex.EncodeToString(idSum[:])[:24]
	}
	now := time.Now().UTC().Format(time.RFC3339)

	entries, err := s.readKnowledgeManifestLocked()
	if err != nil {
		return LearnedFile{}, false, "", err
	}

	for i, existing := range entries {
		if existing.SHA256 == sumHex && strings.EqualFold(existing.OrgID, normOrg) {
			if info, statErr := os.Stat(existing.Path); statErr == nil {
				if review != nil {
					if !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
						return LearnedFile{}, false, "", ErrKnowledgeUnreadable
					}
					stored, readErr := os.ReadFile(existing.Path)
					if readErr != nil || !review.matches(cleanName, stored) {
						return LearnedFile{}, false, "", ErrKnowledgeUnreadable
					}
				}
				if normRole != "" && existing.Role != normRole {
					entries[i].Role = normRole
					entries[i].RoleTH = KnowledgeRoleLabelTH(normRole)
					entries[i].UpdatedAt = now
					if wErr := s.writeKnowledgeManifestLocked(entries); wErr != nil {
						return LearnedFile{}, false, "", wErr
					}
					return entries[i], true, "", nil
				}
				return existing, true, "", nil
			}
			// Re-create missing file on disk for the existing manifest record.
			dst := filepath.Join(s.KnowledgeDir(), relDir, cleanName)
			_, existedErr := os.Stat(dst)
			existedBefore := existedErr == nil
			screened, screenedText, wErr := writeKnowledgeUpload(s.KnowledgeDir(), filepath.Join(relDir, cleanName), data, review)
			if wErr != nil {
				return LearnedFile{}, false, "", wErr
			}
			if normOrg != "" {
				if casErr := s.storeKnowledgeInCAS(normOrg, entries[i].ID, cleanName, screened, screenedText, review); casErr != nil {
					if !existedBefore {
						_ = s.removeKnowledgeCopy(dst)
					}
					return LearnedFile{}, false, "", casErr
				}
			}
			entries[i].Path = dst
			if normUploader != "" {
				entries[i].UploaderID = normUploader
			}
			entries[i].State = "learning"
			entries[i].StatusTH = "กำลังเรียนรู้"
			entries[i].ReasonTH = ""
			entries[i].FailedPages = nil
			entries[i].UpdatedAt = now
			if wErr := s.writeKnowledgeManifestLocked(entries); wErr != nil {
				return LearnedFile{}, false, "", wErr
			}
			return entries[i], false, "", nil
		}
	}

	dst := filepath.Join(s.KnowledgeDir(), relDir, cleanName)
	_, existedErr := os.Stat(dst)
	existedBefore := existedErr == nil
	screened, screenedText, err := writeKnowledgeUpload(s.KnowledgeDir(), filepath.Join(relDir, cleanName), data, review)
	if err != nil {
		return LearnedFile{}, false, "", err
	}
	if normOrg != "" {
		if casErr := s.storeKnowledgeInCAS(normOrg, docID, cleanName, screened, screenedText, review); casErr != nil {
			if !existedBefore {
				_ = s.removeKnowledgeCopy(dst)
			}
			return LearnedFile{}, false, "", casErr
		}
	}

	var replacedIDs []string
	filtered := entries[:0]
	for _, existing := range entries {
		if existing.Name == cleanName && existing.Source == cleanFolder && strings.EqualFold(existing.OrgID, normOrg) {
			replacedNoteID = existing.NoteID
			if existing.ID != "" && existing.ID != docID {
				replacedIDs = append(replacedIDs, existing.ID)
			}
			if existing.Path != "" && existing.Path != dst {
				_ = s.removeKnowledgeCopy(existing.Path)
			}
			continue
		}
		filtered = append(filtered, existing)
	}
	for _, oldID := range replacedIDs {
		if err := s.purgeKnowledgeFromCAS(normOrg, oldID); err != nil {
			return LearnedFile{}, false, "", err
		}
	}
	entry = LearnedFile{
		ID:         docID,
		OrgID:      normOrg,
		UploaderID: normUploader,
		SHA256:     sumHex,
		Name:       cleanName,
		Source:     cleanFolder,
		State:      "learning",
		StatusTH:   "กำลังเรียนรู้",
		Role:       normRole,
		RoleTH:     KnowledgeRoleLabelTH(normRole),
		UpdatedAt:  now,
		Path:       dst,
	}
	filtered = append(filtered, entry)
	if err := s.writeKnowledgeManifestLocked(filtered); err != nil {
		return LearnedFile{}, false, "", err
	}
	return entry, false, replacedNoteID, nil
}

// ExtractKnowledgeEntry reviews exactly the bytes identified by the manifest.
func ExtractKnowledgeEntry(ctx context.Context, entry LearnedFile) (ExtractedDoc, error) {
	f, err := os.Open(entry.Path)
	if err != nil {
		return ExtractedDoc{}, err
	}
	defer f.Close()
	data, sum, err := readKnowledgeUpload(f)
	if err != nil {
		return ExtractedDoc{}, err
	}
	if entry.SHA256 != sum {
		return ExtractedDoc{}, ErrKnowledgeUnreadable
	}
	_, doc, err := reviewKnowledgeInput(ctx, filepath.Base(entry.Path), data)
	return doc, err
}

// WithKnowledgeEntry serializes a note, ACL or index write with replacement and
// role changes. Run slow OCR and embedding outside this lock.
func (s *Store) WithKnowledgeEntry(expected LearnedFile, apply func(*LearnedFile) error) error {
	unlock, err := s.lockStore()
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := s.readKnowledgeManifestLocked()
	if err != nil {
		return err
	}
	for i := range entries {
		if entries[i].ID != expected.ID || !reflect.DeepEqual(entries[i], expected) {
			continue
		}
		if err := apply(&entries[i]); err != nil {
			return err
		}
		if reflect.DeepEqual(entries[i], expected) {
			return nil
		}
		return s.writeKnowledgeManifestLocked(entries)
	}
	return ErrKnowledgeChanged
}

// RemoveKnowledgeEntry deletes one entry from the manifest regardless of org.
func (s *Store) RemoveKnowledgeEntry(id string) (removed LearnedFile, ok bool, err error) {
	return s.RemoveKnowledgeEntryForOrg("", id, true)
}

// RemoveKnowledgeEntryForOrg deletes one entry owned by orgID (or legacy un-org'd entries when
// allowLegacy is true) matching ID, NoteID, or Name and removes its uploaded file from KnowledgeDir.
func (s *Store) RemoveKnowledgeEntryForOrg(orgID, id string, allowLegacy bool) (removed LearnedFile, ok bool, err error) {
	normOrg := strings.ToLower(strings.TrimSpace(orgID))
	id = strings.TrimSpace(id)
	if id == "" {
		return LearnedFile{}, false, nil
	}
	unlock, err := s.lockStore()
	if err != nil {
		return LearnedFile{}, false, err
	}
	defer unlock()
	entries, err := s.readKnowledgeManifestLocked()
	if err != nil {
		return LearnedFile{}, false, err
	}
	kept := make([]LearnedFile, 0, len(entries))
	for _, e := range entries {
		sameOrg := normOrg == "" || strings.EqualFold(e.OrgID, normOrg) || (allowLegacy && e.OrgID == "")
		if !ok && sameOrg && (e.ID == id || (e.NoteID != "" && e.NoteID == id) || e.Name == id) {
			removed = e
			ok = true
			continue
		}
		kept = append(kept, e)
	}
	if !ok {
		return LearnedFile{}, false, nil
	}
	purgeOrg := removed.OrgID
	if purgeOrg == "" {
		purgeOrg = normOrg
	}
	if err := s.purgeKnowledgeFromCAS(purgeOrg, removed.ID); err != nil {
		return LearnedFile{}, false, err
	}
	if removed.Path != "" {
		if err := s.removeKnowledgeCopy(removed.Path); err != nil {
			return LearnedFile{}, false, err
		}
	}
	if err := s.writeKnowledgeManifestLocked(kept); err != nil {
		return LearnedFile{}, false, err
	}
	return removed, true, nil
}

// LearnedFiles lists up to limit learned documents, newest first, and how many there are in all.
func (s *Store) LearnedFiles(ctx context.Context, limit int) ([]LearnedFile, int, error) {
	db, err := s.openGraphDB()
	if err != nil {
		return nil, 0, err
	}
	scope := "" // legacy rows list to the owner only until they are rebuilt
	if !OwnerView(ctx) {
		scope = " AND NOT " + ownerOnlyNodeSQL
	}
	var total int
	if err := phiguard.QueryRow(ctx, db, `SELECT COUNT(*) FROM gv_nodes WHERE kind IN ('file', 'dataset') AND path <> ''`+scope).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := phiguard.Query(ctx, db, `
		SELECT id, label, source, updated_at, path FROM gv_nodes
		WHERE kind IN ('file', 'dataset') AND path <> ''`+scope+`
		ORDER BY updated_at DESC, label LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []LearnedFile{}
	for rows.Next() {
		var f LearnedFile
		if err := rows.Scan(&f.ID, &f.Name, &f.Source, &f.UpdatedAt, &f.Path); err != nil {
			return nil, 0, err
		}
		out = append(out, f)
	}
	return out, total, rows.Err()
}

// ForgetFile removes one learned document: its file or dataset node, its chunks, their edges and
// search rows, and any [AI] community summary that may quote it. A copy uploaded to KnowledgeDir
// is deleted first, so a later learning run cannot bring it back. It reports whether id was known.
func (s *Store) ForgetFile(ctx context.Context, id string) (bool, error) {
	if !strings.HasPrefix(id, "file:") && !strings.HasPrefix(id, "dataset:") {
		return false, nil
	}
	unlock, err := s.lockStore()
	if err != nil {
		return false, err
	}
	defer unlock()
	db, err := s.openGraphDB()
	if err != nil {
		return false, err
	}
	var path string
	err = db.QueryRowContext(ctx, `SELECT path FROM gv_nodes WHERE id = ? AND kind IN ('file', 'dataset')`, id).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.purgeKnowledgeManifestByPathLocked(path); err != nil {
		return false, err
	}
	if err := s.removeKnowledgeCopy(path); err != nil {
		return false, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	ids := []string{id}
	// Node ids are "file:"/"dataset:" plus hex, so the LIKE pattern holds no wildcard of its own.
	rows, err := tx.QueryContext(ctx, `SELECT id FROM gv_nodes WHERE kind = 'chunk' AND id LIKE ?`, "chunk:"+id+":%")
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			_ = rows.Close()
			return false, err
		}
		ids = append(ids, cid)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}

	tainted := map[string]string{} // community id -> label
	for _, nid := range ids {
		crows, err := tx.QueryContext(ctx, `
			SELECT n.id, n.label FROM gv_edges e JOIN gv_nodes n ON n.id = CASE WHEN e.src_id = ? THEN e.dst_id ELSE e.src_id END
			WHERE (e.src_id = ? OR e.dst_id = ?) AND n.kind = 'community' AND n.summary LIKE '[AI] %'`, nid, nid, nid)
		if err != nil {
			return false, err
		}
		for crows.Next() {
			var cid, label string
			if err := crows.Scan(&cid, &label); err != nil {
				_ = crows.Close()
				return false, err
			}
			tainted[cid] = label
		}
		if err := crows.Close(); err != nil {
			return false, err
		}
	}

	for _, nid := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM gv_edges WHERE src_id = ? OR dst_id = ?`, nid, nid); err != nil {
			return false, fmt.Errorf("forget edges of %s: %w", nid, err)
		}
		if err := deleteFTS(ctx, tx, nid); err != nil {
			return false, fmt.Errorf("forget search rows of %s: %w", nid, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM gv_nodes WHERE id = ?`, nid); err != nil {
			return false, fmt.Errorf("forget node %s: %w", nid, err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for cid, label := range tainted {
		if err := resetCommunitySummaryTx(ctx, tx, cid, label, now); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// removeKnowledgeCopy deletes an uploaded document and its folder once empty. Paths outside
// KnowledgeDir belong to the person's own folders and are never touched.
func (s *Store) purgeKnowledgeManifestByPathLocked(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	entries, err := s.readKnowledgeManifestLocked()
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	target := resolveComparablePath(path)
	kept := make([]LearnedFile, 0, len(entries))
	var matched []LearnedFile
	for _, e := range entries {
		if e.Path != "" && resolveComparablePath(e.Path) == target {
			matched = append(matched, e)
			continue
		}
		kept = append(kept, e)
	}
	if len(matched) == 0 {
		return nil
	}
	for _, e := range matched {
		if err := s.purgeKnowledgeFromCAS(e.OrgID, e.ID); err != nil {
			return err
		}
	}
	return s.writeKnowledgeManifestLocked(kept)
}

func resolveComparablePath(p string) string {
	clean := filepath.Clean(p)
	if dir, err := filepath.EvalSymlinks(filepath.Dir(clean)); err == nil {
		return filepath.Join(dir, filepath.Base(clean))
	}
	return clean
}

func (s *Store) removeKnowledgeCopy(path string) error {
	dir, err := filepath.EvalSymlinks(s.KnowledgeDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	resolved := path
	if pReal, rErr := filepath.EvalSymlinks(filepath.Dir(path)); rErr == nil {
		resolved = filepath.Join(pReal, filepath.Base(path))
	}
	// The pipeline stores resolved paths (/private/var/... for /var/... on macOS).
	rel, err := filepath.Rel(dir, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	if err := os.Remove(resolved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Drop folders left empty; os.Remove fails on the first one that still holds documents.
	for parent := filepath.Dir(resolved); parent != dir && os.Remove(parent) == nil; parent = filepath.Dir(parent) {
	}
	return nil
}
