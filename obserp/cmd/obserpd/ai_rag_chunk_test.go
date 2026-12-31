package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestChunkByHeadingsKeepsRowsAndPages(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	rows := map[string]bool{}
	for page := 1; page <= 3; page++ {
		if page > 1 {
			b.WriteString("\f")
		}
		fmt.Fprintf(&b, "# หมวด %d\n\n", page)
		b.WriteString("| รหัส | รายการ | จำนวน |\n|---|---|---|\n")
		for r := 0; r < 60; r++ {
			row := fmt.Sprintf("| P%d-%02d | ค่ายาผู้ป่วยในหอผู้ป่วยอายุรกรรม | %d บาท |", page, r, 100+r)
			rows[row] = true
			b.WriteString(row + "\n")
		}
		b.WriteString("\n## ข้อปฏิบัติ\n" + strings.Repeat("ตรวจสอบสิทธิ์ผู้ป่วยก่อนเบิกจ่ายทุกครั้ง ", 20) + "\n")
	}
	body := b.String()
	spans := chunkByHeadings(body)
	if len(spans) < 3 {
		t.Fatalf("want at least one chunk per page, got %d", len(spans))
	}
	runes := []rune(body)
	seen := map[string]bool{}
	for i, sp := range spans {
		if sp.Ordinal != i || sp.Content != string(runes[sp.SpanStart:sp.SpanEnd]) {
			t.Fatalf("chunk %d: ordinal or span mismatch", i)
		}
		if n := sp.SpanEnd - sp.SpanStart; n > ragChunkMaxRunes {
			t.Fatalf("chunk %d has %d runes, over the knowledge_chunks cap", i, n)
		}
		if sp.Page < 1 || sp.Page > 3 || strings.ContainsRune(sp.Content, '\f') {
			t.Fatalf("chunk %d: page %d, crosses page=%v", i, sp.Page, strings.ContainsRune(sp.Content, '\f'))
		}
		for _, line := range strings.Split(sp.Content, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "| P") && !rows[line] {
				t.Fatalf("chunk %d splits a table row: %q", i, line)
			}
			seen[line] = true
		}
		if want := fmt.Sprintf("| P%d-", sp.Page); strings.Contains(sp.Content, "| P") && !strings.Contains(sp.Content, want) {
			t.Fatalf("chunk %d on page %d holds another page's rows", i, sp.Page)
		}
	}
	for row := range rows {
		if !seen[row] {
			t.Fatalf("row lost: %q", row)
		}
	}
	if got := chunkLabel(spans[0].Ordinal, spans[0].Content); got != "chunk 1 > หมวด 1" {
		t.Fatalf("label = %q", got)
	}
}

func TestChunkByHeadingsWithoutPagesKeepsShortArticleWhole(t *testing.T) {
	t.Parallel()
	body := "# ลาป่วย\nพนักงานลาป่วยได้ 30 วันต่อปี\n## เอกสาร\nใบรับรองแพทย์เมื่อลาเกิน 3 วัน"
	spans := chunkByHeadings(body)
	if len(spans) != 1 || spans[0].Page != 0 || spans[0].Content != body {
		t.Fatalf("got %+v", spans)
	}
	if got := chunkLabel(0, "no heading here"); got != "chunk 1" {
		t.Fatalf("label = %q", got)
	}
}
