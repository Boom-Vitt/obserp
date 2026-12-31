// Package hospitalrag answers hospital back-office questions from a local SOP
// corpus (content/hospital-sop-jci8): a hard Non-SaMD guardrail, deterministic
// BM25 retrieval, and verbatim passages that always carry a citation.
//
// It imports only the standard library and reads only the fs.FS it is given,
// so it cannot open a network connection; offline_test.go proves that from
// the import closure. Nothing is generated: an answer is SOP text or a refusal.
package hospitalrag

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
)

type Status string

const (
	Answered         Status = "answered"
	NoEvidence       Status = "no_evidence"
	RefusedClinical  Status = "refused_clinical"
	RefusedSensitive Status = "refused_sensitive_data"
	Invalid          Status = "invalid_question"
)

// Citation locates a passage: Path lines StartLine..EndLine (1-based,
// inclusive) hold exactly the passage text, whose SHA-256 is SHA256.
type Citation struct {
	DocID     string `json:"docId"`
	Title     string `json:"title"`
	TitleTH   string `json:"titleTh,omitempty"`
	Version   string `json:"version"`
	Effective string `json:"effective"`
	Section   string `json:"section"`
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	SHA256    string `json:"sha256"`
}

type Passage struct {
	Text     string   `json:"text"`
	Score    int64    `json:"score"` // BM25 in millionths
	Citation Citation `json:"citation"`
}

// Answer never echoes the question, so identifiers typed by mistake are not
// reflected into logs or responses.
type Answer struct {
	Status   Status    `json:"status"`
	Message  string    `json:"message"`
	Passages []Passage `json:"passages,omitempty"`
}

var messages = map[Status]string{
	Answered: "Passages are quoted verbatim from the Hospital SOP pack. Check the cited controlled document before acting. / " +
		"ข้อความคัดลอกตรงจากชุดเอกสาร SOP ของโรงพยาบาล โปรดตรวจสอบเอกสารควบคุมที่อ้างอิงก่อนนำไปใช้",
	NoEvidence: "No SOP passage covers this question. Ask the document owner or the responsible department. / " +
		"ไม่พบข้อความใน SOP ที่ตอบคำถามนี้ โปรดสอบถามเจ้าของเอกสารหรือหน่วยงานที่รับผิดชอบ",
	RefusedClinical: "This assistant is a non-clinical back-office ERP tool, not a medical device (Non-SaMD). It does not answer " +
		"questions about diagnosis, medication dosing, treatment, or interpreting imaging or lab results. Please consult the " +
		"attending physician or pharmacist. / " +
		"ผู้ช่วยนี้เป็นเครื่องมืองานหลังบ้าน (Back-Office ERP) ไม่ใช่เครื่องมือแพทย์ จึงไม่ตอบคำถามเกี่ยวกับการวินิจฉัยโรค ขนาดยา " +
		"การรักษา หรือการแปลผลภาพรังสีและผลตรวจทางห้องปฏิบัติการ โปรดปรึกษาแพทย์ผู้รักษาหรือเภสัชกร",
	RefusedSensitive: "Do not enter patient identifiers, national ID numbers, or payment card numbers here. Take card payments only " +
		"on the bank terminal. / " +
		"ห้ามกรอกเลขประจำตัวผู้ป่วย เลขบัตรประชาชน หรือหมายเลขบัตรชำระเงินในช่องนี้ และรับชำระด้วยบัตรผ่านเครื่อง EDC ของธนาคารเท่านั้น",
	Invalid: "Ask one question in Thai or English, up to 1,000 characters. / " +
		"โปรดถามเป็นภาษาไทยหรือภาษาอังกฤษ ความยาวไม่เกิน 1,000 ตัวอักษร",
}

const topK = 3

// Index is immutable after Load and safe for concurrent use.
type Index struct {
	chunks []chunk
	df     map[string]int
	avgLen float64
}

// Load indexes every Markdown document under fsys (README.md is the pack
// guide, not a document). A document without complete front matter fails the
// whole load: a passage that cannot be cited must never be served.
func Load(fsys fs.FS) (*Index, error) {
	ix := &Index{df: map[string]int{}}
	seen := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(p) != ".md" || path.Base(p) == "README.md" {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		chunks, err := parseDoc(p, string(data))
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		id := chunks[0].cite.DocID
		if prev, dup := seen[id]; dup {
			return fmt.Errorf("%s: duplicate document id %s (also in %s)", p, id, prev)
		}
		seen[id] = p
		ix.chunks = append(ix.chunks, chunks...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("hospitalrag: %w", err)
	}
	if len(ix.chunks) == 0 {
		return nil, errors.New("hospitalrag: corpus has no documents")
	}
	total := 0
	for _, c := range ix.chunks {
		for t := range c.tf {
			ix.df[t]++
		}
		total += c.n
	}
	ix.avgLen = float64(total) / float64(len(ix.chunks))
	return ix, nil
}

// Ask screens the question first; a refused question never reaches retrieval.
func (ix *Index) Ask(question string) Answer {
	if s := Screen(question); s != "" {
		return Answer{Status: s, Message: messages[s]}
	}
	passages := ix.search(question, topK)
	if len(passages) == 0 {
		return Answer{Status: NoEvidence, Message: messages[NoEvidence]}
	}
	return Answer{Status: Answered, Message: messages[Answered], Passages: passages}
}
