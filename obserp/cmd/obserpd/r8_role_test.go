package main

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Class 2 (r8) and class A (r9): a blank, repeated, unknown or unreadable role never overrides an earlier or
// query value and is never read as absent, so a note is never widened to org_public. Each row runs through
// phiguard.ReadUpload, the knowledge upload handler and the store. "<over>" is a role one byte past the
// reader's per-part cap ending in hr; "<atcap>" is hr padded to exactly the cap.
func TestR8RoleFieldNeverWidened(t *testing.T) {
	const refused = "refused"
	rows := []struct {
		name, query string
		form        []string // role values, in order
		asFile      bool     // the role values go as file parts
		reader      string   // role ReadUpload returns, or refused
		want        string   // stored role, or refused
	}{
		{"blank form after query", "role=hr", []string{""}, false, "hr", "hr"},
		{"blank repeat after hr", "", []string{"hr", ""}, false, "hr", "hr"},
		{"space repeat after hr", "", []string{"hr", "  "}, false, "hr", "hr"},
		{"blank before hr", "", []string{"", "hr"}, false, "hr", "hr"},
		{"blank query before hr", "role=&role=hr", nil, false, "hr", "hr"},
		{"blank query then form", "role=", []string{"hr"}, false, "hr", "hr"},
		{"conflicting repeats", "", []string{"hr", "accountant"}, false, refused, refused},
		{"form conflicts with query", "role=hr", []string{"accountant"}, false, refused, refused},
		{"query repeats conflict", "role=hr&role=accountant", nil, false, refused, refused},
		{"unknown role", "", []string{"bogus"}, false, "bogus", refused},
		{"unknown query role", "role=everyone", nil, false, "everyone", refused},
		// r9: present but unreadable.
		{"r9 role past the value cap", "", []string{"<over>"}, false, refused, refused},
		{"r9 malformed query escape", "role=hr%", nil, false, refused, refused},
		{"r9 malformed query beside form role", "role=hr%", []string{"hr"}, false, refused, refused},
		{"r9 semicolon in query", "role=hr;x=1", nil, false, refused, refused},
		{"r9 malformed query key", "role%zz=hr", nil, false, refused, refused},
		{"r9 role sent as a file", "", []string{"hr"}, true, "", refused},
		{"r9 zero-width role", "", []string{"\u200bhr"}, false, "\u200bhr", refused},
		{"r9 spaced letters", "", []string{"h r"}, false, "h r", refused},
		{"r9 NUL in role", "", []string{"hr\x00"}, false, "hr\x00", refused},
		// r10: a role part whose disposition does not read (a "disp:" value is the part's hand-written
		// Content-Disposition, its value hr) is a bad request, never a value read as absent.
		{"r10 malformed disposition", "", []string{`disp:form-data; name="role"; bad`}, false, refused, refused},
		{"r10 attachment disposition", "", []string{`disp:attachment; name="role"`}, false, refused, refused},
		{"r10 no disposition", "", []string{"disp:"}, false, refused, refused},
		{"r10 unnamed field", "", []string{`disp:form-data; name=""`}, false, refused, refused},
		{"r10 hand-written disposition", "", []string{`disp:form-data; name="role"`}, false, "hr", "hr"},
		// r11: a part that names its field twice ("\n" starts another Content-Disposition header) is a bad
		// request: this reader took the first and stored org-wide, another takes the last.
		{"r11 role after folder", "", []string{"disp:form-data; name=\"folder\"\nform-data; name=\"role\""}, false, refused, refused},
		{"r11 folder after role", "", []string{"disp:form-data; name=\"role\"\nform-data; name=\"folder\""}, false, refused, refused},
		{"r11 role twice", "", []string{"disp:form-data; name=\"role\"\nform-data; name=\"role\""}, false, refused, refused},
		{"r11 role after a file", "", []string{"disp:form-data; name=\"file\"; filename=\"a.txt\"\nform-data; name=\"role\""}, false, refused, refused},
		{"r11 role in a second header case", "", []string{"disp:form-data; name=\"folder\"\ncontent-disposition:form-data; name=\"role\""}, false, refused, refused},
		{"r11 name twice in one header", "", []string{`disp:form-data; name="folder"; name="role"`}, false, refused, refused},
		// Must still pass.
		{"plain hr", "", []string{"hr"}, false, "hr", "hr"},
		{"plain query", "role=accountant", nil, false, "accountant", "accountant"},
		{"same repeat", "", []string{"hr", "hr"}, false, "hr", "hr"},
		{"no role", "", nil, false, "", ""},
		{"alias", "", []string{"finance"}, false, "finance", "accountant"},
		{"r9 padded", "", []string{"  hr  "}, false, "  hr  ", "hr"},
		{"r9 upper case", "", []string{"HR"}, false, "HR", "hr"},
		{"r9 nbsp and CRLF", "", []string{"\u00a0hr\r\n"}, false, "\u00a0hr\r\n", "hr"},
		{"r9 escaped query", "role=%68r", nil, false, "hr", "hr"},
		{"r9 plus in query", "role=+hr+", nil, false, " hr ", "hr"},
		{"r9 other query keys", "x=1&role=hr", nil, false, "hr", "hr"},
		{"r9 whitespace only", "", []string{"   "}, false, "   ", ""},
		{"r9 role at the value cap", "", []string{"<atcap>"}, false, "<atcap>", "hr"},
	}
	expand := func(v string, max int) string {
		switch v {
		case "<over>":
			return strings.Repeat(" ", max+1) + "hr"
		case "<atcap>":
			return strings.Repeat(" ", max-2) + "hr"
		}
		return v
	}
	body := func(form []string, asFile bool, file string, max int) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for _, v := range form {
			if d, ok := strings.CutPrefix(v, "disp:"); ok {
				h := textproto.MIMEHeader{}
				for i, d := range strings.Split(d, "\n") {
					// A "name:" prefix writes the next header under that spelling, as a raw client would.
					if k, v, ok := strings.Cut(d, ":"); ok && i > 0 {
						h[k] = append(h[k], v)
					} else if d != "" {
						h.Add("Content-Disposition", d)
					}
				}
				pw, _ := mw.CreatePart(h)
				_, _ = pw.Write([]byte("hr"))
				continue
			}
			if asFile {
				fw, _ := mw.CreateFormFile("role", "role.txt")
				_, _ = fw.Write([]byte(expand(v, max)))
				continue
			}
			_ = mw.WriteField("role", expand(v, max))
		}
		fw, _ := mw.CreateFormFile("file", file)
		fmt.Fprintf(fw, "คู่มือแผนกบุคคล ข้อ %s เรื่องวันลาพักร้อนประจำปี", file)
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}

	// Place 1: the reader keeps the first non-blank query or form value and refuses a conflicting repeat, a
	// malformed query and a value past its cap.
	const readerMax = 1 << 10
	for _, c := range rows {
		b, ct := body(c.form, c.asFile, "x.txt", readerMax)
		req := httptest.NewRequest(http.MethodPost, "/?"+c.query, b)
		req.Header.Set("Content-Type", ct)
		_, values, err := phiguard.ReadUpload(httptest.NewRecorder(), req, readerMax, 2<<20)
		got := refused
		if err == nil {
			got = values["role"]
		}
		if want := expand(c.reader, readerMax); got != want {
			t.Errorf("ReadUpload %s: role %.40q (err %v), want %.40q", c.name, got, err, want)
		}
	}

	// Place 2: the store refuses a role it does not know rather than store the note org-wide.
	store := datafactory.NewStore(t.TempDir())
	for i, c := range rows {
		if c.reader == refused || c.asFile {
			continue
		}
		e, _, _, err := store.SaveKnowledgeUploadFor(fixtureOrgID, "", "", fmt.Sprintf("r9-store-%02d.txt", i), expand(c.reader, readerMax), strings.NewReader(fmt.Sprintf("คู่มือแผนกบุคคล ข้อ %d", i)))
		if got := e.Role; err != nil || got != c.want {
			if c.want != refused || err == nil {
				t.Errorf("store %s: role %q err %v, want %q", c.name, got, err, c.want)
			}
		}
	}

	// Place 3: the knowledge upload handler.
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	for i, c := range rows {
		file := fmt.Sprintf("r8-role-%02d.txt", i)
		b, ct := body(c.form, c.asFile, file, datafactory.KnowledgeMaxFileBytes)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/knowledge?"+c.query, b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(owner)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got := readAllClose(t, res)
		if want := map[bool]int{true: http.StatusBadRequest, false: http.StatusOK}[c.want == refused]; res.StatusCode != want {
			t.Errorf("handler %s: %d, want %d: %.120s", c.name, res.StatusCode, want, got)
		}
	}
	// r10: the file name arrives as sent, folders kept, so the label in a folder is screened (nothing stored).
	raw := `บัตรประชาชน/notes/reports/Tax ID 1101700230708.txt`
	{
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, raw))
		pw, _ := mw.CreatePart(h)
		_, _ = pw.Write([]byte("ค่าน้ำ 450 บาท"))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(buf.Bytes()))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if parts, _, err := phiguard.ReadUpload(httptest.NewRecorder(), req, readerMax, 2<<20); err != nil || len(parts) != 1 || parts[0].Name != raw {
			t.Errorf("ReadUpload raw name: %+v %v", parts, err)
		}
		req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/knowledge", bytes.NewReader(buf.Bytes()))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(owner)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = readAllClose(t, res)
	}
	stored := map[string]string{}
	for _, f := range waitKnowledgeSettled(t, client, ts, owner).Status.Files {
		stored[f.Name] = f.Role
	}
	if _, ok := stored["Tax ID 1101700230708.txt"]; ok {
		t.Errorf("handler stored %q by its base name", raw)
	}
	for i, c := range rows {
		role, ok := stored[fmt.Sprintf("r8-role-%02d.txt", i)]
		if c.want == refused && ok || c.want != refused && (!ok || role != c.want) {
			t.Errorf("handler %s: stored %v role %q, want %q", c.name, ok, role, c.want)
		}
	}
}
