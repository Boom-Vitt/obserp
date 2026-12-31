package datafactory

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	_ "golang.org/x/image/webp"
)

var (
	mediaExtensions = map[string]string{
		"image/png":       "png",
		"image/jpeg":      "jpg",
		"image/webp":      "webp",
		"image/gif":       "gif",
		"application/pdf": "pdf",
	}
	zipExportPattern = regexp.MustCompile(`(^|/)conversations[^/]*\.json$`)
	splitOrder       = map[string]int{"train": 0, "val": 1, "test": 2}
)

func strPtr(v any) *string {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	copyVal := s
	return &copyVal
}

func boolVal(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func textOf(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, raw := range v {
			blk, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			txt, ok := blk["text"].(string)
			if !ok {
				continue
			}
			typ, hasType := blk["type"].(string)
			if !hasType || typ == "" {
				typ = "text"
			}
			if typ == "text" || typ == "input_text" || typ == "output_text" {
				parts = append(parts, txt)
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func mediaOf(content any) []PastedMedia {
	blocks, ok := content.([]any)
	if !ok {
		return nil
	}
	var found []PastedMedia
	for _, raw := range blocks {
		blk, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := blk["type"].(string)
		switch typ {
		// Every attachment is passed on, even with no data to read (empty, missing or a link), so saveLocked
		// counts the one it cannot store and the Thai notice says so (D3g).
		case "image", "document":
			src, _ := blk["source"].(map[string]any)
			mt, data := "", ""
			if src["type"] == "base64" {
				mt, _ = src["media_type"].(string)
				data, _ = src["data"].(string)
			}
			found = append(found, PastedMedia{MediaType: mt, Data: data})
		case "input_image":
			imgURL, _ := blk["image_url"].(string)
			head, data := "", ""
			if rest, ok := strings.CutPrefix(imgURL, "data:"); ok {
				head, data, _ = strings.Cut(rest, ",")
			}
			found = append(found, PastedMedia{MediaType: strings.SplitN(head, ";", 2)[0], Data: data})
		}
	}
	return found
}

func parseClaudeFile(path string) ([]ParsedMessage, error) {
	var msgs []ParsedMessage
	err := readJSONLLines(path, func(d map[string]any) bool {
		typ, _ := d["type"].(string)
		if typ != "user" && typ != "assistant" {
			return true
		}
		if boolVal(d["isMeta"]) {
			return true
		}
		m, ok := d["message"].(map[string]any)
		if !ok {
			return true
		}
		role, _ := m["role"].(string)
		msgs = append(msgs, ParsedMessage{
			Role:  role,
			Text:  textOf(m["content"]),
			TS:    strPtr(d["timestamp"]),
			Model: strPtr(m["model"]),
			CWD:   strPtr(d["cwd"]),
			Media: mediaOf(m["content"]),
		})
		return true
	})
	return msgs, err
}

func parseCodexFile(path string) ([]ParsedMessage, error) {
	var msgs []ParsedMessage
	var cwd, model *string
	err := readJSONLLines(path, func(d map[string]any) bool {
		if p, ok := d["payload"].(map[string]any); ok {
			if c := strPtr(p["cwd"]); c != nil {
				cwd = c
			}
			if m := strPtr(p["model"]); m != nil {
				model = m
			}
			if d["type"] == "response_item" && p["type"] == "message" {
				role, _ := p["role"].(string)
				msgs = append(msgs, ParsedMessage{
					Role:  role,
					Text:  textOf(p["content"]),
					TS:    strPtr(d["timestamp"]),
					Model: model,
					CWD:   cwd,
					Media: mediaOf(p["content"]),
				})
			}
		}
		return true
	})
	return msgs, err
}

func parseGeminiFile(path string) ([]ParsedMessage, error) {
	var msgs []ParsedMessage
	err := readJSONLLines(path, func(d map[string]any) bool {
		typ, _ := d["type"].(string)
		var role string
		switch typ {
		case "user":
			role = "user"
		case "gemini", "model", "assistant":
			role = "assistant"
		default:
			return true
		}
		msgs = append(msgs, ParsedMessage{
			Role:  role,
			Text:  textOf(d["content"]),
			TS:    strPtr(d["timestamp"]),
			Model: strPtr(d["model"]),
		})
		return true
	})
	return msgs, err
}

func parseAntigravityFile(path string) ([]ParsedMessage, error) {
	var msgs []ParsedMessage
	err := readJSONLLines(path, func(d map[string]any) bool {
		src, _ := d["source"].(string)
		var role string
		switch {
		case strings.HasPrefix(src, "USER"):
			role = "user"
		case src == "MODEL":
			role = "assistant"
		default:
			return true
		}
		msgs = append(msgs, ParsedMessage{
			Role:  role,
			Text:  textOf(d["content"]),
			TS:    strPtr(d["created_at"]),
			Model: strPtr(d["model"]),
		})
		return true
	})
	return msgs, err
}

func fileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func antigravitySessionID(path string) string {
	// <home>/.gemini/antigravity/brain/<id>/.system_generated/logs/transcript_full.jsonl
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
}

func walkJSONLFiles(root string) []string {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".jsonl") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func globExistingFiles(pattern string) []string {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil && !info.IsDir() {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

// Excluded returns the list of folder paths excluded from collection.
func (s *Store) Excluded() []string {
	folders, _ := s.readExclusions()
	return folders
}

func (s *Store) readExclusions() ([]string, error) {
	raw, err := os.ReadFile(s.ExcludeFile())
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	folders := []string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			folders = append(folders, trimmed)
		}
	}
	return folders, nil
}

// IsExcluded checks whether cwd equals or resides inside any excluded folder by whole path components.
// Case is ignored: on a case-insensitive volume /Work/Secret and /work/secret are one folder, and on a
// case-sensitive one ignoring it only excludes more.
func IsExcluded(cwd string, folders []string) bool {
	if cwd == "" || len(folders) == 0 {
		return false
	}
	cleanCWD := strings.ToLower(filepath.Clean(cwd))
	sep := string(os.PathSeparator)
	var digests map[string]bool
	for _, f := range folders {
		if strings.HasPrefix(f, excludeDigestPrefix) {
			if digests == nil {
				digests = map[string]bool{}
				for p := cleanCWD; ; p = filepath.Dir(p) {
					digests[excludeDigest(p)] = true
					if filepath.Dir(p) == p {
						break
					}
				}
			}
			if digests[f] {
				return true
			}
			continue
		}
		cleanFolder := strings.ToLower(filepath.Clean(f))
		if cleanCWD == cleanFolder || strings.HasPrefix(cleanCWD, cleanFolder+sep) {
			return true
		}
	}
	return false
}

func canonicalFolderForms(folder string) []string {
	expanded := expandTilde(strings.TrimSpace(folder))
	if expanded == "" {
		return nil
	}
	seen := make(map[string]struct{}, 2)
	if abs, err := filepath.Abs(expanded); err == nil {
		seen[filepath.Clean(abs)] = struct{}{}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			seen[filepath.Clean(resolved)] = struct{}{}
		}
	}
	if resolved, err := filepath.EvalSymlinks(expanded); err == nil {
		seen[filepath.Clean(resolved)] = struct{}{}
	}
	forms := make([]string, 0, len(seen))
	for f := range seen {
		forms = append(forms, f)
	}
	sort.Strings(forms)
	return forms
}

const excludeDigestPrefix = "sha256:"

// excludeDigest is the exclude.txt line for a folder whose path holds patient data: the path's digest in
// letters only, so no run of digits reads as an ID. The exclusion applies; the name is never stored (D3h).
func excludeDigest(folder string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(folder)))) // IsExcluded ignores case
	out := make([]byte, 0, len(excludeDigestPrefix)+2*len(sum))
	out = append(out, excludeDigestPrefix...)
	for _, b := range sum {
		out = append(out, 'a'+b>>4, 'a'+b&15)
	}
	return string(out)
}

// excludeEntry is the line stored for folder: the path as written, or its digest when it holds patient data.
func excludeEntry(folder string) string {
	if strings.HasPrefix(folder, excludeDigestPrefix) || !pathHoldsPatientData(folder) && !strings.ContainsAny(folder, "\r\n") {
		return folder
	}
	return excludeDigest(folder)
}

// Exclude adds or removes a folder from exclude.txt, pruning stored sessions and orphaned media when added.
func (s *Store) Exclude(folder string, remove bool) (ExcludeResult, error) {
	if s != nil && strings.TrimSpace(s.Root) != "" {
		if _, _, err := s.checkedStorageRoot(); err != nil {
			return ExcludeResult{}, err
		}
	}
	unlock, err := s.lockStore()
	if err != nil {
		return ExcludeResult{}, err
	}
	defer unlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	root, _, err := s.checkedStorageRoot()
	if err != nil {
		return ExcludeResult{}, err
	}
	folders, err := s.readExclusions()
	if err != nil {
		return ExcludeResult{}, err
	}
	res := ExcludeResult{
		Folder:  strings.TrimSpace(folder),
		Removed: remove,
	}
	if res.Folder != "" {
		forms := canonicalFolderForms(res.Folder)
		formSet := make(map[string]struct{}, len(forms))
		for _, f := range forms {
			formSet[f] = struct{}{}
			formSet[excludeDigest(f)] = struct{}{}
		}
		next := []string{}
		for _, existing := range folders {
			if _, drop := formSet[filepath.Clean(existing)]; !drop {
				if _, drop := formSet[existing]; !drop {
					next = append(next, excludeEntry(existing))
				}
			}
		}
		if !remove {
			for _, f := range forms {
				next = append(next, excludeEntry(f))
			}
		}
		folders = next
		var buf strings.Builder
		for _, f := range folders {
			buf.WriteString(f)
			buf.WriteByte('\n')
		}
		if err := phiguard.WriteFile(root, filepath.Base(s.ExcludeFile()), []byte(buf.String()), 0o600); err != nil {
			return res, err
		}
		if !remove {
			var cleanupErr error
			res.SessionsDeleted, res.MediaDeleted, cleanupErr = s.pruneSessionsAndMediaLocked(folders)
			refreshErr := errors.Join(cleanupErr, s.pruneExcludedGraphNodesLocked(folders))
			if refreshErr == nil {
				_, refreshErr = s.profileLocked()
			}
			// The exclusion is already persisted. Refresh both exports even
			// when cleanup leaves the source sessions in place.
			_, exportErr := s.exportLocked()
			if err := errors.Join(refreshErr, exportErr); err != nil {
				return res, err
			}
		}
	}
	res.Excluded = folders
	return res, nil
}

func decodeBase64Flexible(data string) ([]byte, error) {
	cleaned := strings.TrimSpace(data)
	if cleaned == "" {
		return nil, errors.New("empty base64")
	}
	if raw, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return raw, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "="))
}

func (s *Store) storeMediaLocked(mediaType string, raw []byte) string {
	sum := sha256.Sum256(raw)
	// The record that names the file is read by the patient-data gate, and in hex about 3 in 1000 digests hold a
	// 13-digit run that reads as a national ID; the digest is spelt in the letters a-p instead (D3g).
	digest := strings.Map(func(r rune) rune {
		if r <= '9' {
			return 'a' + r - '0'
		}
		return 'k' + r - 'a'
	}, hex.EncodeToString(sum[:]))
	ext := mediaExtensions[mediaType]
	if ext == "" {
		ext = "bin"
	}
	rel := digest[:2] + "/" + digest + "." + ext
	out := filepath.Join(s.MediaDir(), digest[:2], digest+"."+ext)
	// Reuse a previous attachment only when it is still the exact reviewed image.
	f, err := s.openStoredFile(out)
	switch {
	case err == nil:
		defer f.Close()
		storedHash := sha256.New()
		n, err := io.Copy(storedHash, io.LimitReader(f, int64(len(raw))+1))
		if err != nil || n != int64(len(raw)) || !bytes.Equal(storedHash.Sum(nil), sum[:]) {
			return ""
		}
	case errors.Is(err, os.ErrNotExist):
		if err := phiguard.WriteDerived(s.MediaDir(), rel, raw, 0o600, ""); err != nil {
			return ""
		}
	default:
		return ""
	}
	return rel
}

func (s *Store) pruneSessionsAndMediaLocked(folders []string) (sessionsDeleted, mediaDeleted int, err error) {
	sessions, err := s.sessionFiles(false)
	if err != nil {
		return 0, 0, err
	}
	media, err := s.storageFiles("media", "")
	if err != nil {
		return 0, 0, err
	}

	// Complete both inventories before removing anything. The surviving sessions
	// retain their attachments even when an excluded session named the same file.
	used := make(map[string]struct{})
	var drop []fileWithMTime
	for _, file := range sessions {
		matched, refs, err := s.sessionMediaInventory(file, folders)
		if err != nil {
			return 0, 0, err
		}
		if matched {
			drop = append(drop, file)
			continue
		}
		for _, ref := range refs {
			used[ref] = struct{}{}
		}
	}

	for _, file := range drop {
		if err := s.removeStoredFile(file); err != nil {
			return sessionsDeleted, mediaDeleted, err
		}
		sessionsDeleted++
	}
	for _, file := range media {
		rel := filepath.Base(filepath.Dir(file.path)) + "/" + filepath.Base(file.path)
		if _, keep := used[rel]; keep {
			continue
		}
		if err := s.removeStoredFile(file); err != nil {
			return sessionsDeleted, mediaDeleted, err
		}
		mediaDeleted++
	}
	return sessionsDeleted, mediaDeleted, nil
}

// Save atomically persists one normalized session file after applying secret redaction and exclusions.
func (s *Store) Save(source, session string, msgs []ParsedMessage) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), mediaScreenBudget)
	defer cancel()
	n, _, err := s.saveLocked(ctx, source, session, msgs)
	return n, err
}

// mediaScreenBudget is one OCR deadline for a whole save, sweep or import, which holds the store lock (D3e).
// Media still unread when it ends are not stored.
var mediaScreenBudget = 2 * time.Minute

// errHeldPatientData: the conversation is held by the patient-data gate; nothing was written.
var errHeldPatientData = fmt.Errorf("conversation held: %w", phiguard.ErrBlocked) // a refusal callers can see as the gate (D3i)

// saveLocked also returns how many pasted files were not stored because they could not be read or screened.
func (s *Store) saveLocked(ctx context.Context, source, session string, msgs []ParsedMessage) (int, int, error) {
	// The session ID and working folder are stored with every row, so they pass the gate with the text (D3c).
	if conversationHoldsPatientData(msgs) || holdsPatientData(session) || holdsPatientData(source) {
		return 0, 0, errHeldPatientData
	}
	type pendingRecord struct {
		rec   Record
		media []PastedMedia
	}
	var pending []pendingRecord
	for _, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if (strings.TrimSpace(m.Text) == "" && len(m.Media) == 0) || (m.Role == "user" && IsHarnessChatter(m.Text)) {
			continue
		}
		rec := Record{
			Source:  source,
			Session: session,
			Role:    m.Role,
			Text:    Redact(m.Text),
			TS:      m.TS,
			Model:   m.Model,
			CWD:     m.CWD,
		}
		pending = append(pending, pendingRecord{rec: rec, media: m.Media})
	}

	// The file is named by the cleaned names, where "HNก651187" becomes "HN-651187"; the gate reads that name (D3g).
	rel := filepath.Join(CleanName(source), CleanName(session)+".jsonl")
	if pathHoldsPatientData(rel) {
		return 0, 0, errHeldPatientData
	}
	out := filepath.Join(s.SessionsDir(), rel)
	if _, _, err := s.checkedStorageRoot(); err != nil {
		return 0, 0, err
	}
	folders, err := s.readExclusions()
	if err != nil {
		return 0, 0, err
	}
	for _, item := range pending {
		if item.rec.CWD != nil && IsExcluded(*item.rec.CWD, folders) {
			return 0, 0, s.removeStoredFile(fileWithMTime{path: out})
		}
	}

	// Media is read and screened before any of it is stored; a patient number inside a file holds the whole turn.
	type screened struct {
		mediaType string
		raw       []byte
	}
	notSaved := 0
	keep := make([][]screened, len(pending))
	for i, item := range pending {
		for _, pm := range item.media {
			// A file that does not decode, or that no reader can screen before the deadline, is counted, not stored (D3f).
			if s.ReadMedia == nil || ctx.Err() != nil {
				notSaved++
				continue
			}
			raw, err := decodeBase64Flexible(pm.Data)
			if err != nil {
				notSaved++
				continue
			}
			clean, err := filescan.ScanAndSanitize(ctx, raw, filescan.Options{
				MaxBytes: MaxMediaBytes, PrepareImage: true, CheckMedicalScan: true, LocalReview: true,
			})
			if err != nil {
				// A recognised animation used to hold the turn on a patient
				// number in the first frame. Never send rejected frames to OCR.
				if errors.Is(err, filescan.ErrUnsupportedImage) && isAnimatedImage(raw) {
					if _, _, e := image.DecodeConfig(bytes.NewReader(raw)); e == nil {
						return 0, 0, errHeldPatientData
					}
				}
				notSaved++
				continue
			}
			review := withPageEvidence(phiguard.Gate(ctx), clean)
			text, ok := "", false
			err = phiguard.Do(nil, func() error {
				text, ok = s.ReadMedia(review, clean.MIME, clean.CleanBytes)
				return nil
			})
			// Even a partial result can identify a patient.
			if unsafeKnowledgeText(text) {
				return 0, 0, errHeldPatientData
			}
			if err != nil || !ok || strings.TrimSpace(text) == "" || ctx.Err() != nil {
				notSaved++
				continue
			}
			// A transcript alone cannot override a hold on either rendering.
			if clean.MedicalHold {
				img, _, e := image.Decode(bytes.NewReader(clean.CleanBytes))
				if e != nil || !clean.SourceHold.Allows("document") || !phiguard.OrdinaryPhotoSurface(img, "document") {
					notSaved++
					continue
				}
			}
			keep[i] = append(keep[i], screened{clean.MIME, clean.CleanBytes})
		}
	}

	var keptRecs []Record
	for i, item := range pending {
		if len(keptRecs) == 0 && (len(keep[i]) != 0 || strings.TrimSpace(item.rec.Text) != "") {
			if _, err := s.ensureStorageRoot(); err != nil {
				return 0, notSaved, err
			}
		}
		for _, m := range keep[i] {
			if rel := s.storeMediaLocked(m.mediaType, m.raw); rel != "" {
				item.rec.Media = append(item.rec.Media, rel)
			} else {
				notSaved++
			}
		}
		if strings.TrimSpace(item.rec.Text) != "" || len(item.rec.Media) > 0 {
			keptRecs = append(keptRecs, item.rec)
		}
	}
	if len(keptRecs) == 0 {
		return 0, notSaved, nil
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, r := range keptRecs {
		if err := enc.Encode(r); err != nil {
			return 0, notSaved, err
		}
	}
	if err := writeScreened(s.SessionsDir(), rel, buf.Bytes()); err != nil {
		_, _, cleanupErr := s.pruneSessionsAndMediaLocked(nil) // the failed turn may have left unreferenced files
		return 0, notSaved, errors.Join(err, cleanupErr)
	}
	return len(keptRecs), notSaved, nil
}

type sourceDef struct {
	name      string
	findFiles func(home string) []string
	parse     func(path string) ([]ParsedMessage, error)
	sessionID func(path string) string
}

var defaultSources = []sourceDef{
	{
		name:      "claude-code",
		findFiles: func(home string) []string { return walkJSONLFiles(filepath.Join(home, ".claude", "projects")) },
		parse:     parseClaudeFile,
		sessionID: fileStem,
	},
	{
		name:      "codex",
		findFiles: func(home string) []string { return walkJSONLFiles(filepath.Join(home, ".codex", "sessions")) },
		parse:     parseCodexFile,
		sessionID: fileStem,
	},
	{
		name: "gemini",
		findFiles: func(home string) []string {
			return globExistingFiles(filepath.Join(home, ".gemini", "tmp", "*", "chats", "*.jsonl"))
		},
		parse:     parseGeminiFile,
		sessionID: fileStem,
	},
	{
		name: "antigravity",
		findFiles: func(home string) []string {
			return globExistingFiles(filepath.Join(home, ".gemini", "antigravity", "brain", "*", ".system_generated", "logs", "transcript_full.jsonl"))
		},
		parse:     parseAntigravityFile,
		sessionID: antigravitySessionID,
	},
}

// Collect sweeps local agent transcripts under homeDir (defaulting to os.UserHomeDir),
// writes updated sessions atomically, and rebuilds profile.json and training JSONL files.
func (s *Store) Collect(homeDir string) (CollectResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), mediaScreenBudget)
	defer cancel()

	if strings.TrimSpace(homeDir) == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return CollectResult{}, err
		}
		homeDir = h
	} else {
		homeDir = expandTilde(homeDir)
	}

	verBytes, verErr := os.ReadFile(s.VersionFile())
	current := verErr == nil && strings.TrimSpace(string(verBytes)) == StoreVersion
	sessionsStat, sessionsErr := os.Stat(s.SessionsDir())
	reread := !current && sessionsErr == nil && sessionsStat.IsDir()

	res := CollectResult{ReReadAll: reread}
	for _, src := range defaultSources {
		stats := CollectSourceStats{
			Source: src.name,
			Label:  NiceName(src.name),
		}
		files := src.findFiles(homeDir)
		for _, srcPath := range files {
			stats.Found++
			sid := src.sessionID(srcPath)
			out := filepath.Join(s.SessionsDir(), src.name, CleanName(sid)+".jsonl")
			srcInfo, err := os.Stat(srcPath)
			if err != nil {
				stats.Failed++
				continue
			}
			if current {
				if outInfo, outErr := os.Stat(out); outErr == nil && !outInfo.ModTime().Before(srcInfo.ModTime()) {
					continue
				}
			}
			parsed, err := src.parse(srcPath)
			if err != nil {
				stats.Failed++
				continue
			}
			n, notSaved, err := s.saveLocked(ctx, src.name, sid, parsed)
			stats.MediaNotSaved += notSaved
			if errors.Is(err, errHeldPatientData) {
				stats.SkippedPatientData++
				continue
			}
			if err != nil {
				stats.Failed++
				continue
			}
			if n > 0 {
				mtime := srcInfo.ModTime()
				_ = os.Chtimes(out, mtime, mtime)
				stats.Updated++
				stats.Messages += n
			}
		}
		res.Sources = append(res.Sources, stats)
	}

	if err := phiguard.WriteFile(filepath.Dir(s.VersionFile()), filepath.Base(s.VersionFile()), []byte(StoreVersion), 0o600); err != nil {
		return res, err
	}
	if _, err := s.profileLocked(); err != nil {
		return res, err
	}
	exp, err := s.exportLocked()
	if err != nil {
		return res, err
	}
	res.Export = exp
	return res, nil
}

func isoFromEpoch(raw any) *string {
	var sec float64
	switch v := raw.(type) {
	case float64:
		sec = v
	case int64:
		sec = float64(v)
	case json.Number:
		parsed, err := v.Float64()
		if err != nil || parsed == 0 {
			return nil
		}
		sec = parsed
	default:
		return nil
	}
	if sec == 0 {
		return nil
	}
	ns := int64(sec * 1e9)
	s := time.Unix(0, ns).UTC().Format(time.RFC3339)
	return &s
}

func parseWebConversation(conv map[string]any) (string, string, []ParsedMessage, bool) {
	if mapping, ok := conv["mapping"].(map[string]any); ok {
		type chatNode struct {
			createTime float64
			seq        int
			msg        map[string]any
		}
		var nodes []chatNode
		seq := 0
		for _, rawNode := range mapping {
			node, ok := rawNode.(map[string]any)
			if !ok {
				continue
			}
			msg, ok := node["message"].(map[string]any)
			if !ok || msg == nil {
				continue
			}
			var ct float64
			if f, ok := msg["create_time"].(float64); ok {
				ct = f
			}
			nodes = append(nodes, chatNode{createTime: ct, seq: seq, msg: msg})
			seq++
		}
		sort.SliceStable(nodes, func(i, j int) bool {
			return nodes[i].createTime < nodes[j].createTime
		})
		sid, _ := conv["conversation_id"].(string)
		if sid == "" {
			sid, _ = conv["id"].(string)
		}
		if sid == "" {
			sid = strconv.Itoa(len(nodes))
		}
		msgs := make([]ParsedMessage, 0, len(nodes))
		for _, n := range nodes {
			author, _ := n.msg["author"].(map[string]any)
			role, _ := author["role"].(string)
			content, _ := n.msg["content"].(map[string]any)
			var textParts []string
			var media []PastedMedia
			// Each distinct file counts once (R8): a part and an attachment are one file only when the
			// attachment's id is the part's asset pointer; a file with no id always counts on its own.
			seen := map[string]bool{}
			count := func(id string) {
				if id != "" && seen[id] {
					return
				}
				seen[id] = true
				media = append(media, PastedMedia{})
			}
			if parts, ok := content["parts"].([]any); ok {
				for _, p := range parts {
					switch ps := p.(type) {
					case string:
						textParts = append(textParts, ps)
					case nil:
					default:
						// an image, audio or file part is not stored: saveLocked counts it for the Thai notice (D3h)
						part, _ := ps.(map[string]any)
						ptr, _ := part["asset_pointer"].(string)
						_, id, _ := strings.Cut(ptr, "://")
						count(id)
					}
				}
			}
			meta, _ := n.msg["metadata"].(map[string]any)
			files, _ := meta["attachments"].([]any)
			for _, f := range files {
				// a file attached to the message is not stored either (D3i)
				att, _ := f.(map[string]any)
				id, _ := att["id"].(string)
				count(id)
			}
			msgs = append(msgs, ParsedMessage{
				Role:  role,
				Text:  strings.Join(textParts, "\n"),
				TS:    isoFromEpoch(n.msg["create_time"]),
				Model: strPtr(meta["model_slug"]),
				Media: media,
			})
		}
		return "chatgpt", sid, msgs, true
	}

	if chatMsgs, ok := conv["chat_messages"].([]any); ok {
		sid, _ := conv["uuid"].(string)
		if sid == "" {
			sid = "claude-chat"
		}
		msgs := make([]ParsedMessage, 0, len(chatMsgs))
		for _, rawMsg := range chatMsgs {
			m, ok := rawMsg.(map[string]any)
			if !ok {
				continue
			}
			sender, _ := m["sender"].(string)
			role := sender
			if sender == "human" {
				role = "user"
			}
			text, _ := m["text"].(string)
			if text == "" {
				text = textOf(m["content"])
			}
			// attachments (even with extracted text), files and content images are not stored: each is
			// counted for the Thai notice (D3h)
			media := mediaOf(m["content"])
			for _, k := range []string{"attachments", "files"} {
				list, _ := m[k].([]any)
				for range list {
					media = append(media, PastedMedia{})
				}
			}
			msgs = append(msgs, ParsedMessage{
				Role:  role,
				Text:  text,
				TS:    strPtr(m["created_at"]),
				Media: media,
			})
		}
		return "claude-chat", sid, msgs, true
	}
	return "", "", nil, false
}

// ImportFile imports a ChatGPT .zip archive or Claude.ai conversations.json file.
func (s *Store) ImportFile(path string) (ImportResult, error) {
	resolved := expandTilde(strings.TrimSpace(path))
	if resolved == "" {
		return ImportResult{}, errors.New("import path is required")
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return ImportResult{}, err
	}
	return s.ImportBytes(filepath.Base(resolved), raw)
}

// ImportBytes imports an uploaded ChatGPT .zip archive or Claude.ai conversations.json payload.
func (s *Store) ImportBytes(filename string, raw []byte) (ImportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), mediaScreenBudget)
	defer cancel()

	var convs []map[string]any
	if zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw))); err == nil {
		var budget int64 = MaxImportZipBytes
		for _, f := range zr.File {
			if !zipExportPattern.MatchString(f.Name) {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return ImportResult{}, err
			}
			limited := io.LimitReader(rc, budget+1)
			payload, readErr := io.ReadAll(limited)
			_ = rc.Close()
			if readErr != nil {
				return ImportResult{}, readErr
			}
			budget -= int64(len(payload))
			if budget < 0 {
				return ImportResult{}, errors.New("imported zip archive exceeds 256 MiB decompressed limit")
			}
			var batch []map[string]any
			if err := json.Unmarshal(payload, &batch); err != nil {
				return ImportResult{}, fmt.Errorf("invalid JSON in %s: %w", f.Name, err)
			}
			convs = append(convs, batch...)
		}
	} else {
		if err := json.Unmarshal(raw, &convs); err != nil {
			return ImportResult{}, fmt.Errorf("failed to parse %s as zip or JSON conversation list: %w", filename, err)
		}
	}

	res := ImportResult{TotalConversations: len(convs)}
	for _, conv := range convs {
		source, sid, msgs, ok := parseWebConversation(conv)
		if !ok {
			continue
		}
		n, notSaved, err := s.saveLocked(ctx, source, sid, msgs)
		res.MediaNotSaved += notSaved
		if errors.Is(err, errHeldPatientData) {
			res.SkippedPatientData++
			continue
		}
		if err != nil {
			return res, err
		}
		if n > 0 {
			res.Imported++
			res.Messages += n
		}
	}
	if res.TotalConversations > 0 && res.Imported == 0 && res.SkippedPatientData == 0 && res.MediaNotSaved == 0 {
		return res, errors.New("no conversation matched a known format (ChatGPT or Claude.ai export)")
	}
	if _, err := s.profileLocked(); err != nil {
		return res, err
	}
	exp, err := s.exportLocked()
	if err != nil {
		return res, err
	}
	res.Export = exp
	return res, nil
}

func firstExistingFile(candidates ...string) string {
	for _, p := range candidates {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// AddOCR indexes {"image": ..., "text": ...} JSONL manifests under folder without copying images.
func (s *Store) AddOCR(folder string) (OCRResult, error) {
	return s.AddOCRContext(context.Background(), folder)
}

// AddOCRContext is AddOCR that stops, keeping the old index, when ctx ends.
func (s *Store) AddOCRContext(ctx context.Context, folder string) (OCRResult, error) {
	expanded := expandTilde(strings.TrimSpace(folder))
	if expanded == "" {
		return OCRResult{}, errors.New("OCR folder is required")
	}
	absRoot, err := filepath.Abs(expanded)
	if err != nil {
		return OCRResult{}, err
	}
	root := absRoot
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		root = resolved
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return OCRResult{}, errors.New("OCR folder not found or not a folder") // the resolved folder is never named
	}
	// The folder path is stored with every record and names the index file (D3c).
	if pathHoldsPatientData(root) {
		return OCRResult{PatientData: 1}, errors.New("ชื่อโฟลเดอร์มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้นำเข้า เปลี่ยนชื่อโฟลเดอร์แล้วลองใหม่")
	}
	s.mu.Lock()
	excluded, err := s.readExclusions()
	s.mu.Unlock()
	if err != nil {
		return OCRResult{}, err
	}
	inside := func(p string) bool {
		rel, err := filepath.Rel(root, p)
		return err == nil && rel != ".." && !strings.HasPrefix(filepath.ToSlash(rel), "../")
	}

	type ocrRecord struct {
		Image      string `json:"image"`
		Text       string `json:"text"`
		Source     string `json:"source"`
		SourcePath string `json:"source_path"`
		Split      string `json:"split"`
	}

	// The folder is read without the store locks; a cancellation or a read error keeps the old index whole.
	var manifests []string
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for _, part := range parts {
			if strings.HasPrefix(part, ".") || part == "node_modules" || part == "raw" {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".jsonl") && !strings.HasSuffix(strings.TrimSuffix(d.Name(), ".jsonl"), "_raw") {
			manifests = append(manifests, p)
		}
		return nil
	}); err != nil {
		return OCRResult{}, err
	}
	sort.Strings(manifests)

	found := make(map[string]ocrRecord)
	missing, patientData := 0, 0
	for _, man := range manifests {
		if err := ctx.Err(); err != nil {
			return OCRResult{}, err
		}
		manPath := filepath.Clean(man)
		if absMan, absErr := filepath.Abs(manPath); absErr == nil {
			manPath = filepath.Clean(absMan)
		}
		if resolvedMan, symErr := filepath.EvalSymlinks(manPath); symErr == nil {
			manPath = filepath.Clean(resolvedMan)
		}
		if !inside(manPath) || (len(excluded) > 0 && (isExcludedPath(manPath, excluded) || isExcludedPath(filepath.Dir(manPath), excluded))) {
			continue
		}
		rel, _ := filepath.Rel(root, man)
		where := strings.ToLower(filepath.ToSlash(rel))
		split := "train"
		if strings.Contains(where, "test") {
			split = "test"
		} else if strings.Contains(where, "val") {
			split = "val"
		}
		manDir := filepath.Dir(man)
		relParent := filepath.ToSlash(filepath.Dir(rel))

		readErr := readJSONLLines(man, func(r map[string]any) bool {
			img, okImg := r["image"].(string)
			text, okTxt := r["text"].(string)
			if !okImg || !okTxt || strings.TrimSpace(text) == "" {
				return true
			}
			imgPath := firstExistingFile(
				img,
				filepath.Join(root, img),
				filepath.Join(manDir, img),
			)
			if imgPath == "" {
				missing++
				return true
			}
			key, absErr := filepath.Abs(imgPath)
			if absErr != nil {
				key = imgPath
			}
			if resolved, symErr := filepath.EvalSymlinks(key); symErr == nil {
				key = resolved
			}
			key = filepath.Clean(key)
			if len(excluded) > 0 && (isExcludedPath(key, excluded) || isExcludedPath(filepath.Dir(key), excluded)) {
				return true
			}
			srcName, _ := r["source"].(string)
			if srcName == "" {
				srcName = relParent
			}
			cleanSrc := filepath.Clean(strings.TrimSpace(srcName))
			if len(excluded) > 0 && cleanSrc != "" {
				if (filepath.IsAbs(cleanSrc) && (isExcludedPath(cleanSrc, excluded) || isExcludedPath(filepath.Dir(cleanSrc), excluded))) ||
					(!filepath.IsAbs(cleanSrc) && IsExcluded(cleanSrc, excluded)) {
					return true
				}
			}
			relKey, _ := filepath.Rel(root, key) // paths below the chosen folder; the folder's own absolute path is the user's choice
			// The image shows what its text says, and its paths and source name are stored too, so a record with
			// patient data in any of them is left out whole. The resolved manifest path is what the index stores,
			// so it is screened too, not only its alias (D3e).
			if phiguard.Check(phiguard.Field{Name: "text", Text: text}, phiguard.Field{Name: "image", Text: relKey}, phiguard.Field{Name: "source", Text: srcName}, phiguard.Field{Name: "manifest", Text: rel}) != nil ||
				slices.ContainsFunc([]string{key, manPath, srcName}, pathHoldsPatientData) {
				patientData++
				return true
			}
			prev, exists := found[key]
			if !exists || splitOrder[split] > splitOrder[prev.Split] {
				found[key] = ocrRecord{
					Image:      key,
					Text:       Redact(text),
					Source:     srcName,
					SourcePath: manPath,
					Split:      split,
				}
			}
			return true
		})
		if readErr != nil {
			return OCRResult{}, fmt.Errorf("read %s: %w", rel, readErr)
		}
	}

	if len(found) == 0 {
		return OCRResult{Missing: missing, PatientData: patientData}, fmt.Errorf("no image + text pairs found in the folder (%d records pointed at missing images, %d left out for patient data)", missing, patientData)
	}

	keys := make([]string, 0, len(found))
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// The file is keyed by the folder's full path, so two folders with one name (or a Thai name) stay apart.
	rootSum := sha256.Sum256([]byte(root))
	res := OCRResult{
		OutputFile:  filepath.Join(s.OCRDir(), CleanName(filepath.Base(root))+"-"+hex.EncodeToString(rootSum[:6])+".jsonl"),
		Total:       len(found),
		Missing:     missing,
		PatientData: patientData,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, k := range keys {
		rec := found[k]
		switch rec.Split {
		case "train":
			res.Train++
		case "val":
			res.Val++
		case "test":
			res.Test++
		}
		if err := enc.Encode(rec); err != nil {
			return res, err
		}
	}
	unlock, err := s.lockStore()
	if err != nil {
		return res, err
	}
	defer unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return OCRResult{}, err
	}
	// A folder excluded while the scan ran must not be indexed; the old index stays (D3c).
	if now, err := s.readExclusions(); err != nil || !slices.Equal(now, excluded) {
		return OCRResult{}, errors.New("รายการโฟลเดอร์ที่ไม่ใช้เปลี่ยนระหว่างสแกน จึงไม่ได้บันทึก ลองนำเข้าอีกครั้ง")
	}
	// The gate reads the exact index name and bytes, folder paths included (D3g); a held index is not written.
	if err := writeScreened(filepath.Dir(res.OutputFile), filepath.Base(res.OutputFile), buf.Bytes()); err != nil {
		return OCRResult{}, err
	}
	if _, err := s.profileLocked(); err != nil {
		return res, err
	}
	return res, nil
}

// Log appends one manual or MCP prompt/response turn to sessions/<source>/mcp-YYYY-MM-DD.jsonl.
// A turn the patient-data gate flags is refused, not masked: nothing is written.
func (s *Store) Log(source, prompt, response, model string) (string, error) {
	// The source is stored cleaned, where punctuation becomes "-", so that form is checked too (D3f).
	cleanSrc := CleanName(strings.ToLower(strings.TrimSpace(source)))
	if err := phiguard.Check(phiguard.Field{Name: "prompt", Text: prompt}, phiguard.Field{Name: "response", Text: response}, phiguard.Field{Name: "source", Text: source}, phiguard.Field{Name: "source", Text: cleanSrc}, phiguard.Field{Name: "model", Text: model}); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	session := fmt.Sprintf("mcp-%s", now.Format("2006-01-02"))
	ts := now.Format(time.RFC3339)
	var modelPtr *string
	if strings.TrimSpace(model) != "" {
		m := strings.TrimSpace(model)
		modelPtr = &m
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, turn := range []struct {
		role string
		text string
	}{
		{"user", prompt},
		{"assistant", response},
	} {
		if err := enc.Encode(Record{
			Source:  cleanSrc,
			Session: session,
			Role:    turn.role,
			Text:    Redact(turn.text),
			TS:      &ts,
			Model:   modelPtr,
			CWD:     nil,
		}); err != nil {
			return "", err
		}
	}
	// phiguard reads the exact name and lines appended (D3g, D3h).
	rel := filepath.Join(cleanSrc, session+".jsonl")
	if err := phiguard.MkdirAll(s.SessionsDir(), cleanSrc, 0o700); err != nil {
		return "", err
	}
	if err := phiguard.AppendFile(s.SessionsDir(), rel, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	out := filepath.Join(s.SessionsDir(), rel)
	_, _ = s.profileLocked()
	return out, nil
}

// conversationHoldsPatientData screens every string a turn's rows store: text, folder, timestamp and model (D3e).
func conversationHoldsPatientData(msgs []ParsedMessage) bool {
	for _, m := range msgs {
		if holdsPatientData(m.Text) || (m.CWD != nil && pathHoldsPatientData(*m.CWD)) ||
			(m.TS != nil && holdsPatientData(*m.TS)) || (m.Model != nil && holdsPatientData(*m.Model)) {
			return true
		}
	}
	return false
}

// maxMediaPixels bounds a pasted image's decoded size, so a small file cannot unpack into gigabytes.
const maxMediaPixels = 40_000_000

// stillMedia decodes raw as what it is, not as what it was declared, and returns its first frame as PNG.
// storable is true only for a still PNG, JPEG or WebP: the other frames of a GIF or animation are never read.
func stillMedia(raw []byte) (still []byte, storable bool) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxMediaPixels {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return nil, false
	}
	return buf.Bytes(), (format == "png" || format == "jpeg" || format == "webp") && !isAnimatedImage(raw)
}

// isAnimatedImage spots an APNG or animated WebP by its chunk tag anywhere in the file;
// a stray match only drops the file, which is the safe side.
func isAnimatedImage(raw []byte) bool {
	return bytes.Contains(raw, []byte("acTL")) || bytes.Contains(raw, []byte("ANIM"))
}

// IsHeldPatientData reports a Save the patient-data gate held back.
func IsHeldPatientData(err error) bool { return errors.Is(err, errHeldPatientData) }
