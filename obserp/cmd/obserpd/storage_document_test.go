package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestStorageFilesOfficeMedia(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	rt.casRoot = t.TempDir()
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	const email, pw = "dept@fixture.invalid", "Fixture-Office-2026!"
	addBotTestMember(t, rt, email, pw, "dept_requester", []string{"documents:access", "documents:create"})
	member := loginUserForFrontier(t, c, ts.URL, email, pw)
	png, err := base64.StdEncoding.DecodeString(stripBase64DataURL(makeValidPNGDataURL(32, 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bill.docx", "bill.xlsx"} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			add := func(key, value string) {
				f, err := z.Create(key)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.Write([]byte(value)); err != nil {
					t.Fatal(err)
				}
			}
			add("[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/></Types>`)
			if strings.HasSuffix(name, ".docx") {
				add("word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Paper 245.00</w:t></w:r></w:p></w:body></w:document>`)
				add("word/media/image1.png", string(png))
			} else {
				add("xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"/>`)
				add("xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Paper 245.00</t></is></c></row></sheetData></worksheet>`)
				add("xl/media/image1.png", string(png))
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			got := uploadStoredFile(t, c, ts.URL, member, "prepare_document", name, buf.Bytes(), 200)
			if len(got) != 1 || got["text"] != "Paper 245.00" {
				t.Fatal("expected only the extracted text")
			}
			for _, scope := range []string{"chat", "kb"} {
				blocked := uploadStoredFile(t, c, ts.URL, owner, scope, name, buf.Bytes(), 422)
				if blocked["reason"] != "office_media" || len(blocked) != 3 {
					t.Fatal("expected a generic Office media refusal")
				}
			}
		})
	}
	checkNoOCRFiles(t, rt)
}

func TestPrepareOCRDocument(t *testing.T) {
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: testEnv()})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	const purpose = "prepare_document"
	for _, tt := range []struct {
		name, body, scope, purpose string
		want                       int
	}{
		{"ใบส่งของ.txt", "บริษัททดสอบ\nยอดสุทธิ 245.00", purpose, purpose, 200},
		{"บิล.csv", "label,total\nitems,245.00", purpose, purpose, 200},
		{"sample.md", "Receipt\nSubtotal 245.00", purpose, purpose, 200},
		{"form.txt", "Patient HN 651187", purpose, purpose, 422},
		{"long.txt", strings.Repeat("A ", 16000), purpose, purpose, 422},
		{"empty.txt", "   ", purpose, purpose, 422},
		{"rename.docx", "fake document", purpose, purpose, 422},
		{"sample.txt", "receipt", purpose, "chat", 400},
		{"sample.txt", "receipt", "chat", purpose, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, b := postStorageFile(t, c, ts.URL, owner, tt.scope, tt.purpose, tt.name, []byte(tt.body), tt.want)
			var out map[string]any
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			if tt.want == 200 {
				text, _ := out["text"].(string)
				if len(out) != 1 || !strings.Contains(text, "245.00") {
					t.Fatal("expected extracted text only")
				}
			} else if out["text"] != nil || out["id"] != nil || strings.Contains(string(b), "651187") {
				t.Fatal("unexpected file or private text")
			}
		})
	}
}
