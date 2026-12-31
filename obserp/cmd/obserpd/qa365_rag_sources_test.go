package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type qa365File struct{ title, text string }

func TestQA365NamedPassageProof(t *testing.T) {
	manifest := ragHit{ID: "m", SourceKind: kbSourceKind, SourceID: "manifest", Title: "north bay.csv", Content: "Route REF-900, pallets 16"}
	price := ragHit{ID: "p", SourceKind: "ocr", SourceID: "bill", Title: "OCR · bill.pdf", Content: "THB 16.00 and THB 9007199254740992"}
	files := requestedRAGFiles(`Check "North Bay.csv" and bill.pdf`)
	hits := files.selectHits([]ragHit{manifest, price, {SourceKind: kbSourceKind, SourceID: "other", Title: "bay.csv", Content: "SOUTH-600"}})
	if len(hits) != 2 || hits[0].SourceID != manifest.SourceID || hits[1].SourceID != price.SourceID {
		t.Fatalf("quoted basename matched the wrong source: %v", hits)
	}
	stale := price
	stale.Content = "older passage"
	if got := files.references(hits, []ragHit{stale}); len(got) != 0 {
		t.Error("reference returned an unseen passage with the same ID")
	}
	for _, c := range []struct {
		answer string
		ok     bool
	}{
		{`"north bay.csv" REF-900` + "\nbill.pdf THB 16.00", true},
		{`"north bay.csv" 16 Baht`, false},
		{`"north bay.csv" Baht 16`, false},
		{`"north bay.csv" 16 ฿`, false},
		{"bill.pdf 16 บาท", true},
		{"bill.pdf ฿16", true},
		{"bill.pdf THB 9007199254740993", false},
		{"bill.pdf REF-900", false},
		{"bill.pdf 16 รายการ", false},
		{`"north bay.csv" REF-90`, false},
	} {
		if note, _ := files.unverifiedClaim(c.answer, "", hits, false); (note == "") != c.ok {
			t.Errorf("%q note %q", c.answer, note)
		}
	}
	for _, h := range []ragHit{
		{Title: "bill.pdf", SourceKind: kbSourceKind},
		{Title: "bill.pdf", SourceKind: kbSourceKind, SourceID: price.SourceID},
	} {
		scope := requestedRAGFiles("bill.pdf")
		scope.selectHits([]ragHit{price})
		if got := scope.selectHits([]ragHit{h, price}); len(got) != 0 {
			t.Errorf("ambiguous identity still eligible: %v", got)
		}
	}
	msg := map[string]any{}
	if got := files.toolPassages(msg, `{"truncated":true,"preview":"unrelated photo.png"}`); len(got) != 0 || strings.Contains(stringValue(msg["content"]), "photo.png") {
		t.Fatal("truncated tool preview survived as evidence")
	}
	if got := files.toolPassages(msg, `{"query":"bill","hits":null,"citations":[{"title":"other.pdf"}]}`); len(got) != 0 || strings.Contains(stringValue(msg["content"]), "other.pdf") {
		t.Fatal("stale tool citation survived without its hit")
	}
	for _, h := range []ragHit{
		{SourceKind: kbSourceKind, SourceID: "kb", Title: "bill.pdf.png"},
		{SourceKind: kbSourceKind, SourceID: "kb", SourceDoc: "bill.pdf", Content: "bill.pdf", Href: "/bill.pdf"},
		{SourceKind: "ocr", SourceID: "ocr", Title: "bill.pdf"},
		{SourceKind: "note", SourceID: "note", Title: "bill.pdf"},
	} {
		if got := requestedRAGFiles("Read bill.pdf").selectHits([]ragHit{h}); len(got) > 0 {
			t.Errorf("untrusted association: %+v", got)
		}
	}
	for _, question := range []string{"What file types can I attach?", "How do I export customers to customers.xlsx?", "วิธีแนบไฟล์ invoice.pdf ในบิลทำอย่างไร"} {
		if names := requestedRAGFiles(question); len(names) > 0 {
			t.Errorf("incidental file reference %q selected %v", question, names)
		}
	}
	for _, question := range []string{"Read file bill", "How do I export the data from file bill?", "ขอรหัสจากไฟล์ bill"} {
		if names := requestedRAGFiles(question); len(names) != 1 || len(names.selectHits([]ragHit{price})) != 1 {
			t.Errorf("lost genuine file reference %q", question)
		}
	}
}

func TestQA365FileQuantities(t *testing.T) {
	const body = "id,status,quantity\nx-b,pending,7\nx-c,pending,5\nx-a,done,12"
	for _, tc := range []struct{ ask, body, answer string }{
		{"pending total", body, "B = 7, C = 5.5"},
		{"pending total", body, "B = 7, C = 5, total 12.5"},
		{"pending total", body, "B = -7, C = 5, total 12 รายการ"},
		{"pending total", body, "B = 7, C = 5, total -12 รายการ"},
		{"pending total", body, "B = 7, C = 5, total 12 รายการ\n12 บาท"},
		{"pending total", body, "B = 7, B = 7, total 14"},
		{"pending total", body, "B = 7, A = 12, total 19"},
		{"pending total", body + "\nx-c,pending,5", "B = 7, C = 5, total 12"},
		{"pending total", body + "\ny-c,pending,5", "C = 5"},
		{"pending total", body, "B = 7, C = 5, total 12 คน"},
		{"pending total", body, "B = 7, C = 5, total 12 บาท"},
		{"pending total", body + "\nfee 12 บาท", "B = 7, C = 5, total 12 บาท"},
		{"x-c quantity", "fee 5 บาท\n" + body, "x-c จำนวน 5 บาท"},
		{"pending total", "fee 12 บาท\n" + body, "B = 7, C = 5, total 12 บาท"},
		{"pending total", body, "B = 7, C = 5, total 12 รายการ และ THB 12"},
		{"pending total", "published 12 March", "12 รายการ"},
		{"pending total", "x-b pending 7\nx-c pending 5\npage 12", "B = 7, C = 5, total 12 รายการ"},
		{"x-z quantity", body, "จำนวน 5"},
		{"x-z quantity", body, "x-c = 5"},
		{"pending total", body, "x-b = 7, x-c = 5, total 12 รายการ and 12 บาท"},
	} {
		h := ragHit{SourceKind: kbSourceKind, SourceID: "r", Title: "ledger.csv", Content: tc.body}
		files := requestedRAGFiles("ledger.csv " + tc.ask)
		hits := files.selectHits([]ragHit{h})
		if note, _ := files.unverifiedClaim(tc.answer, tc.ask, hits, false); note == "" {
			t.Errorf("accepted %q with %q", tc.answer, tc.body)
		}
	}
}

func TestQA365RAGSources(t *testing.T) {
	pdf := qa365File{"brief.pdf", "Cobalt QARAG-7319"}
	image := qa365File{"photo.png", "Cobalt Cobalt Cobalt Cobalt QAIMG-8426"}
	csv := qa365File{"tasks.csv", "Cobalt Cobalt\nid,status,quantity\nQA-CSV-B,pending,7\nQA-CSV-C,pending,5"}
	doc := qa365File{"guide.docx", "Cobalt manual RIVER-493"}
	const both = "Cobalt รหัสใน brief.pdf และจำนวน QA-CSV-C ใน tasks.csv"
	const good = "brief.pdf รหัส QARAG-7319\ntasks.csv แถว QA-CSV-C จำนวน 5"
	const report = "จากไฟล์ QA-RAG-PDF-20261216-01 ขอรหัส และจากไฟล์ QA-RAG-CSV-20261216-01 ขอจำนวนของ QA-CSV-C"
	const code = "QA-RAG-PDF-20261216-01 รหัส QARAG-7319"
	const count = "QA-RAG-CSV-20261216-01 แถว QA-CSV-C จำนวน 5"
	const pending = "จากไฟล์ QA-RAG-CSV-20261216-01 ขอจำนวนรวมสถานะ pending แสดงแต่ละรายการ"
	const sum = "QA-CSV-B = 7 และ QA-CSV-C = 5 รวม 12"
	brief := qa365File{"QA-RAG-PDF-20261216-01.pdf", "รหัส QARAG-7319"}
	topBrief := qa365File{brief.title, "QA-RAG-PDF-20261216-01 PDF QA-RAG " + brief.text}
	photo := qa365File{"QA-RAG-IMG-20261216-01.png", "QA-RAG-PDF-20261216-01 รหัส QAIMG-8426"}
	rows := qa365File{"QA-RAG-CSV-20261216-01.csv", "record_id | project | status | quantity\nQA-CSV-B | North | pending | 7\nQA-CSV-C | North | pending | 5\nQA-CSV-A | North | done | 13"}
	header, data, _ := strings.Cut(rows.text, "\n")
	heading := qa365File{header, data}
	pair := []string{brief.title, rows.title}
	record := []string{rows.title}
	const other = "จากไฟล์ “North Bay” ขอรหัส และจากไฟล์ Harbor-Delta ขอจำนวน"
	bay := qa365File{"North Bay.docx", "Harbor code PIER-317"}
	harbor := qa365File{"Harbor-Delta", "North quantity 24"}
	const how = "วิธีแนบไฟล์ invoice.pdf ในบิลทำอย่างไร"
	const export = "How do I export customers to customers.xlsx?"
	for _, tc := range []struct {
		name, ask, answer   string
		files               []qa365File
		want                []string
		layout, budget      string
		reject, kbOff, tool bool
		refit, noRAG        bool
		cleaned             string
	}{
		{name: "report legacy", ask: report, answer: "สรุปผลจากสองไฟล์\n" + code + "\n" + count, files: []qa365File{brief, photo, rows}, want: pair},
		{name: "report cache", ask: report, answer: count + "\n" + code, files: []qa365File{rows, photo, topBrief}, want: pair, layout: "cache"},
		{name: "report wrong code", ask: report, answer: "QA-RAG-PDF-20261216-01 รหัส QAIMG-8426\n" + count, files: []qa365File{photo, rows, brief}, want: pair, reject: true},
		{name: "report wrong unit", ask: report, answer: code + "\n" + count + " บาท", files: []qa365File{rows, brief, photo}, want: pair, layout: "cache", reject: true},
		{name: "report wrong split unit", ask: report, answer: code + "\n" + count + "\nบาท", files: []qa365File{rows, brief, photo}, want: pair, reject: true},
		{name: "report wrong code cache", ask: report, answer: "QA-RAG-PDF-20261216-01 รหัส QAIMG-8426\n" + count, files: []qa365File{rows, photo, topBrief}, want: pair, layout: "cache", reject: true},
		{name: "report wrong unit legacy", ask: report, answer: code + "\n" + count + " บาท", files: []qa365File{topBrief, rows, photo}, want: pair, reject: true},
		{name: "report missing PDF", ask: report, answer: "รหัส QAIMG-8426", files: []qa365File{rows, photo}, want: record, reject: true},
		{name: "report renamed CSV", ask: report, answer: code + "\n" + count + " บาท", files: []qa365File{{header, "QA-RAG-CSV-20261216-01\n" + data}, brief, photo}, want: []string{brief.title}, reject: true},
		{name: "report heading alone", ask: pending, answer: sum, files: []qa365File{heading}, reject: true},
		{name: "report exact heading", ask: "จากไฟล์ “record_id | project | status | quantity” ขอจำนวนของ QA-CSV-C", answer: "QA-CSV-C จำนวน 5", files: []qa365File{heading}, want: []string{heading.title}},
		{name: "report heading no unit", ask: "จากไฟล์ “record_id | project | status | quantity” ขอจำนวนของ QA-CSV-C", answer: "QA-CSV-C จำนวน 5 บาท", files: []qa365File{heading}, want: []string{heading.title}, reject: true},
		{name: "report ambiguous stem", ask: report, answer: code, files: []qa365File{brief, {"QA-RAG-PDF-20261216-01.png", photo.text}, rows}, want: record, reject: true},
		{name: "report no KB", ask: report, answer: code, files: []qa365File{brief, rows}, kbOff: true, reject: true},
		{name: "report no RAG", ask: report, answer: code, files: []qa365File{brief, rows}, noRAG: true, reject: true},
		{name: "report both names", ask: report, answer: "QA-RAG-PDF-20261216-01 และ QA-RAG-CSV-20261216-01 รหัส QARAG-7319", files: []qa365File{brief, rows}, want: pair, reject: true},
		{name: "report other", ask: other, answer: "“North Bay.docx” รหัส PIER-317\nHarbor-Delta จำนวน 24 รายการ", files: []qa365File{harbor, bay, {"Bay.pdf", "North BAD-223"}}, want: []string{bay.title, harbor.title}},
		{name: "report other swap", ask: other, answer: "Harbor-Delta รหัส PIER-317", files: []qa365File{harbor, bay}, want: []string{bay.title, harbor.title}, reject: true},
		{name: "report absent Z", ask: "จากไฟล์ QA-RAG-CSV-20261216-01 ขอจำนวนของ QA-CSV-Z", answer: "ไม่พบ QA-CSV-Z ในข้อความที่ให้มา", files: []qa365File{rows}, want: record},
		{name: "report invented Z", ask: "จากไฟล์ QA-RAG-CSV-20261216-01 ขอจำนวนของ QA-CSV-Z", answer: "QA-CSV-Z จำนวน 5", files: []qa365File{rows}, want: record, reject: true},
		{name: "report sum", ask: pending, answer: sum + " รายการ", files: []qa365File{rows}, want: record},
		{name: "report money", ask: pending, answer: sum + " บาท", files: []qa365File{rows}, want: record, reject: true},
		{name: "report wrong total", ask: pending, answer: "QA-CSV-B = 7 และ QA-CSV-C = 5 รวม 13 รายการ", files: []qa365File{rows}, want: record, reject: true},
		{name: "report wrong operand", ask: pending, answer: "QA-CSV-B = 5 และ QA-CSV-C = 7 รวม 12", files: []qa365File{rows}, want: record, reject: true},
		{name: "report unrelated number", ask: report, answer: code + "\nQA-RAG-CSV-20261216-01 แถว QA-CSV-C จำนวน 7", files: []qa365File{brief, rows}, want: pair, reject: true},
		{name: "report how Thai", ask: how, answer: "เปิดบิล กดแนบไฟล์ แล้วเลือก invoice.pdf"},
		{name: "report how English", ask: export, answer: "Open Customers, choose Export and save as customers.xlsx.", layout: "cache"},
		{name: "report standards", ask: "Cobalt guide.docx", answer: "Use UTF-8 for ISO-9001 and COVID-19 references. The code is RIVER-493.", files: []qa365File{doc}, want: []string{doc.title}},
		{name: "report once", ask: "จากไฟล์ guide.docx ขอรหัส Cobalt", answer: "รหัส RIVER-493 (to<t>tal)", cleaned: "รหัส RIVER-493 (total)", files: []qa365File{doc}, want: []string{doc.title}},
		{name: "report intro", ask: report, answer: "สรุปจาก 2 ไฟล์ QA-RAG-PDF-20261216-01 และ QA-RAG-CSV-20261216-01\n" + code + "\n" + count, files: []qa365File{brief, rows}, want: pair},
		{name: "report unlabeled", ask: report, answer: "QA-CSV-C จำนวน 5", files: []qa365File{brief, rows}, want: pair, reject: true},
		{name: "report sum only", ask: pending, answer: "รวม 12 รายการ", files: []qa365File{rows}, want: record, reject: true},
		{name: "report extra number", ask: pending, answer: sum + " รายการ และ 13 รายการ", files: []qa365File{rows}, want: record, reject: true},
		{name: "report sum wrong intent", ask: "จากไฟล์ QA-RAG-CSV-20261216-01 ขอจำนวนของ QA-CSV-C", answer: sum + " รายการ", files: []qa365File{rows}, want: record, reject: true},
		{name: "report sum split", ask: pending, answer: "QA-CSV-B จำนวน 7\nQA-CSV-C จำนวน 5\nรวม 12 รายการ", files: []qa365File{rows}, want: record},
		{name: "report suffix", ask: "จากไฟล์ QA-RAG-PDF-20261216-01.pdf ขอรหัส", answer: "QA-RAG-PDF-20261216-01.pdf รหัส QARAG-7319", files: []qa365File{brief, {"QA-RAG-PDF-20261216-01.png", photo.text}}, want: []string{brief.title}},
		{name: "report refit", ask: "Read atlas.pdf", answer: "atlas.pdf code PASS-412", files: []qa365File{{"atlas.pdf", "Atlas PASS-412 " + strings.Repeat("9", 3000)}}, want: []string{"atlas.pdf"}, tool: true, refit: true, budget: "16000", reject: true, layout: "cache"},
		{name: "mixed", ask: both, answer: good, files: []qa365File{image, csv, pdf, doc}, want: []string{pdf.title, csv.title}},
		{name: "reverse", ask: both, answer: good, files: []qa365File{{pdf.title, "Cobalt brief PDF tasks CSV QARAG-7319"}, csv, image}, want: []string{pdf.title, csv.title}, layout: "cache"},
		{name: "swapped code", ask: both, answer: "brief.pdf รหัส QAIMG-8426\ntasks.csv จำนวน 5", files: []qa365File{pdf, csv, image}, want: []string{pdf.title, csv.title}, reject: true},
		{name: "other requested source", ask: "Cobalt brief.pdf and guide.docx", answer: "brief.pdf code RIVER-493", files: []qa365File{pdf, doc}, want: []string{pdf.title, doc.title}, reject: true},
		{name: "duplicate title", ask: "Cobalt brief.pdf", answer: "PDF QARAG-7319", files: []qa365File{pdf, {"BRIEF.PDF", "Cobalt STONE-572"}}, reject: true},
		{name: "missing title", ask: "Cobalt brief.pdf", answer: "PDF QAIMG-8426", files: []qa365File{image, {"Extracted heading", "Cobalt brief.pdf SKY-163"}}, reject: true},
		{name: "missing row", ask: "Cobalt tasks.csv QA-CSV-Z", answer: "QA-CSV-Z was not found in the excerpt.", files: []qa365File{csv, pdf}, want: []string{csv.title}},
		{name: "unitless", ask: "Cobalt pending tasks.csv", answer: "B = 7, C = 5, sum = 12", files: []qa365File{csv, image}, want: []string{csv.title}},
		{name: "added currency", ask: "Cobalt pending tasks.csv", answer: "B = 7, C = 5, sum = 12 Baht", files: []qa365File{csv, image}, want: []string{csv.title}, reject: true},
		{name: "bare number", ask: "Cobalt จำนวน tasks.csv", answer: "จำนวน 5 บาท", files: []qa365File{csv}, want: []string{csv.title}, reject: true},
		{name: "money", ask: "Cobalt fee charges.csv", answer: "Fee THB 1,250.00", files: []qa365File{{"charges.csv", "Cobalt Fee 1,250.00 บาท"}}, want: []string{"charges.csv"}},
		{name: "independent docx", ask: "Cobalt guide.docx", answer: "The code is RIVER-493", files: []qa365File{doc, pdf, image}, want: []string{doc.title}},
		{name: "general", ask: "Cobalt", answer: "OK", files: []qa365File{doc, pdf, image}, want: []string{doc.title, pdf.title, image.title}},
		{name: "KB disabled", ask: "Cobalt brief.pdf", answer: "PDF QARAG-7319", files: []qa365File{pdf}, reject: true, kbOff: true},
		{name: "all disabled", ask: "Cobalt brief.pdf", answer: "PDF QARAG-7319", files: []qa365File{pdf}, reject: true, kbOff: true},
		{name: "tool", ask: "Cobalt brief.pdf", answer: "PDF QARAG-7319", files: []qa365File{pdf, image, doc}, want: []string{pdf.title}, tool: true},
		{name: "tool only", ask: "Cobalt brief.pdf", answer: "PDF QARAG-7319", files: []qa365File{pdf, image, doc}, want: []string{pdf.title}, noRAG: true, tool: true},
		{name: "tool repeated table", ask: "Cobalt pending total tasks.csv", answer: "B = 7, C = 5, total 12 รายการ", files: []qa365File{csv, image, doc}, want: []string{csv.title}, tool: true},
		{name: "trim", ask: "Cobalt", answer: "The fee is 98765 Baht", files: []qa365File{image, {"tail.csv", "Cobalt " + strings.Repeat("9", 6000) + " fee 98765 Baht"}}, want: []string{image.title}, budget: "4096", reject: true, layout: "cache"},
		{name: "trim named", ask: "Cobalt brief.pdf tail.csv", answer: "tail.csv 98765 Baht", files: []qa365File{{pdf.title, "Cobalt Cobalt Cobalt QARAG-7319"}, {"tail.csv", "Cobalt " + strings.Repeat("9", 6000) + " fee 98765 Baht"}}, want: []string{pdf.title}, budget: "4096", reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const model = "qwen3-9b-gguf"
			requests := make(chan openAIChat, 8)
			stub := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					writeOpenAIModels(w, model)
					return
				}
				if r.URL.Path != "/v1/chat/completions" {
					http.NotFound(w, r)
					return
				}
				var request struct {
					openAIChat
					Tools []map[string]any `json:"tools"`
				}
				_ = json.NewDecoder(r.Body).Decode(&request)
				c := request.openAIChat
				if !c.Stream {
					writeOpenAIReply(w, false, "ASK")
					return
				}
				requests <- c
				if tc.tool && c.Messages[len(c.Messages)-1]["role"] != "tool" {
					w.Header().Set("Content-Type", "text/event-stream")
					// Grow a valid tool exchange until only the prefetch has to go.
					padding := ""
					if tc.refit {
						room := 16000 - estimateChatTokens(c.Messages, request.Tools)
						padding = strings.Repeat(" ", max(0, room*3))
					}
					args, _ := json.Marshal(`{"query":` + padding + `"Cobalt"}`)
					fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"search_knowledge_rag","arguments":%s}}]}}]}`+"\n\ndata: [DONE]\n\n", args)
					return
				}
				if strings.HasPrefix(tc.name, "report wrong") {
					w.Header().Set("Content-Type", "text/event-stream")
					for _, r := range tc.answer {
						delta, _ := json.Marshal(string(r))
						fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", delta)
					}
					fmt.Fprint(w, "data: [DONE]\n\n")
					return
				}
				writeOpenAIReply(w, true, tc.answer)
			}))
			defer stub.Close()
			env := testEnv()
			env.AIProvider, env.AIBaseURL, env.PromptLayout, env.PromptBudget = "llamacpp", stub.URL, tc.layout, tc.budget
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, SurfaceMode: "harness", DataFactoryDir: t.TempDir()})
			client := &http.Client{Timeout: 10 * time.Second}
			owner := loginFixtureDaemon(t, ts, client)
			rt.memERP.mu.Lock()
			// Isolate the search corpus from the daemon's sample knowledge and notes.
			for _, table := range []string{"kb_articles", "notes", "knowledge_chunks"} {
				rt.memERP.tables[table] = nil
			}
			for i, f := range tc.files {
				a := fixtureKBArticle(41+i, f.title, "manual", "", f.text)
				rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], a)
				id := stringValue(a["id"])
				rt.memERP.tables["knowledge_chunks"] = append(rt.memERP.tables["knowledge_chunks"], erpwire.Row{"id": fmt.Sprintf("sample-%d", i), "org_id": fixtureOrgID, "source_id": id, "source_kind": kbSourceKind, "ordinal": 0, "module": "assistant", "title": f.title, "href": kbArticleURL(id), "content": f.text})
			}
			rt.memERP.mu.Unlock()
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			raw, err := rt.searchKnowledgeRAG(t.Context(), actor, tc.ask, 6, false, false)
			if err != nil || len(raw.Hits) != len(tc.files) {
				t.Fatalf("fixture raw hits %v, want %d, err %v", len(raw.Hits), len(tc.files), err)
			}
			titles := func(hits []ragHit) []string {
				var names []string
				for _, h := range hits {
					names = append(names, h.Title)
				}
				return names
			}
			t.Logf("before chat selection: %v", titles(raw.Hits))
			if tc.name == "report legacy" && raw.Hits[0].Title != photo.title || tc.name == "report cache" && raw.Hits[0].Title != brief.title {
				t.Error("report fixture did not shuffle the leading source")
			}
			if tc.name == "mixed" && raw.Hits[0].Title != csv.title || tc.name == "reverse" && raw.Hits[0].Title != pdf.title {
				t.Fatal("fixture did not reverse retrieval order")
			}
			var botID string
			if tc.kbOff {
				res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/bots", map[string]any{"name": "Sample", "visibility": "org", "soul_md": "Read records.", "tools": []string{"think"}, "rag_scope": map[string]any{"include_kb": false, "include_erp": tc.name != "all disabled"}}, owner)
				var b struct{ Item aiBotItem }
				if json.Unmarshal(readAllClose(t, res), &b) != nil || b.Item.ID == "" {
					t.Fatal("create bot")
				}
				botID = b.Item.ID
			}
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "Files", "bot_id": botID}, owner)
			var conv struct{ Item struct{ ID string } }
			if json.Unmarshal(readAllClose(t, res), &conv) != nil || conv.Item.ID == "" {
				t.Fatal("create conversation")
			}
			body := map[string]any{"model": model, "scope": "erp", "message": tc.ask, "conversation_id": conv.Item.ID, "bot_id": botID, "use_memory": false, "use_tools": tc.tool}
			if tc.noRAG {
				body["use_rag"] = false
			}
			if tc.name == "swapped code" {
				body["history"] = []aiChatHistoryMessage{{Role: "user", Content: "Which code?"}, {Role: "assistant", Content: tc.answer}}
			}
			evs := d1Chat(t, client, ts.URL, owner, body)
			check := func(where string, hits []ragHit) {
				names := titles(hits)
				slices.Sort(names)
				want := slices.Sorted(slices.Values(tc.want))
				if tc.refit && where == "done" || tc.noRAG && where != "done" {
					want = nil
				}
				if !slices.Equal(names, want) {
					t.Errorf("%s got %v want %v", where, names, want)
				}
				for _, h := range hits {
					if tc.noRAG && tc.tool {
						// A merged KB tool passage has a real article ID and href, no nested citation.
						if h.SourceID == "" || h.ID != "kb:"+h.SourceID || h.Href != kbArticleURL(h.SourceID) || h.Citation != nil || h.CitationID != "" || h.Content != pdf.text {
							t.Errorf("%s invented or lost KB tool metadata: %+v", where, h)
						}
						continue
					}
					if !slices.ContainsFunc(raw.Hits, func(r ragHit) bool {
						return r.SourceID == h.SourceID && r.Title == h.Title && r.Content == h.Content && r.CitationID == h.CitationID && h.Citation != nil
					}) {
						t.Errorf("%s lost source or passage association for %s", where, h.Title)
					}
					if h.SourceID == "" || h.Href != kbArticleURL(h.SourceID) || (h.Citation != nil && (h.Citation.Title != h.Title || h.Citation.CitationID != h.CitationID)) {
						t.Errorf("bad reference %s %s", where, h.Title)
					}
				}
			}
			if len(requests) == 0 {
				t.Fatalf("no model request, events %v", evs)
			}
			req := <-requests
			index := 0
			if tc.layout == "cache" {
				index = len(req.Messages) - 1
			}
			var sent []ragHit
			if _, after, ok := strings.Cut(req.text(index), ragOpen); ok {
				block, _, _ := strings.Cut(after, ragClose)
				if json.Unmarshal([]byte(block), &sent) != nil {
					t.Fatal("invalid prompt JSON")
				}
			}
			t.Logf("model received %v", titles(sent))
			check("prompt", sent)
			if tc.name == "unitless" && strings.Contains(req.text(0), "Amounts are formatted in THB Baht") {
				t.Error("blanket Baht guidance")
			}
			if tc.tool {
				if len(requests) != 1 {
					t.Fatalf("missing tool round, events %v", evs)
				}
				round := <-requests
				msg := round.text(len(round.Messages) - 1)
				if tc.refit {
					for i := range round.Messages {
						if strings.Contains(round.text(i), ragOpen) || strings.Contains(round.text(i), "PASS-412") {
							t.Fatal("refit fixture retained the prefetch")
						}
					}
				} else if strings.Contains(msg, image.title) || strings.Contains(msg, doc.title) || !strings.Contains(msg, tc.want[0]) {
					t.Errorf("tool result has unrelated references or missing title: %.220s", msg)
				}
			}
			for _, kind := range []string{"meta", "done"} {
				i := slices.IndexFunc(evs, func(ev map[string]any) bool { return ev["type"] == kind })
				if i < 0 {
					t.Fatalf("missing %s", kind)
				}
				var refs []ragHit
				data, _ := json.Marshal(evs[i]["rag_hits"])
				if json.Unmarshal(data, &refs) != nil {
					t.Fatal("invalid event references")
				}
				check(kind, refs)
			}
			all, live, _ := storedConversation(rt, conv.Item.ID)
			if len(all) != 2 || len(live) != 2 || all[1]["role"] != "assistant" {
				t.Fatalf("stored turns=%d live=%d", len(all), len(live))
			}
			answer := eAnswer(evs)
			if tc.cleaned != "" {
				tc.answer = tc.cleaned
			}
			if tc.reject {
				if strings.HasPrefix(tc.name, "report wrong") && (strings.Contains(answer+live[1], "QAIMG-8426") || strings.Contains(answer+live[1], "5 บาท")) {
					t.Errorf("unsupported claim leaked to stream=%q or history=%q", answer, live[1])
				}
				if live[1] == tc.answer || live[1] == "" || strings.Contains(live[1], unbackedNoteEN) || strings.Contains(live[1], unbackedNoteTH) || (tc.name != "trim" && (strings.Contains(answer, tc.answer) || answer != live[1])) {
					t.Errorf("unverified answer stream=%q stored=%q", answer, live[1])
				}
				if tc.name == "trim" && (!strings.Contains(answer, "could not be verified") || strings.Contains(live[1], "98765")) {
					t.Errorf("trimmed hit still backs the figure: %q / %q", answer, live[1])
				}
				t.Logf("guarded reply: %q", live[1])
			} else if answer != tc.answer || live[1] != tc.answer {
				t.Errorf("stream=%q stored=%q", answer, live[1])
			}
		})
	}
}

func TestRAGKeepsDirectCodeNeighbor(t *testing.T) {
	seed := ragHit{SourceKind: "note", SourceID: "a", MatchKind: "lexical+vector", Content: "โครงการ KQ77"}
	vector := ragHit{SourceKind: "note", SourceID: "v", MatchKind: "vector"}
	neighbor := ragHit{SourceKind: "note", SourceID: "b", MatchKind: "graph"}
	for _, tc := range []struct {
		query string
		tail  ragHit
		src   string
		want  bool
	}{
		{"KQ77 โทนใด", vector, "a", true},
		{"โครงการ", vector, "a", false},
		{"KQ7", vector, "a", false},
		{"KQ77", vector, "v", false},
		{"KQ77", seed, "a", false},
		{"KQ77", neighbor, "a", false},
	} {
		hits := []ragHit{seed, tc.tail, neighbor}
		retainRAGNeighbor(hits, 2, tokenizeRAGTerms(tc.query), map[string][]string{"b": {tc.src}})
		if hits[0].SourceID != "a" || (hits[1].SourceID != tc.tail.SourceID) != tc.want {
			t.Errorf("unexpected promotion for %+v", tc)
		}
	}
}
