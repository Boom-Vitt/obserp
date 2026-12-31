package datafactory

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/localai"
)

func TestQA365ImageOCRReview(t *testing.T) {
	// Real PNG decoding and quality checks, synthetic transcriptions only.
	img, _, err := image.Decode(bytes.NewReader(makeSyntheticScanJPEG(t, 20)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "notice.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, result PageOCRResult, readErr error) ExtractedDoc {
		t.Helper()
		calls := 0
		doc, err := ExtractKnowledgeDocument(t.Context(), path, func(_ context.Context, name string, page int, data []byte) (PageOCRResult, error) {
			calls++
			if name != "notice.png" || page != 1 || !bytes.Equal(data, buf.Bytes()) {
				t.Fatal("wrong OCR input")
			}
			return result, readErr
		})
		if err != nil || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
		return doc
	}
	const (
		rest  = "\nรหัสกิจกรรม: WALK-317\nวันนัด: 8 เมษายน 2031"
		first = "ชื่อกิจกรรม: เดินชมดาว" + rest
		other = "ชื่อกิจกรรม: เดินชมดอย" + rest
		form  = "แบบบันทึกกิจกรรมประจำสัปดาห์\nสถานที่: อาคารกลาง\n"
	)
	for _, tc := range []struct{ name, a, b string }{
		{"date", "วันที่: 1 12 2030", "วันที่: 11 2 2030"},
		{"amount", "ค่าห้อง 1 500 บาท", "ค่าห้อง 15 00 บาท"},
		{"lines", "ค่าห้อง 100\n50 บาท", "ค่าห้อง 10\n050 บาท"},
		{"decimal", "ค่าห้อง 1 5.00", "ค่าห้อง 15.00"},
		{"row_order", "100\n7", "7\n100"},
		{"split_reference", "ชื่อกิจกรรม: เดินชมดาว\nหน้า 1 2 3", "ชื่อกิจกรรม: เดินชมดอย\nหน้า 1 2 3"},
		{"tab", "จำนวน 2\t14", "จำนวน 21\t4"},
		{"crlf", "จำนวน 2\r\n14", "จำนวน 21\r\n4"},
		{"nbsp", "จำนวน 2\u00a014", "จำนวน 214"},
		{"zero_width", "จำนวน 2\u200b14", "จำนวน 214"},
		{"punctuation", "จำนวน 2.14", "จำนวน 2,14"},
		{"decimal_gap", "จำนวน 2. 14", "จำนวน 2.14"},
		{"fields", "วันแรก: 10\nวันถัดไป: 20", "วันแรก: 20\nวันถัดไป: 10"},
		{"same_value", "วันแรก: 10\nวันถัดไป:", "วันแรก:\nวันถัดไป: 10"},
		{"moved_labels", "วันแรก:\n10\nวันถัดไป:\n20", "วันถัดไป:\n10\nวันแรก:\n20"},
		{"section_labels", "ห้อง ก\nจำนวน: 10\nห้อง ข\nจำนวน: 20", "ห้อง ข\nจำนวน: 10\nห้อง ก\nจำนวน: 20"},
		{"moved_rows", "วันแรก: 10\nวันถัดไป: 20", "วันถัดไป: 20\nวันแรก: 10"},
		{"inventory", "ชั้นวาง ก 3 41\nชั้นวาง ข 8", "ชั้นวาง ก 34 1\nชั้นวาง ข 8"},
	} {
		for direction, pair := range map[string][2]string{"forward": {tc.a, tc.b}, "reverse": {tc.b, tc.a}} {
			t.Run(tc.name+"/"+direction, func(t *testing.T) {
				primary, second := form+pair[0], form+pair[1]
				doc := read(t, PageOCRResult{Text: primary, Independent: second}, nil)
				if doc.Flagged || doc.Body != strings.ReplaceAll(primary, "\r\n", "\n") || len(doc.FailedPages) != 0 || doc.ReasonTH != "" || !strings.Contains(doc.KindLabelTH, "OCR ยังไม่ยืนยัน") {
					t.Fatalf("expected unchanged unconfirmed primary: %+v", doc)
				}
			})
		}
	}
	for _, tc := range []struct{ name, primary, second string }{
		{"name_only", first, other},
		{"contiguous_reference", form + "ชื่อกิจกรรม: เดินชมดอย\nหน้า 123", form + "ชื่อกิจกรรม: เดินชมดาว\nหน้า 123"},
		{"another_form", "ทะเบียนต้นไม้\nแปลง: บัวหลวง\nหมายเลข: A-6034", "ทะเบียนต้นไม้\nแปลง ： บัว สาย\nหมายเลข: A-6034"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := read(t, PageOCRResult{Text: tc.primary, Independent: tc.second, Fields: &localai.OCRFields{}}, nil)
			if !doc.Flagged || doc.Title != "notice" || doc.Body != "" || doc.ReasonTH != "ระงับการนำเข้าภาพนี้ไว้เพราะผลอ่านสองครั้งไม่ตรงกัน กรุณาตรวจสอบต้นฉบับหรือใช้ภาพที่ชัดขึ้น" {
				t.Fatalf("expected review without either transcription: %+v", doc)
			}
		})
	}
	for _, tc := range []struct {
		name, primary, second string
		agrees                bool
	}{
		{"single", first, "", false},
		{"same_primary_repeated", first + "\n" + first, "", false},
		{"independent_agreement", first, first, true},
		{"numeric_spacing", form + "วันที่: 1 12 2030", form + "วันที่ ： 1\t12\u00a0 2030", true},
		{"same_rows", form + "100\n7", form + " 100\r\n 7", true},
		{"spacing", first, "ชื่อ กิจกรรม ： เดิน\u200bชม ดาว \r\n\nรหัสกิจกรรม : WALK-317\nวันนัด: 8 เมษายน 2031", true},
		{"wrapped", first, "ชื่อกิจกรรม: เดินชม\nดาว" + rest, true},
		{"reordered", first, rest + "\nชื่อกิจกรรม: เดินชมดาว", true},
		{"english_form", "Activity: Night hike" + rest, "Activity: Morning walk" + rest, false},
		{"insufficient_text", "ชนิด: ดอกดาวเรือง\nB-130", "ชนิด: บัวบก\nB-130", false},
		{"weak_context", "ชื่อกิจกรรม: เดินชมดาว\nหน้า 1", "ชื่อกิจกรรม: เดินชมดอย\nหน้า 1", false},
		{"ambiguous_glyphs", first, "ชื่อกิจกรรม: เเเเเ" + rest, false},
		{"unreadable", first, "ชื่อกิจกรรม: [unreadable]" + rest, false},
		{"invalid_cluster", first, "ชื่อกิจกรรม: ่ดอกไม้" + rest, false},
		{"no_matching_context", first, "ชื่อกิจกรรม: เดินชมดอย\nรหัสกิจกรรม: BIKE-102", false},
		{"ambiguous_label", first, other + "\nชื่อกิจกรรม: เดินชมดาว", false},
		{"repeated_label", first + "\nชื่อกิจกรรม: เดินชมป่า", other + "\nชื่อกิจกรรม: เดินชมป่า", false},
		{"partial_read", first, "ชื่อกิจกรรม: เดินชม" + rest + "\n[unreadable]", false},
		{"damaged_context", first, other + " ???", false},
		{"unrelated_thai", first, "ประกาศเรื่องการเดินทางไปต่างจังหวัด" + rest, false},
		{"unrelated_english", first, "Test activity: Blue Sky" + rest, false},
		{"free_text", "เปิดบริการทุกวันช่วงเช้า" + rest, "เปิดบริการทุกวันช่วงเย็น" + rest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := read(t, PageOCRResult{Text: tc.primary, Independent: tc.second}, nil)
			if doc.Flagged || doc.Body != tc.primary || len(doc.FailedPages) != 0 || doc.ReasonTH != "" || strings.Contains(doc.KindLabelTH, "ยังไม่ยืนยัน") == tc.agrees {
				t.Fatalf("expected untouched primary and accurate uncertainty label: %+v", doc)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		result PageOCRResult
		err    error
		want   string
	}{
		{"secondary_digits", PageOCRResult{Text: first, Independent: other + " ๒๕๗๔"}, nil, "ตัวเลขไทย"},
		{"arithmetic", PageOCRResult{Text: first + "\n1. Tea 10.00\n2. Milk 20.00\nSubtotal 40.00\nTotal 40.00", Independent: other}, nil, "บวกรวมไม่ตรง"},
		{"patient", PageOCRResult{Text: first + "\nHN 651187"}, nil, "ผู้ป่วย"},
		{"failed", PageOCRResult{Text: first, Independent: other}, errors.New("internal detail"), "ไม่สำเร็จ"},
		{"refused", PageOCRResult{Text: first}, &PageRefusedError{ReasonTH: "ห้ามนำเข้า"}, "ห้ามนำเข้า"},
		{"unreadable_primary", PageOCRResult{Text: "[unreadable]", Independent: first}, nil, "ไม่พบข้อความ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := read(t, tc.result, tc.err)
			if !doc.Flagged || doc.Body != "" || !strings.Contains(doc.ReasonTH, tc.want) || strings.Contains(doc.ReasonTH, "internal detail") {
				t.Fatalf("wrong refusal: %+v", doc)
			}
		})
	}
	t.Run("mask_before_return", func(t *testing.T) {
		text := first + "\nBearer " + strings.Repeat("x", 24)
		doc := read(t, PageOCRResult{Text: text}, nil)
		if doc.Flagged || doc.Body != first+"\nBearer [REDACTED]" {
			t.Fatalf("redaction changed: %+v", doc)
		}
	})
}
