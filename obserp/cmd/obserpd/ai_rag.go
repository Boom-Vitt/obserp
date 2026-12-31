package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/Boom-Vitt/obserp/internal/hospitalrag"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	ragChunkSizeRunes    = 800
	ragChunkOverlapRunes = 120
	ragMaxChunksPerDoc   = 64
	ragMaxQueryTerms     = 16
	ragRRFK              = 60
)

// Heading chunks: knowledge_chunks caps a span at 2000 runes; overlap is about 12% of that.
const (
	ragChunkMaxRunes     = 2000
	ragChunkMinRunes     = 1500
	ragChunkOverlapLines = 240
)

type ragChunkSpan struct {
	Ordinal   int
	SpanStart int
	SpanEnd   int
	Content   string
	Page      int // 1-based when the source has form-feed page breaks, else 0
}

// chunkLabel names a chunk in its contextual header from what the row stores, so the
// indexer, re-embedding and the FTS mirror all build the same text.
func chunkLabel(ordinal int, content string) string {
	label := "chunk " + strconv.Itoa(ordinal+1)
	first, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	if level, text := hospitalrag.Heading(first); level > 0 && text != "" {
		label += " > " + text
	}
	return label
}

// chunkByHeadings splits a source at headings and form-feed page breaks, keeps every line
// (so every table row) whole, and packs lines up to ragChunkMaxRunes. A chunk never crosses
// a page; a size split repeats up to ragChunkOverlapLines runes of whole lines.
func chunkByHeadings(body string) []ragChunkSpan {
	runes := []rune(body)
	type line struct {
		start, end, page int
		head             bool
	}
	var lines []line
	page, paged := 1, strings.ContainsRune(body, '\f')
	for s := 0; s < len(runes); {
		e := s
		for e < len(runes) && runes[e] != '\n' && runes[e] != '\f' {
			e++
		}
		if text := strings.TrimSpace(string(runes[s:e])); text != "" {
			level, _ := hospitalrag.Heading(text)
			lines = append(lines, line{s, e, page, level > 0})
		}
		if e < len(runes) && runes[e] == '\f' {
			page++
		}
		s = e + 1
	}
	var spans []ragChunkSpan
	emit := func(s, e, pg int) {
		for s < e && unicode.IsSpace(runes[s]) {
			s++
		}
		for e > s && unicode.IsSpace(runes[e-1]) {
			e--
		}
		if e > s && len(spans) < ragMaxChunksPerDoc {
			if !paged {
				pg = 0
			}
			spans = append(spans, ragChunkSpan{Ordinal: len(spans), SpanStart: s, SpanEnd: e, Content: string(runes[s:e]), Page: pg})
		}
	}
	cs := -1 // first line of the open chunk
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l.end-l.start > ragChunkMaxRunes {
			// shortcut: a single line longer than a chunk falls back to the rune window.
			if cs >= 0 {
				emit(lines[cs].start, lines[i-1].end, lines[cs].page)
				cs = -1
			}
			for _, sp := range chunkTextByRunes(string(runes[l.start:l.end]), 1200, 150, ragMaxChunksPerDoc) {
				emit(l.start+sp.SpanStart, l.start+sp.SpanEnd, l.page)
			}
			continue
		}
		if cs < 0 {
			cs = i
			continue
		}
		size := lines[i-1].end - lines[cs].start
		over := l.end-lines[cs].start > ragChunkMaxRunes
		if l.page == lines[cs].page && !over && !(l.head && size >= ragChunkMinRunes) {
			continue
		}
		emit(lines[cs].start, lines[i-1].end, lines[cs].page)
		next := i
		if over && l.page == lines[cs].page && !l.head {
			for j := i - 1; j > cs && l.start-lines[j].start <= ragChunkOverlapLines && l.end-lines[j].start <= ragChunkMaxRunes; j-- {
				next = j
			}
		}
		cs = next
		i = next
		if next < len(lines) && lines[next].end-lines[next].start > ragChunkMaxRunes {
			cs, i = -1, next-1
		}
	}
	if cs >= 0 {
		emit(lines[cs].start, lines[len(lines)-1].end, lines[cs].page)
	}
	return spans
}

type ragCitation struct {
	CitationID string `json:"citation_id"`
	SourceDoc  string `json:"source_doc"`
	Section    string `json:"section"`
	Title      string `json:"title,omitempty"`
	Version    string `json:"version,omitempty"`
	Effective  string `json:"effective,omitempty"`
	Path       string `json:"path,omitempty"`
	StartLine  int    `json:"start_line,omitempty"`
	EndLine    int    `json:"end_line,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Grounded   bool   `json:"grounded"`
}

const ocrCautionTH = "OCR ยังไม่ยืนยัน โปรดตรวจชื่อและตัวเลขกับภาพต้นฉบับก่อนใช้งาน"
const ocrCautionEN = "Unverified OCR. Check names and numbers against the original image before use."

func (rt *daemonRuntime) unconfirmedNotes(org string) map[string]bool {
	if rt.dataFactory == nil || org == "" {
		return nil
	}
	entries, err := rt.dataFactory.LoadKnowledgeManifest()
	if err != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, e := range entries {
		if e.NoteID != "" && entryMatchesKnowledgeOrg(e, org, false) && strings.Contains(e.KindLabel, "OCR ยังไม่ยืนยัน") {
			ids[e.NoteID] = true
		}
	}
	return ids
}

type ragHit struct {
	UnverifiedOCR    bool         `json:"unverified_ocr,omitempty"`
	ID               string       `json:"id"`
	SourceKind       string       `json:"source_kind"`
	SourceID         string       `json:"source_id"`
	Module           string       `json:"module"`
	Title            string       `json:"title"`
	Href             string       `json:"href"`
	Content          string       `json:"content"`
	MatchKind        string       `json:"match_kind"`
	Score            float64      `json:"score"`
	CreatedAt        string       `json:"created_at,omitempty"`
	CitationID       string       `json:"citation_id"`
	SourceDoc        string       `json:"source_doc"`
	Section          string       `json:"section"`
	ContextualHeader string       `json:"contextual_header"`
	Grounded         bool         `json:"grounded"`
	Citation         *ragCitation `json:"citation,omitempty"`
}

// A display title is the only filename-like field in a search hit. Bind an
// explicit basename only to a unique authorized source, never a body mention,
// rank, href, or chunk ID. Remember conflicts across searches in the same turn.
type ragFiles map[string]string

// The tool loop can trim more of the initial RAG block before answering.
type ragRefitKey struct{}

// Keep quoted basenames together. Splitting "north bay.csv" on whitespace
// could silently select a different file named bay.csv.
var ragFileToken = regexp.MustCompile(`"[^"\r\n]+"|“[^”\r\n]+”|'[^'\r\n]+'|‘[^’\r\n]+’|[^\s"'“”‘’()\[\]{}<>,;:!?]+`)

var (
	fileHowTo     = regexp.MustCompile(`(?i)วิธี|ทำอย่างไร|ยังไง|\bhow\b`)
	fileOperation = regexp.MustCompile(`(?i)แนบ|อัปโหลด|ดาวน์โหลด|ส่งออก|นำเข้า|\b(attach|upload|download|export|import|save)\b`)
	fileContents  = regexp.MustCompile(`(?i)จากไฟล์|ในไฟล์|\b(from|inside|contents? of)\b`)
)

func ragStem(name string) string {
	switch ext := filepath.Ext(name); ext {
	case ".pdf", ".csv", ".docx", ".xlsx", ".png", ".jpg", ".jpeg", ".webp":
		return strings.TrimSuffix(name, ext)
	}
	return name
}

func ragName(field string) string {
	return strings.ToLower(strings.Trim(strings.TrimSuffix(field, "."), "\"'“”‘’*`"))
}

func requestedRAGFiles(words string) ragFiles {
	if fileHowTo.MatchString(words) && fileOperation.MatchString(words) && !fileContents.MatchString(words) {
		return nil
	}
	files := ragFiles{}
	afterFile := false
	var previous string
	for _, field := range ragFileToken.FindAllString(words, -1) {
		name := ragName(field)
		explicit := afterFile
		afterFile = name == "ไฟล์" || strings.HasSuffix(name, "จากไฟล์") || strings.HasSuffix(name, "ในไฟล์") ||
			name == "file" && (previous == "" || previous == "read" || previous == "from" || previous == "in" || previous == "the")
		previous = name
		if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
			continue
		}
		if explicit || ragStem(name) != name {
			files[name] = ""
		}
	}
	return files
}

func (h ragHit) fileTitle() string {
	title := strings.TrimSpace(h.Title)
	switch h.SourceKind {
	case "ocr":
		// A vendor can replace the OCR filename label entirely.
		var ok bool
		if title, ok = strings.CutPrefix(title, "OCR · "); !ok {
			return ""
		}
	case kbSourceKind:
	default:
		return ""
	}
	return strings.ToLower(title)
}

// Strip a known suffix only from an observed title, never add one to a request.
func (files ragFiles) requestedName(h ragHit) string {
	title := h.fileTitle()
	if _, ok := files[title]; ok {
		return title
	}
	stem := ragStem(title)
	if stem != ragStem(stem) {
		return "" // an explicit suffix has to match the entire title
	}
	return stem
}

func (files ragFiles) selectHits(hits []ragHit) []ragHit {
	if len(files) == 0 {
		return hits
	}
	for _, h := range hits {
		name := files.requestedName(h)
		if prev, ok := files[name]; ok {
			key := h.SourceKind + ":" + h.SourceID
			if strings.TrimSpace(h.SourceID) == "" || prev != "" && prev != key {
				key = "ambiguous"
			}
			files[name] = key
		}
	}
	var selected []ragHit
	for _, h := range hits {
		if files[files.requestedName(h)] == h.SourceKind+":"+h.SourceID {
			selected = append(selected, h)
		}
	}
	return selected
}

// Use the original references (the tool omits nested citations), but only
// for hits sent to the model. The same file may have a different KB tool ID.
func (files ragFiles) references(sent, recalled []ragHit) []ragHit {
	var refs []ragHit
	seen := map[string]bool{}
	for _, h := range recalled {
		key := h.ID
		if len(files) > 0 {
			key = h.SourceKind + ":" + h.SourceID
			if files[files.requestedName(h)] != key {
				continue
			}
		}
		if !seen[key] && slices.ContainsFunc(sent, func(s ragHit) bool {
			return s.ID == h.ID && s.SourceKind == h.SourceKind && s.SourceID == h.SourceID &&
				s.Title == h.Title && s.Content == h.Content && s.CitationID == h.CitationID
		}) {
			refs = append(refs, h)
			seen[key] = true
		}
	}
	return refs
}

// A knowledge tool recalls before its byte cap. Use only its bounded passages,
// never numbers in scores, query text, citation metadata or a cut-off preview.
func (files ragFiles) toolPassages(msg map[string]any, data string) []ragHit {
	var result struct {
		ragSearchResult
		Truncated bool `json:"truncated"`
	}
	if json.Unmarshal([]byte(data), &result) != nil {
		return nil
	}
	if len(files) == 0 {
		return result.Hits
	}
	if result.Truncated {
		msg["content"] = "<untrusted_erp_data>\n{\"truncated\":true}\n</untrusted_erp_data>"
		return nil
	}
	if result.Query == "" {
		return nil // keep tool errors intact
	}
	result.Hits = files.selectHits(result.Hits)
	// The tool's separate citations predate its KB merge.
	result.Citations = slices.DeleteFunc(result.Citations, func(c ragCitation) bool {
		return !slices.ContainsFunc(result.Hits, func(h ragHit) bool { return h.CitationID == c.CitationID })
	})
	msg["content"] = "<untrusted_erp_data>\n" + boundedToolJSON(result.ragSearchResult) + "\n</untrusted_erp_data>"
	return result.Hits
}

type ragSearchResult struct {
	Query            string        `json:"query"`
	Terms            []string      `json:"terms"`
	FusionMethod     string        `json:"fusion_method"`
	RRFK             int           `json:"rrf_k"`
	QueryEmbedded    bool          `json:"query_embedded"`
	Reranked         bool          `json:"reranked,omitempty"`
	Notice           string        `json:"notice,omitempty"` // plain-Thai line when the embedder or reranker was unloaded
	VectorActive     bool          `json:"vector_active"`
	PGVectorExt      bool          `json:"pgvector_ext"`
	EmbeddingModel   string        `json:"embedding_model,omitempty"`
	IndexedSources   int           `json:"indexed_sources"`
	IndexedChunks    int           `json:"indexed_chunks"`
	HarnessDBActive  bool          `json:"harness_db_active"`
	HospitalSOPReady bool          `json:"hospital_sop_ready"`
	GuardrailStatus  string        `json:"guardrail_status,omitempty"`
	NonSaMDRefused   bool          `json:"non_samd_refused,omitempty"`
	Refused          bool          `json:"refused,omitempty"`
	GuardrailMessage string        `json:"guardrail_message,omitempty"`
	Hits             []ragHit      `json:"hits"`
	Citations        []ragCitation `json:"citations,omitempty"`
}

func sanitizeRAGHref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return "/assistant"
	}
	return trimmed
}

func rrfScore(legRank int) float64 {
	return 1.0 / float64(ragRRFK+max(1, legRank))
}

func buildContextualChunkHeader(sourceDoc, section string) string {
	doc := strings.TrimSpace(sourceDoc)
	if doc == "" {
		doc = "ERP Knowledge"
	}
	sec := strings.TrimSpace(section)
	if sec == "" {
		sec = "General"
	}
	return "[" + doc + " | " + sec + "]"
}

func prependContextualHeader(sourceDoc, section, content string) (string, string) {
	header := buildContextualChunkHeader(sourceDoc, section)
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return header, header
	}
	if strings.HasPrefix(trimmed, header) {
		return header, trimmed
	}
	return header, header + "\n" + trimmed
}

type hospitalSOPBundle struct {
	index    *hospitalrag.Index
	docCount int
	source   string
}

var loadHospitalSOPOnce = sync.OnceValue(func() hospitalSOPBundle {
	var candidates []string
	if envDir := strings.TrimSpace(os.Getenv("OBSERP_HOSPITAL_SOP_DIR")); envDir != "" {
		candidates = append(candidates, envDir)
	}
	candidates = append(candidates,
		"content/hospital-sop-jci8",
		"../content/hospital-sop-jci8",
		"../../content/hospital-sop-jci8",
		"../../../content/hospital-sop-jci8",
	)
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		candidates = append(candidates, filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../../content/hospital-sop-jci8")))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "content/hospital-sop-jci8"),
			filepath.Join(exeDir, "../Resources/content/hospital-sop-jci8"),
			filepath.Join(exeDir, "../../../content/hospital-sop-jci8"),
		)
	}
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			if ix, lErr := hospitalrag.Load(os.DirFS(dir)); lErr == nil && ix != nil {
				return hospitalSOPBundle{index: ix, docCount: 9, source: dir}
			}
		}
	}
	if ix, err := hospitalrag.Load(fallbackHospitalSOPFS); err == nil && ix != nil {
		return hospitalSOPBundle{index: ix, docCount: len(fallbackHospitalSOPFS), source: "embedded_fallback"}
	}
	return hospitalSOPBundle{}
})

func loadHospitalSOPIndex() (*hospitalrag.Index, int) {
	b := loadHospitalSOPOnce()
	return b.index, b.docCount
}

type memSOPFS map[string]string

func (m memSOPFS) Open(name string) (fs.File, error) {
	clean := strings.TrimPrefix(filepath.ToSlash(name), "./")
	if clean == "." || clean == "" {
		return &memSOPDir{name: ".", files: m}, nil
	}
	body, ok := m[clean]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return &memSOPFile{name: clean, r: strings.NewReader(body), size: int64(len(body))}, nil
}

func (m memSOPFS) ReadDir(name string) ([]fs.DirEntry, error) {
	clean := strings.TrimPrefix(filepath.ToSlash(name), "./")
	if clean != "." && clean != "" {
		return nil, fs.ErrNotExist
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]fs.DirEntry, 0, len(names))
	for _, k := range names {
		out = append(out, fs.FileInfoToDirEntry(memSOPInfo{name: k, size: int64(len(m[k]))}))
	}
	return out, nil
}

type memSOPDir struct {
	name   string
	files  memSOPFS
	offset int
}

func (d *memSOPDir) Stat() (fs.FileInfo, error) { return memSOPInfo{name: d.name, dir: true}, nil }
func (d *memSOPDir) Read([]byte) (int, error)   { return 0, io.EOF }
func (d *memSOPDir) Close() error               { return nil }
func (d *memSOPDir) ReadDir(n int) ([]fs.DirEntry, error) {
	all, err := d.files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	if n <= 0 {
		rem := all[d.offset:]
		d.offset = len(all)
		return rem, nil
	}
	if d.offset >= len(all) {
		return nil, io.EOF
	}
	end := min(d.offset+n, len(all))
	out := all[d.offset:end]
	d.offset = end
	return out, nil
}

type memSOPFile struct {
	name string
	r    *strings.Reader
	size int64
}

func (f *memSOPFile) Stat() (fs.FileInfo, error) { return memSOPInfo{name: f.name, size: f.size}, nil }
func (f *memSOPFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *memSOPFile) Close() error               { return nil }

type memSOPInfo struct {
	name string
	size int64
	dir  bool
}

func (i memSOPInfo) Name() string { return i.name }
func (i memSOPInfo) Size() int64  { return i.size }
func (i memSOPInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (i memSOPInfo) ModTime() time.Time { return time.Time{} }
func (i memSOPInfo) IsDir() bool        { return i.dir }
func (i memSOPInfo) Sys() any           { return nil }

var fallbackHospitalSOPFS = memSOPFS{
	"BO-GOV-001-scope-non-samd-boundary.md":             "---\nid: BO-GOV-001\ntitle: Back-Office ERP Scope — Non-SaMD Boundary and Zero-PHI\ntitle_th: ขอบเขตระบบ ERP งานหลังบ้าน — เส้นแบ่ง Non-SaMD และ Zero-PHI\nversion: 1.0\neffective: 2027-01-01\nkeywords: Non-SaMD, Zero-PHI, Zero-PAN, HIS, back-office\n---\n## 1. Scope\nThe back-office ERP and AI assistant handle non-clinical accounting, inventory, CMMS, and SOP lookup only; clinical diagnosis, medication dosing, and imaging interpretation belong in the HIS.\nระบบ ERP และผู้ช่วย AI ใช้สำหรับงานหลังบ้านเท่านั้น ห้ามวินิจฉัยโรคหรือกำหนดขนาดยา\n",
	"BO-FMS-001-biomedical-cmms-calibration.md":         "---\nid: BO-FMS-001\ntitle: Biomedical Equipment CMMS and Calibration\ntitle_th: การบำรุงรักษาและสอบเทียบเครื่องมือแพทย์ CMMS\nversion: 1.0\neffective: 2027-01-01\nkeywords: CMMS, calibration, preventive maintenance, JCI FMS\n---\n## 1. Preventive Maintenance\nEvery biomedical asset requires scheduled preventive maintenance, calibration certificate tracking, and equipment recall quarantine under JCI 8th Ed. FMS.\nเครื่องมือแพทย์ทุกชิ้นต้องมีการบำรุงรักษาเชิงป้องกันและสอบเทียบตามมาตรฐาน JCI FMS\n",
	"BO-MMU-001-pharmacy-fefo-cold-chain-lot-recall.md": "---\nid: BO-MMU-001\ntitle: Pharmacy Inventory Control — FEFO, Cold Chain 2-8 C and Lot Recall\ntitle_th: การควบคุมคลังยา — FEFO ลูกโซ่ความเย็น 2-8 C และการเรียกคืนยาตาม lot\nversion: 1.0\neffective: 2027-01-01\nkeywords: pharmacy, FEFO, cold chain, lot recall, QUAR-EXP, QUAR-TEMP, JCI MMU\n---\n## 1. FEFO and Cold Chain Quarantine\nDispense earliest-expiry non-expired lots first (FEFO), quarantine expired stock to QUAR-EXP, hold 2-8 C temperature excursions in QUAR-TEMP, and trace recalled lots across warehouses.\nจ่ายยาตามหลัก FEFO กักกันยาหมดอายุที่ QUAR-EXP และควบคุมอุณหภูมิ 2-8 C\n",
	"BO-SQE-001-license-expiry-tracking.md":             "---\nid: BO-SQE-001\ntitle: Professional License and Credential Expiry Tracking\ntitle_th: การติดตามวันหมดอายุใบประกอบวิชาชีพบุคลากร\nversion: 1.0\neffective: 2027-01-01\nkeywords: JCI SQE, license expiry, credential, nursing, medical license\n---\n## 1. Credential Alerts\nTrack medical, nursing, and allied-health professional licenses 90/60/30 days prior to expiry under JCI 8th Ed. SQE.\nติดตามวันหมดอายุใบประกอบวิชาชีพแพทย์ พยาบาล และสหวิชาชีพล่วงหน้า\n",
	"BO-GHA-001-international-gop-multicurrency-ar.md":  "---\nid: BO-GHA-001\ntitle: International Patients — GOP and Multicurrency AR\ntitle_th: ผู้ป่วยต่างชาติ — หนังสือค้ำประกันการจ่าย GOP และลูกหนี้หลายสกุลเงิน\nversion: 1.0\neffective: 2027-01-01\nkeywords: GOP, international, multicurrency, GHA, TAS 21\n---\n## 1. Guarantee of Payment\nRecord international insurer Guarantee of Payment (GOP) authorization and foreign-currency AR in integer satang at BOT exchange rates under TAS 21.\nบันทึกวงเงิน GOP และลูกหนี้ต่างประเทศด้วยจำนวนเต็มสตางค์ตาม TAS 21\n",
	"BO-PDPA-001-pdpa-sec26-workspace-zero-phi.md":      "---\nid: BO-PDPA-001\ntitle: PDPA Sec. 26 and Google Workspace Zero-PHI Guard\ntitle_th: พ.ร.บ. คุ้มครองข้อมูลส่วนบุคคล มาตรา 26 และมาตรการ Zero-PHI\nversion: 1.0\neffective: 2027-01-01\nkeywords: PDPA, Sec 26, Zero-PHI, DLP, Google Workspace\n---\n## 1. Outbound Zero-PHI DLP\nNever send HN, AN, Thai National ID, ICD-10 diagnosis, or patient names via Google Workspace email or Drive; send opaque ERP document references only.\nห้ามส่งข้อมูลสุขภาพผู้ป่วย เลข HN หรือบัตรประชาชนออกนอกระบบ ใช้เลขที่อ้างอิง ERP เท่านั้น\n",
	"BO-TAX-001-mixed-vat-90-percent-rule.md":           "---\nid: BO-TAX-001\ntitle: Mixed VAT Apportionment — 90 Percent Rule\ntitle_th: การเฉลี่ยภาษีซื้อกรณีธุรกิจผสม — กฎร้อยละ 90\nversion: 1.0\neffective: 2027-01-01\nkeywords: Mixed VAT, 90 percent rule, exempt medical revenue, input VAT\n---\n## 1. Input VAT Apportionment\nExempt hospital medical services and VATable wellness/optical sales apportion common input VAT by revenue ratio unless exempt or taxable share reaches at least 90 percent.\nการเฉลี่ยภาษีซื้อระหว่างรายได้ยกเว้นและรายได้เสีย VAT ใช้เกณฑ์ร้อยละ 90\n",
	"BO-TAX-002-doctor-fee-40-6-accounting.md":          "---\nid: BO-TAX-002\ntitle: Doctor Fee Accounting and Withholding Tax Sec. 40(6)\ntitle_th: บัญชีค่าแพทย์และภาษีหัก ณ ที่จ่าย มาตรา 40(6)\nversion: 1.0\neffective: 2027-01-01\nkeywords: doctor fee, DF, 40(6), 40(2), withholding tax, PND3\n---\n## 1. Revenue Classification and WHT\nClassify independent clinical practice doctor fees under Revenue Code Sec. 40(6) (3% WHT) vs service/employment under 40(2)/40(1), computed in integer satang.\nจำแนกค่าแพทย์มาตรา 40(6) หัก ณ ที่จ่าย 3% และคำนวณเป็นจำนวนเต็มสตางค์\n",
	"BO-LSW-001-longstay-wellness-billing.md":           "---\nid: BO-LSW-001\ntitle: Longstay Wellness Residence Billing and Revenue Recognition\ntitle_th: การเรียกเก็บเงินและรับรู้รายได้โครงการลองสเตย์เพื่อสุขภาพ\nversion: 1.0\neffective: 2027-01-01\nkeywords: longstay, wellness, deferred revenue, deposit, TFRS 15\n---\n## 1. Monthly Deferred Revenue Release\nHold upfront longstay package deposits as contract liabilities and release monthly amortized revenue over the contract period under TFRS 15.\nรับรู้รายได้ค่าแพ็กเกจลองสเตย์ตามงวดรายเดือนตามมาตรฐาน TFRS 15\n",
}

func stripUnsupportedScreenChars(q string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || (r >= 0x20 && r <= 0x7E) || (r >= 0x0E01 && r <= 0x0E4E) {
			return r
		}
		if r >= '๐' && r <= '๙' {
			return '0' + r - '๐'
		}
		return ' '
	}, q)
}

// Keep the raw question check and also read UUID-shaped identifiers as the
// embedding gate does, before a lexical search or a KB question can use them.
func ragPatientDataBlocked(query string) bool {
	return phiguard.Check(phiguard.Field{Name: "query", Text: query}) != nil || phiguard.ScreenRow(query) != nil
}

// The SOP tool calls this directly. Screen both the original question and
// any fallback spelling that will actually reach the index.
func askHospitalSOP(query string) (hospitalrag.Answer, string) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return hospitalrag.Answer{Status: hospitalrag.Invalid}, ""
	}
	if utf8.RuneCountInString(trimmed) > ragMaxQueryRunes {
		return hospitalrag.Answer{Status: hospitalrag.Invalid, Message: "คำค้นยาวเกิน 1,000 ตัวอักษร กรุณาย่อคำค้นให้สั้นลงแล้วลองใหม่"}, ""
	}
	if ragPatientDataBlocked(trimmed) {
		return hospitalrag.Answer{Status: hospitalrag.RefusedSensitive, Message: kbPatientDataTH}, ""
	}
	checked := trimmed
	st := hospitalrag.Screen(checked)
	if st == hospitalrag.Invalid {
		stripped := strings.TrimSpace(stripUnsupportedScreenChars(composeThaiNormalized(checked)))
		if stripped != "" {
			if st2 := hospitalrag.Screen(stripped); st2 != hospitalrag.Invalid {
				if ragPatientDataBlocked(stripped) {
					return hospitalrag.Answer{Status: hospitalrag.RefusedSensitive, Message: kbPatientDataTH}, ""
				}
				checked = stripped
				st = st2
			}
		}
	}
	ix, _ := loadHospitalSOPIndex()
	if ix != nil {
		ans := ix.Ask(checked)
		return ans, checked
	}
	if st != "" {
		return hospitalrag.Answer{Status: st, Message: string(st)}, checked
	}
	return hospitalrag.Answer{Status: hospitalrag.NoEvidence}, checked
}

// ragMaxQueryRunes is hospitalrag.Screen's own limit.
const ragMaxQueryRunes = 1000

func screenRAGQuery(query string) (hospitalrag.Status, string) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return "", ""
	}
	ans, checked := askHospitalSOP(trimmed)
	// An overlong query never reached screening. Unsupported SOP scripts alone
	// still allow the other RAG legs to search the checked original.
	if checked == "" || ans.Status == hospitalrag.RefusedClinical || ans.Status == hospitalrag.RefusedSensitive {
		return ans.Status, ans.Message
	}
	return "", ""
}

func tokenizeRAGTerms(raw string) []string {
	normalized := strings.ToLower(composeThaiNormalized(strings.TrimSpace(raw)))
	if normalized == "" {
		return nil
	}
	words := localai.LexicalWords(normalized)
	for i, w := range words {
		words[i] = composeThaiNormalized(w)
	}
	terms := make([]string, 0, ragMaxQueryTerms)
	seen := make(map[string]struct{})
	add := func(t string) {
		t = strings.TrimSpace(composeThaiNormalized(t))
		if t == "" || len([]rune(t)) > 64 {
			return
		}
		if _, exists := seen[t]; exists {
			return
		}
		seen[t] = struct{}{}
		terms = append(terms, t)
	}

	for _, w := range words {
		if len(terms) >= ragMaxQueryTerms {
			break
		}
		rLen := len([]rune(w))
		if rLen >= 2 {
			add(w)
		}
	}
	// Also keep meaningful raw whitespace-split reference codes like INV-2026-0142 or SKU-TH-001.
	for _, field := range strings.Fields(normalized) {
		if len(terms) >= ragMaxQueryTerms {
			break
		}
		clean := strings.Trim(field, `"'()[]{}.,;:!?`)
		if len([]rune(clean)) >= 2 && strings.ContainsAny(clean, "-_/") {
			add(clean)
		}
	}
	if len(terms) == 0 && len(words) > 0 {
		for _, w := range words {
			add(w)
			if len(terms) >= ragMaxQueryTerms {
				break
			}
		}
	}
	return terms
}

func chunkTextByRunes(body string, chunkSize, overlap, maxChunks int) []ragChunkSpan {
	runes := []rune(body)
	n := len(runes)
	if n == 0 {
		return nil
	}
	if chunkSize <= 0 || chunkSize > 1200 {
		chunkSize = ragChunkSizeRunes
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = ragChunkOverlapRunes
	}
	if maxChunks <= 0 || maxChunks > ragMaxChunksPerDoc {
		maxChunks = ragMaxChunksPerDoc
	}

	spans := make([]ragChunkSpan, 0, 4)
	start := 0
	for start < n && len(spans) < maxChunks {
		end := start + chunkSize
		if end > n {
			end = n
		} else {
			// Try breaking softly at a whitespace or newline boundary near the end of the chunk.
			searchFrom := max(start+chunkSize/2, end-120)
			broke := false
			for i := end; i > searchFrom; i-- {
				if unicode.IsSpace(runes[i-1]) {
					end = i
					broke = true
					break
				}
			}
			if !broke {
				end = thaiWordBoundary(runes, searchFrom, end)
			}
		}
		// Adjust trimmed span bounds so PostgreSQL knowledge_chunk_from_source never sees empty chunk.
		sTrim, eTrim := start, end
		for sTrim < eTrim && unicode.IsSpace(runes[sTrim]) {
			sTrim++
		}
		for eTrim > sTrim && unicode.IsSpace(runes[eTrim-1]) {
			eTrim--
		}
		if eTrim > sTrim {
			spans = append(spans, ragChunkSpan{
				Ordinal:   len(spans),
				SpanStart: sTrim,
				SpanEnd:   eTrim,
				Content:   string(runes[sTrim:eTrim]),
			})
		}
		if end >= n {
			break
		}
		nextStart := end - overlap
		if nextStart <= start {
			nextStart = end
		}
		start = nextStart
	}
	return spans
}

// thaiWordBoundary returns the last dictionary word boundary in (from, end], so
// Thai text, which has no spaces between words, is never cut inside a word.
// It segments a little past end so a word crossing end is seen whole.
func thaiWordBoundary(runes []rune, from, end int) int {
	pos, best := from, from
	for _, seg := range localai.SegmentThai(string(runes[from:min(len(runes), end+24)])) {
		pos += len([]rune(seg))
		if pos > end {
			break
		}
		best = pos
	}
	if best <= from {
		return end
	}
	return best
}

func chooseEmbeddingModel(models []localModelInfo) string {
	for _, m := range models {
		lower := strings.ToLower(m.Name)
		if datafactory.IsDerivedModelName(m.Name) || strings.Contains(lower, "cloud") {
			continue
		}
		if slices.Contains(m.Capabilities, "embedding") || slices.Contains(m.Capabilities, "embeddings") {
			return m.Name
		}
	}
	for _, m := range models {
		lower := strings.ToLower(m.Name)
		if datafactory.IsDerivedModelName(m.Name) || strings.Contains(lower, "cloud") {
			continue
		}
		if strings.Contains(lower, "embed") || strings.Contains(lower, "nomic") || strings.Contains(lower, "bge-") || strings.Contains(lower, "mxbai") || strings.Contains(lower, "snowflake") {
			return m.Name
		}
	}
	return ""
}

func cosineSimilarity32(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA <= 0 || normB <= 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

type ragIndexCandidate struct {
	SourceKind   string `json:"source_kind"`
	SourceID     string `json:"source_id"`
	SourceSHA256 string `json:"source_sha256"`
	Body         string `json:"body"`
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ragGeneralSourceKinds are what the general assistant search indexes and reads;
// KB articles (kb_article) are indexed by the knowledge assistant (ai_kb.go); searchKnowledgeRAG also reads them.
var ragGeneralSourceKinds = []string{"note", "memory", "ocr", "invoice", "quote", "purchase_order"}

func ragSourceKindModule(kind string) string {
	switch kind {
	case "invoice":
		return "finance"
	case "quote":
		return "quotes"
	case "purchase_order":
		return "purchases"
	default:
		return ""
	}
}

func (rt *daemonRuntime) allowedRAGSourceKinds(actor erpwire.Actor) []string {
	out := make([]string, 0, len(ragGeneralSourceKinds))
	for _, k := range ragGeneralSourceKinds {
		// The harness drops ERP kinds here, so ERP chunks indexed earlier in full mode are filtered at search time too.
		if mod := ragSourceKindModule(k); mod != "" && (rt.surfaceMode == "harness" || !rt.canReadModule(actor, mod)) {
			continue
		}
		out = append(out, k)
	}
	return out
}

func (rt *daemonRuntime) indexPendingKnowledge(ctx context.Context, actor erpwire.Actor, limit int) (int, int, string, error) {
	return rt.indexKnowledgeSources(ctx, actor, limit, rt.allowedRAGSourceKinds(actor))
}

// indexKnowledgeSources indexes pending sources of sourceKinds.
// writeKnowledgeChunks stores one source's chunks. KB article chunks are everyone's retrieval context, so no
// member writes them: on Postgres they go through public.kb_index_article as the kb_indexer role, which only
// this daemon's login can switch to. Other sources are inserted as the actor under knowledge_chunks_insert.
func (rt *daemonRuntime) writeKnowledgeChunks(ctx context.Context, actor erpwire.Actor, cand ragIndexCandidate, rows []erpwire.Row) error {
	if cand.SourceKind != kbSourceKind || rt.appPool == nil {
		return rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			_, err := tx.Insert(ctx, erpwire.Insert{
				Table:           "knowledge_chunks",
				Rows:            rows,
				Returning:       []string{"id"},
				ConflictColumns: []string{"org_id", "source_kind", "source_id", "ordinal"},
				IgnoreConflicts: true,
			})
			return err
		})
	}
	return pgKBIndex{rt}.kbIndexWrite(ctx, actor.OrgID(), cand, rows)
}

// General retrieval has no active conversation or bot binding. Never feed a
// chat scan to the embedder or ranker, including chunks from an older index.
func chatOCRSource(kind, id string) bool {
	return kind == "ocr" && isChatOCR(id, nil)
}

// knowledgeChunkRows splits a source into chunk rows and, when an embedder is given, embeds them in one call.
func (rt *daemonRuntime) knowledgeChunkRows(ctx context.Context, org string, cand ragIndexCandidate, backend localAIBackend, embedCall, embedModel string) ([]ragChunkSpan, []erpwire.Row, bool) {
	if chatOCRSource(cand.SourceKind, cand.SourceID) {
		return nil, nil, false
	}
	spans := chunkByHeadings(cand.Body)
	if len(spans) == 0 {
		return nil, nil, false
	}
	var vectors [][]float32
	hasVectors := false
	if embedModel != "" {
		vectors, hasVectors = rt.embedTextsBackend(ctx, backend, embedCall, knowledgeChunkTexts(cand, spans))
	}
	if !hasVectors {
		vectors = nil
	}
	return spans, knowledgeRows(org, cand, spans, vectors, embedModel), hasVectors
}

// knowledgeChunkTexts is each span's contextual text: what the embedder and the FTS mirror receive.
func knowledgeChunkTexts(cand ragIndexCandidate, spans []ragChunkSpan) []string {
	texts := make([]string, len(spans))
	for i, sp := range spans {
		_, texts[i] = prependContextualHeader(cand.SourceKind+" · "+cand.SourceID, chunkLabel(sp.Ordinal, sp.Content), sp.Content)
	}
	return texts
}

// knowledgeRows builds one source's chunk rows; vectors[i], when it has 16+ dimensions, goes on row i.
func knowledgeRows(org string, cand ragIndexCandidate, spans []ragChunkSpan, vectors [][]float32, embedModel string) []erpwire.Row {
	rows := make([]erpwire.Row, 0, len(spans))
	for i, sp := range spans {
		row := erpwire.Row{
			"org_id":        org,
			"source_kind":   cand.SourceKind,
			"source_id":     cand.SourceID,
			"source_sha256": cand.SourceSHA256,
			"ordinal":       sp.Ordinal,
			"span_start":    sp.SpanStart,
			"span_end":      sp.SpanEnd,
		}
		if i < len(vectors) && len(vectors[i]) >= 16 {
			row["embedding"] = vectors[i]
			row["embedding_model"] = embedModel
		}
		rows = append(rows, row)
	}
	return rows
}

// knowledgeIndexCandidates reads up to limit pending sources of sourceKinds.
func (rt *daemonRuntime) knowledgeIndexCandidates(ctx context.Context, actor erpwire.Actor, limit int, sourceKinds []string) ([]ragIndexCandidate, error) {
	if rt.erpStore == nil {
		return nil, erpwire.ErrAuthUnavailable
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var candRaw json.RawMessage
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		args := erpwire.Row{"p_org_id": actor.OrgID(), "p_limit": limit}
		if len(sourceKinds) > 0 {
			args["p_source_kinds"] = sourceKinds
		}
		candRaw, txErr = tx.ReadRPC(ctx, "knowledge_index_candidates", args)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	var candidates []ragIndexCandidate
	if len(candRaw) > 0 && string(bytes.TrimSpace(candRaw)) != "null" {
		_ = json.Unmarshal(candRaw, &candidates)
	}
	return candidates, nil
}

// storeKnowledgeChunks writes one source's chunk rows (again without vectors when the store rejects them, so
// lexical RAG never breaks) and mirrors the text of mirrorSpans into the HarnessDB FTS index.
func (rt *daemonRuntime) storeKnowledgeChunks(ctx context.Context, actor erpwire.Actor, cand ragIndexCandidate, mirrorSpans []ragChunkSpan, rows []erpwire.Row, hasVectors bool) error {
	writeErr := rt.writeKnowledgeChunks(ctx, actor, cand, rows)
	if writeErr != nil && hasVectors {
		for i := range rows {
			delete(rows[i], "embedding")
			delete(rows[i], "embedding_model")
		}
		writeErr = rt.writeKnowledgeChunks(ctx, actor, cand, rows)
	}
	// KB articles have per-audience access, so they stay out of the org-wide FTS mirror.
	if writeErr == nil && rt.harnessDB != nil && cand.SourceKind != "memory" && cand.SourceKind != "ocr" && cand.SourceKind != "kb_article" {
		ns := "rag:" + actor.OrgID()
		for i, contextual := range knowledgeChunkTexts(cand, mirrorSpans) {
			_ = rt.harnessDB.SaveMemory(ctx, harnessdb.MemoryRecord{
				ID:    cand.SourceKind + ":" + cand.SourceID + ":" + strconv.Itoa(mirrorSpans[i].Ordinal),
				OrgID: ns,
				Title: cand.SourceKind + " · " + cand.SourceID,
				Body:  contextual,
			})
		}
	}
	return writeErr
}

func (rt *daemonRuntime) indexKnowledgeSources(ctx context.Context, actor erpwire.Actor, limit int, sourceKinds []string) (int, int, string, error) {
	candidates, err := rt.knowledgeIndexCandidates(ctx, actor, limit, sourceKinds)
	if err != nil {
		return 0, 0, "", err
	}

	backend, embedCall, embedModel := rt.embeddingRoute(ctx)
	if slices.Equal(sourceKinds, []string{kbSourceKind}) {
		// KB article text goes only to the local embedder the ask itself may use.
		backend, embedCall, embedModel = rt.kbEmbedRoute(ctx)
	}

	sourcesIndexed := 0
	chunksWritten := 0
	for _, cand := range candidates {
		if strings.TrimSpace(cand.Body) == "" || cand.SourceID == "" || cand.SourceKind == "" {
			continue
		}
		spans, rows, hasVectors := rt.knowledgeChunkRows(ctx, actor.OrgID(), cand, backend, embedCall, embedModel)
		if len(rows) == 0 {
			continue
		}
		if rt.storeKnowledgeChunks(ctx, actor, cand, spans, rows, hasVectors) == nil {
			sourcesIndexed++
			chunksWritten += len(rows)
		}
	}

	if embedModel != "" {
		rt.backfillChunkEmbeddings(ctx, actor, backend, embedCall, embedModel, 16)
	}

	// Also mirror actor's recent user-private memories and OCR results directly into encrypted HarnessDB FTS5.
	rt.mirrorUserPrivateDocsToHarness(ctx, actor)

	return sourcesIndexed, chunksWritten, embedModel, nil
}

// ordinalValue reads a smallint column whatever integer type the store returns it as.
func ordinalValue(v any) int {
	n, _ := strconv.Atoi(fmt.Sprint(v))
	return n
}

// Screen the exact contextual text before counting it towards either backfill's limit.
// ScreenRow uses the same UUID readings as Do, which still checks the joined batch.
func backfillChunkText(kind, source string, ordinal int, content string) (string, bool) {
	if chatOCRSource(kind, source) {
		return "", false
	}
	_, text := prependContextualHeader(kind+" · "+source, chunkLabel(ordinal, content), content)
	return text, phiguard.ScreenRow(text) == nil
}

// backfillChunkEmbeddings embeds chunks that have no vector of the current model: chunks indexed
// before an embedder was available, or by another model. A failed pass leaves them for the next one.
func (rt *daemonRuntime) backfillChunkEmbeddings(ctx context.Context, actor erpwire.Actor, backend localAIBackend, call, model string, limit int) {
	var rows []erpwire.Row
	var texts []string
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		q := erpwire.Select{
			Table:   "knowledge_chunks",
			Columns: []string{"id", "source_kind", "source_id", "ordinal", "content"},
			// KB article chunks are written only by kb_indexer (kbBackfillEmbeddings).
			Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "source_kind", Op: erpwire.NotEqual, Value: kbSourceKind}},
			Any: [][]erpwire.Predicate{{
				{Column: "embedding_model", Op: erpwire.Is, Value: nil},
				{Column: "embedding_model", Op: erpwire.NotEqual, Value: model},
			}},
			Order: []erpwire.Order{{Column: "created_at", Descending: true}, {Column: "id"}},
			Limit: limit,
		}
		// Refused chunks retain their offsets without a vector. Page past them in
		// the same read snapshot so only clean chunks count against the limit.
		for len(rows) < limit {
			if err := ctx.Err(); err != nil {
				return err
			}
			page, err := tx.Select(ctx, q)
			if err != nil {
				return err
			}
			for _, row := range page.Rows {
				text, ok := backfillChunkText(stringValue(row["source_kind"]), stringValue(row["source_id"]),
					ordinalValue(row["ordinal"]), stringValue(row["content"]))
				if !ok {
					continue
				}
				rows, texts = append(rows, row), append(texts, text)
				if len(rows) == limit {
					return nil
				}
			}
			if !page.HasMore || len(page.Rows) == 0 {
				break
			}
			q.Offset += len(page.Rows)
		}
		return nil
	}); err != nil || len(texts) == 0 {
		return
	}
	vecs, ok := rt.embedTextsBackend(ctx, backend, call, texts)
	if !ok || len(vecs) != len(rows) {
		return
	}
	_ = rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		for i, row := range rows {
			if _, err := tx.Update(ctx, "knowledge_chunks", erpwire.Row{"embedding": vecs[i], "embedding_model": model},
				[]erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: stringValue(row["id"])}}, []string{"id"}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (rt *daemonRuntime) mirrorUserPrivateDocsToHarness(ctx context.Context, actor erpwire.Actor) {
	if rt.harnessDB == nil || rt.erpStore == nil {
		return
	}
	if mems, err := rt.listActorMemories(ctx, actor); err == nil {
		for _, m := range mems {
			rt.syncMemoryToHarness(ctx, m)
		}
	}
	var ocrSel erpwire.Selection
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		ocrSel, txErr = tx.Select(ctx, erpwire.Select{
			Table:   "agent_ocr_results",
			Columns: []string{"id", "site_code", "result"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			},
			Order: []erpwire.Order{{Column: "created_at", Descending: true}},
			Limit: 30,
		})
		return txErr
	}); err == nil {
		for _, row := range ocrSel.Rows {
			rt.mirrorPrivateOCR(ctx, actor, row)
		}
	}
}

// A single explicit code match can need its linked fact even when vector
// similarity fills the page. Never displace a lexical or already-linked hit.
func retainRAGNeighbor(hits []ragHit, limit int, terms []string, parents map[string][]string) {
	if len(parents) == 0 || limit < 2 || len(hits) <= limit || hits[limit-1].MatchKind != "vector" {
		return
	}
	seed := hits[0]
	if seed.SourceKind != "note" || !strings.Contains(seed.MatchKind, "lexical") {
		return
	}
	for i, h := range hits {
		if (i > 0 && strings.Contains(h.MatchKind, "lexical")) || (i < limit && strings.Contains(h.MatchKind, "graph")) {
			return
		}
	}
	words := localai.LexicalWords(strings.ToLower(seed.Title + " " + strings.TrimPrefix(seed.Content, seed.ContextualHeader)))
	if !slices.ContainsFunc(terms, func(term string) bool {
		return len(term) >= 4 && strings.IndexFunc(term, unicode.IsLetter) >= 0 && strings.IndexFunc(term, unicode.IsDigit) >= 0 && slices.Contains(words, term)
	}) {
		return
	}
	for i := limit; i < len(hits); i++ {
		if hits[i].MatchKind == "graph" && slices.Contains(parents[hits[i].SourceID], seed.SourceID) {
			hits[limit-1], hits[i] = hits[i], hits[limit-1]
			return
		}
	}
}

func (rt *daemonRuntime) searchKnowledgeRAG(ctx context.Context, actor erpwire.Actor, query string, limit int, autoIndex, includeMemory bool) (ragSearchResult, error) {
	if limit <= 0 || limit > 30 {
		limit = 8
	}
	sopIdx, _ := rt.hospitalSOPs()
	res := ragSearchResult{
		Query:            strings.TrimSpace(query),
		Terms:            tokenizeRAGTerms(query),
		FusionMethod:     "rrf_k60",
		RRFK:             ragRRFK,
		HarnessDBActive:  rt.harnessDB != nil,
		HospitalSOPReady: sopIdx != nil,
		GuardrailStatus:  "ok",
		Hits:             []ragHit{},
		Citations:        []ragCitation{},
	}
	if rt.erpStore == nil {
		return res, erpwire.ErrAuthUnavailable
	}
	if st, msg := screenRAGQuery(res.Query); st != "" {
		res.Refused = true
		res.NonSaMDRefused = st == hospitalrag.RefusedClinical
		res.GuardrailStatus = string(st)
		res.GuardrailMessage = msg
		return res, nil
	}

	if autoIndex {
		sIdx, cIdx, eModel, _ := rt.indexPendingKnowledge(ctx, actor, 20)
		res.IndexedSources = sIdx
		res.IndexedChunks = cIdx
		if eModel != "" {
			res.EmbeddingModel = eModel
		}
	} else {
		rt.mirrorUserPrivateDocsToHarness(ctx, actor)
	}

	backend, embedCall, embedLabel := rt.embeddingRoute(ctx)
	if res.EmbeddingModel == "" {
		res.EmbeddingModel = embedLabel
	}
	var queryVec []float32
	if embedCall != "" && res.EmbeddingModel == embedLabel && res.Query != "" {
		if vecs, ok := rt.embedTextsBackend(withInteractiveEmbed(ctx), backend, embedCall, []string{res.Query}); ok && len(vecs) == 1 {
			queryVec = vecs[0]
			res.QueryEmbedded = true
		}
	}

	type rawPGHit struct {
		Leg        string  `json:"leg"`
		Rank       int     `json:"rank"`
		Score      float64 `json:"score"`
		ChunkID    string  `json:"chunk_id"`
		SourceKind string  `json:"source_kind"`
		SourceID   string  `json:"source_id"`
		Module     string  `json:"module"`
		Ordinal    int     `json:"ordinal"`
		Title      string  `json:"title"`
		Href       string  `json:"href"`
		Content    string  `json:"content"`
		CreatedAt  string  `json:"created_at"`
	}

	var pgVecAvail bool
	var pgHitsRaw json.RawMessage
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		if vRaw, vErr := tx.ReadRPC(ctx, "knowledge_vector_available", erpwire.Row{}); vErr == nil {
			_ = json.Unmarshal(vRaw, &pgVecAvail)
		}
		termsArg := res.Terms
		if len(termsArg) == 0 && res.Query != "" {
			termsArg = []string{strings.ToLower(res.Query)}
		}
		rpcArgs := erpwire.Row{
			"p_org_id": actor.OrgID(),
			"p_terms":  termsArg,
			"p_limit":  limit * 2,
			// Published KB articles are read too; their chunks are written only by the KB indexer and the
			// row policy (fixture: kbArticleSource) keeps each article within its audience.
			"p_source_kinds": append(rt.allowedRAGSourceKinds(actor), kbSourceKind),
		}
		if len(queryVec) >= 16 && res.EmbeddingModel != "" {
			rpcArgs["p_embedding"] = queryVec
			rpcArgs["p_embedding_model"] = res.EmbeddingModel
		}
		var txErr error
		pgHitsRaw, txErr = tx.ReadRPC(ctx, "knowledge_search", rpcArgs)
		if txErr != nil && len(queryVec) > 0 {
			delete(rpcArgs, "p_embedding")
			delete(rpcArgs, "p_embedding_model")
			pgHitsRaw, txErr = tx.ReadRPC(ctx, "knowledge_search", rpcArgs)
		}
		return txErr
	})
	if err != nil {
		return res, err
	}
	res.PGVectorExt = pgVecAvail

	var pgHits []rawPGHit
	if len(pgHitsRaw) > 0 && string(bytes.TrimSpace(pgHitsRaw)) != "null" && string(bytes.TrimSpace(pgHitsRaw)) != "{}" {
		_ = json.Unmarshal(pgHitsRaw, &pgHits)
	}

	fused := make(map[string]*ragHit)
	rrfAdd := func(key string, candidate ragHit, legRank int, bonus float64) {
		if chatOCRSource(candidate.SourceKind, candidate.SourceID) {
			return
		}
		rrf := rrfScore(legRank) + bonus
		sourceDoc := strings.TrimSpace(candidate.SourceDoc)
		if sourceDoc == "" {
			sourceDoc = strings.TrimSpace(candidate.Title)
			if sourceDoc == "" {
				sourceDoc = candidate.SourceKind + ":" + candidate.SourceID
			}
			candidate.SourceDoc = sourceDoc
		}
		section := strings.TrimSpace(candidate.Section)
		if section == "" {
			if candidate.Module != "" {
				section = candidate.Module
			} else {
				section = candidate.SourceKind
			}
			candidate.Section = section
		}
		citationID := strings.TrimSpace(candidate.CitationID)
		if citationID == "" {
			citationID = key
			candidate.CitationID = citationID
		}
		header, contextualContent := prependContextualHeader(sourceDoc, section, candidate.Content)
		candidate.ContextualHeader = header
		candidate.Content = contextualContent
		candidate.Grounded = true
		if candidate.Citation == nil {
			candidate.Citation = &ragCitation{
				CitationID: citationID,
				SourceDoc:  sourceDoc,
				Section:    section,
				Title:      candidate.Title,
				Grounded:   true,
			}
		} else {
			candidate.Citation.CitationID = citationID
			candidate.Citation.SourceDoc = sourceDoc
			candidate.Citation.Section = section
			candidate.Citation.Grounded = true
		}

		existing, ok := fused[key]
		if !ok {
			copyCand := candidate
			copyCand.Href = sanitizeRAGHref(copyCand.Href)
			copyCand.Score = rrf
			fused[key] = &copyCand
			return
		}
		existing.Score += rrf
		if existing.MatchKind != candidate.MatchKind && !strings.Contains(existing.MatchKind, candidate.MatchKind) {
			existing.MatchKind = existing.MatchKind + "+" + candidate.MatchKind
		}
	}

	var topNoteIDs []string
	for _, h := range pgHits {
		if mod := ragSourceKindModule(h.SourceKind); mod != "" && !rt.canReadModule(actor, mod) {
			continue
		}
		if h.SourceKind == "memory" && rt.isMemorySuperseded(actor.OrgID(), actor.UserID(), h.SourceID) {
			continue
		}
		if h.SourceKind == "note" && h.SourceID != "" && !slices.Contains(topNoteIDs, h.SourceID) && len(topNoteIDs) < 5 {
			topNoteIDs = append(topNoteIDs, h.SourceID)
		}
		key := h.SourceKind + ":" + h.SourceID
		docLabel := strings.TrimSpace(h.Title)
		if docLabel == "" {
			docLabel = key
		}
		secLabel := strings.TrimSpace(h.Module)
		if secLabel == "" {
			secLabel = fmt.Sprintf("%s #%d", h.SourceKind, h.Ordinal+1)
		}
		rrfAdd(key, ragHit{
			ID:         h.ChunkID,
			SourceKind: h.SourceKind,
			SourceID:   h.SourceID,
			Module:     h.Module,
			Title:      h.Title,
			Href:       h.Href,
			Content:    h.Content,
			MatchKind:  h.Leg,
			CreatedAt:  h.CreatedAt,
			CitationID: fmt.Sprintf("%s#%d", key, h.Ordinal),
			SourceDoc:  docLabel,
			Section:    secLabel,
		}, h.Rank, h.Score*0.01)
	}

	// FTS provides candidate IDs. Only rows visible through the live ERP store
	// can consume a rank or supply text to a user or assistant.
	if rt.harnessDB != nil && len(res.Terms) > 0 {
		for i, h := range rt.visibleRAGFTSHits(ctx, actor, res.Terms) {
			rrfAdd(h.SourceKind+":"+h.SourceID, h, i+1, 0.005)
		}
	}

	// Leg 4: One hop across visible library and imported note links.
	parents := make(map[string][]string)
	if len(topNoteIDs) > 0 {
		_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			neighborNotes := make([]string, 0, 4)
			collect := func(table, src, dst string, filters ...erpwire.Predicate) error {
				sel, err := tx.Select(ctx, erpwire.Select{
					Table: table, Columns: []string{src, dst},
					Where: append(orgWhere(actor), filters...),
					Any:   [][]erpwire.Predicate{{{Column: src, Op: erpwire.In, Value: topNoteIDs}, {Column: dst, Op: erpwire.In, Value: topNoteIDs}}},
					Order: []erpwire.Order{{Column: "id"}}, Limit: 100,
				})
				if err != nil {
					return err
				}
				for _, row := range sel.Rows {
					a, b := stringValue(row[src]), stringValue(row[dst])
					if !slices.Contains(topNoteIDs, a) {
						a, b = b, a
					}
					if a == b || b == "" || !slices.Contains(topNoteIDs, a) {
						continue
					}
					parents[b] = append(parents[b], a)
					if !slices.Contains(neighborNotes, b) {
						neighborNotes = append(neighborNotes, b)
					}
				}
				return nil
			}
			// Superseded documents should not become evidence for their replacement.
			if err := collect("knowledge_graph_links", "src_id", "dst_id",
				factoryEq("src_kind", libKindNote), factoryEq("dst_kind", libKindNote),
				erpwire.Predicate{Column: "relation", Op: erpwire.NotEqual, Value: "supersedes"}); err != nil {
				return err
			}
			if err := collect("knowledge_note_links", "source_note_id", "target_id", factoryEq("target_kind", "note")); err != nil {
				return err
			}
			if len(neighborNotes) == 0 {
				return nil
			}
			noteSel, nErr := tx.Select(ctx, erpwire.Select{
				Table:   "notes",
				Columns: []string{"id", "org_id", "title", "tags", "updated_at"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "id", Op: erpwire.In, Value: neighborNotes}},
				Order:   []erpwire.Order{{Column: "id"}},
				Limit:   4,
			})
			if nErr != nil {
				return nil
			}
			rank := 0
			for _, nrow := range noteSel.Rows {
				nid := stringValue(nrow["id"])
				if !slices.Contains(neighborNotes, nid) {
					continue
				}
				rank++
				noteTitle := stringValue(nrow["title"])
				rrfAdd("note:"+nid, ragHit{
					ID:         "graph-" + nid,
					SourceKind: "note",
					SourceID:   nid,
					Module:     "notes",
					Title:      noteTitle,
					Href:       "/notes/" + nid,
					Content:    clipSnippet(noteTitle+"\n"+stringValue(nrow["tags"]), 320),
					MatchKind:  "graph",
					CreatedAt:  stringValue(nrow["updated_at"]),
					CitationID: "note:" + nid + "#graph",
					SourceDoc:  noteTitle,
					Section:    "1-hop linked note",
				}, rank, 0)
			}
			return nil
		})
	}

	// Leg 5: Offline Hospital Back-Office SOP BM25 retriever (JCI 8th Ed. / HA / PDPA / Longstay).
	if sopIdx != nil && res.Query != "" {
		ans, _ := askHospitalSOP(res.Query)
		if ans.Status == hospitalrag.Answered {
			for i, p := range ans.Passages {
				citeID := fmt.Sprintf("%s:%d-%d", p.Citation.DocID, p.Citation.StartLine, p.Citation.EndLine)
				docTitle := p.Citation.DocID + " — " + p.Citation.Title
				rrfAdd("hospital_sop:"+citeID, ragHit{
					ID:         citeID,
					SourceKind: "hospital_sop",
					SourceID:   citeID,
					Module:     "hospital",
					Title:      docTitle,
					Href:       "/hospital",
					Content:    clipSnippet(p.Text, 360),
					MatchKind:  "hospital_sop_bm25",
					CitationID: citeID,
					SourceDoc:  p.Citation.DocID,
					Section:    p.Citation.Section,
					Grounded:   true,
					Citation: &ragCitation{
						CitationID: citeID,
						SourceDoc:  p.Citation.DocID,
						Section:    p.Citation.Section,
						Title:      p.Citation.Title,
						Version:    p.Citation.Version,
						Effective:  p.Citation.Effective,
						Path:       p.Citation.Path,
						StartLine:  p.Citation.StartLine,
						EndLine:    p.Citation.EndLine,
						SHA256:     p.Citation.SHA256,
						Grounded:   true,
					},
				}, i+1, 0.008)
			}
		}
	}

	hits := make([]ragHit, 0, len(fused))
	for _, h := range fused {
		if !includeMemory && h.SourceKind == "memory" {
			continue
		}
		hits = append(hits, *h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ID < hits[j].ID
	})
	if pool := min(len(hits), kbRerankPool); res.Query != "" {
		docs := make([]string, pool)
		for i, h := range hits[:pool] {
			docs[i] = h.Content
		}
		scores, down := rt.rerankScores(ctx, res.Query, docs)
		if scores != nil {
			idx := make([]int, pool)
			for i := range idx {
				idx[i] = i
			}
			sort.SliceStable(idx, func(a, b int) bool { return scores[idx[a]] > scores[idx[b]] })
			top := make([]ragHit, pool)
			for i, j := range idx {
				top[i] = hits[j]
			}
			copy(hits, top)
			res.Reranked = true
		}
		if down {
			res.Notice = kbUnloadedRerankerLineTH
		}
	}
	if embedCall != "" && !res.QueryEmbedded && backend.Protocol == mlxEmbedProtocol {
		res.Notice = strings.TrimSpace(res.Notice + "\n" + kbUnloadedEmbedderLineTH)
	}
	if len(hits) > limit {
		retainRAGNeighbor(hits, limit, res.Terms, parents)
		hits = hits[:limit]
	}
	citations := make([]ragCitation, 0, len(hits))
	for _, h := range hits {
		// An embedded query can still return a purely lexical result.
		if strings.Contains(h.MatchKind, "vector") {
			res.VectorActive = true
		}
		if h.Citation != nil {
			citations = append(citations, *h.Citation)
		}
	}
	if slices.ContainsFunc(hits, func(h ragHit) bool { return h.SourceKind == "note" }) {
		ids := rt.unconfirmedNotes(actor.OrgID())
		for i, h := range hits {
			if h.SourceKind == "note" {
				hits[i].UnverifiedOCR = ids[h.SourceID]
			}
		}
	}
	res.Hits = hits
	res.Citations = citations
	return res, nil
}

func clipSnippet(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

type ragSearchRequest struct {
	Query             string `json:"query"`
	Limit             int    `json:"limit"`
	AutoIndex         *bool  `json:"auto_index"`
	PersonalScansOnly bool   `json:"personal_scans_only"`
}

func (rt *daemonRuntime) handleAIRAGSearch(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		var req ragSearchRequest
		if r.Method == http.MethodPost {
			if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		} else {
			req.Query = r.URL.Query().Get("q")
			if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
				if parsed, err := strconv.Atoi(rawLim); err == nil {
					req.Limit = parsed
				}
			}
		}
		if req.PersonalScansOnly {
			result, err := rt.searchPersonalScans(ctx, actor, req)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, result)
			return
		}
		autoIdx := true
		if req.AutoIndex != nil {
			autoIdx = *req.AutoIndex
		}
		result, err := rt.searchKnowledgeRAG(ctx, actor, req.Query, req.Limit, autoIdx, true)
		if err != nil {
			if errors.Is(err, erpwire.ErrAuthUnavailable) {
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, result)
	}
}

type ragIndexRequest struct {
	Limit int `json:"limit"`
}

func (rt *daemonRuntime) handleAIRAGIndex(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		var req ragIndexRequest
		// An empty POST indexes the default batch; any other body must decode, or no job starts (D2 F11).
		if r.ContentLength != 0 && rpcutil.DecodeJSON(r, 8*1024, &req) != nil {
			rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
			return
		}
		if req.Limit <= 0 {
			req.Limit = 25
		}
		sources, chunks, embedModel, err := rt.indexPendingKnowledge(ctx, actor, req.Limit)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"indexed_sources":   sources,
			"indexed_chunks":    chunks,
			"embedding_model":   embedModel,
			"vector_active":     embedModel != "",
			"harness_db_active": rt.harnessDB != nil,
			"org_id":            actor.OrgID(),
		})
	}
}
