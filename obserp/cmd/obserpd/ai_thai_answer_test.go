package main

import (
	"strings"
	"testing"
)

// The finance answer from the real-window pass on 2026-12-06 (09b), streamed in uneven chunks.
func TestThaiAnswerFilterDropsGlossesMarkersAndJargon(t *testing.T) {
	t.Parallel()
	in := "สรุปการเงินของบริษัท โนส เดโม จำกัด (Obserp Demo — ข้อมูลสมมติ): ลูกหนี้ค้างรับ: 385,000.00 บาท (มีใบแจ้งหนี้ค้างชำระ 5 ฉบับ) " +
		"รายได้ประจำต่อเดือน (MRR) อยู่ที่ 75,000.00 บาท, ค่าใช้จ่ายต่อเดือน (Burn) 1,026,156.50 บาท (Total) และดีลขายที่กำลังเจรจาใน pipeline " +
		"มีมูลค่า 740,000.00 บาท [1][2][3][4][5][6] ใบเสร็จนี้ (read-only) ยังเป็น (pending expense) ดู [ข้อมูล ERP] และ EXP-00000-2026-000008 (VAT 7%) แนบรายงาน (DGH) เป็นไฟล์ (PDF)"
	for _, size := range []int{1, 3, 7, len(in)} {
		var f thaiAnswerFilter
		var got strings.Builder
		runes := []rune(in)
		for i := 0; i < len(runes); i += size {
			got.WriteString(f.Write(string(runes[i:min(i+size, len(runes))])))
		}
		got.WriteString(f.Flush())
		out := got.String()
		for _, banned := range []string{"(MRR)", "MRR", "(Burn)", "Burn", "pipeline", "Pipeline", "(Total)", "(read-only)", "(pending expense)", "[1]", "[6]"} {
			if strings.Contains(out, banned) {
				t.Fatalf("chunk %d: %q left in %q", size, banned, out)
			}
		}
		for _, kept := range []string{"(Obserp Demo — ข้อมูลสมมติ)", "(มีใบแจ้งหนี้ค้างชำระ 5 ฉบับ)", "75,000.00 บาท", "740,000.00 บาท", "[ข้อมูล ERP]", "EXP-00000-2026-000008", "(VAT 7%)", "(DGH)", "(PDF)"} {
			if !strings.Contains(out, kept) {
				t.Fatalf("chunk %d: %q lost from %q", size, kept, out)
			}
		}
		if out != cleanThaiAnswer(in)+" " && out != cleanThaiAnswer(in) {
			t.Fatalf("chunk %d: stream %q differs from the stored answer %q", size, out, cleanThaiAnswer(in))
		}
	}
}

func TestThaiAnswerFilterLetsUnclosedBracketsThrough(t *testing.T) {
	t.Parallel()
	if got := cleanThaiAnswer("ยอดรวม (ยังไม่ปิด และ [7 ต่อ"); got != "ยอดรวม (ยังไม่ปิด และ [7 ต่อ" {
		t.Fatalf("unclosed brackets were eaten: %q", got)
	}
	if !hasThai("ลา") || hasThai("leave days") {
		t.Fatal("hasThai")
	}
}

// OpenThai2.2 wrapped each paragraph of a Thai answer in <t>...</t> as plain text (D4 Q1, 2026-12-12;
// the tokenizer has no such token); the stream sent "</" and "t>" as separate deltas.
func TestThaiAnswerFilterDropsParagraphTags(t *testing.T) {
	t.Parallel()
	in := "การจำลองสถานการณ์ คือการ<t>สร้างแบบอย่าง</t>\n\n<t>ในเชิงธุรกิจ ถ้า a < b หรือ <b> ให้คงไว้</t>\n\n<t>ต่อ<t"
	want := "การจำลองสถานการณ์ คือการสร้างแบบอย่าง\n\nในเชิงธุรกิจ ถ้า a < b หรือ <b> ให้คงไว้\n\nต่อ<t"
	for _, size := range []int{1, 2, 3, len(in)} {
		var f thaiAnswerFilter
		var got strings.Builder
		runes := []rune(in)
		for i := 0; i < len(runes); i += size {
			got.WriteString(f.Write(string(runes[i:min(i+size, len(runes))])))
		}
		got.WriteString(f.Flush())
		if got.String() != want {
			t.Fatalf("chunk %d: %q", size, got.String())
		}
	}
	if got := cleanThaiAnswer(in); got != want {
		t.Fatalf("stored answer %q", got)
	}
}
