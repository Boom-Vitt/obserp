package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// R8 class 3: every write path goes through the gate, file names and record keys included.
func TestR8DataFactoryRecordGoesThroughGate(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	record := func(parser, file, sha string, rows ...map[string]any) (int, string) {
		dataset := map[string]string{"csv": "product", "chat_text": "chat_message"}[parser]
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
			"command": "record",
			"data":    map[string]any{"dataset": dataset, "parser": parser, "file": map[string]any{"name": file, "bytes": 10, "sha256": sha}, "rows": rows},
		}, owner)
		return res.StatusCode, string(readAllClose(t, res))
	}
	row := func(key string, cleaned map[string]any) map[string]any {
		return map[string]any{"row": 1, "key": key, "raw": "x", "cleaned": cleaned}
	}
	clean := map[string]any{"sku": "SKU-1", "name": "กาแฟ", "price": "1,250.50"}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("products.csv")))

	refuse := []struct {
		name, parser, file, sha string
		row                     map[string]any
		leak                    string
	}{
		{"HN file name", "csv", "HN-651187.txt", "", row("k1", clean), "651187"},
		{"national ID file name", "csv", "3109900123453.csv", "", row("k2", clean), "3109900123453"},
		{"Thai file name with HN", "csv", "ผู้ป่วย HN 651187.csv", "", row("k3", clean), "651187"},
		{"HN record key", "csv", "products.csv", "", row("HN 651187", clean), "651187"},
		{"national ID record key", "csv", "products.csv", "", row("3-1099-00123-45-3", clean), "3-1099"},
		{"HN in a structured cell", "csv", "products.csv", "", row("k4", map[string]any{"sku": "SKU-2", "name": "HN 651187"}), "651187"},
		{"HN split by a UUID in the key", "csv", "products.csv", "", row("HN abcdefa1-1017-4023-8700-abcdef012345 651187", clean), "651187"},
		{"chat file name with HN", "chat_text", "HN-651187-chat.txt", "", row("c1", map[string]any{"text": "ok"}), "651187"},
		// self-review: the caller's 64-character file digest is stored as sent
		{"HN in the file digest", "csv", "products.csv", fmt.Sprintf("%-64s", "HN 651187"), row("k5", clean), "651187"},
		{"national ID in the file digest", "csv", "products.csv", fmt.Sprintf("%-64s", "3109900123453"), row("k6", clean), "3109900123453"},
	}
	for _, c := range refuse {
		status, body := record(c.parser, c.file, c.sha, c.row)
		if status != http.StatusUnprocessableEntity || !strings.Contains(body, "patient_data_blocked") || !strings.Contains(body, "ผู้ป่วย") || strings.Contains(body, c.leak) {
			t.Errorf("%s: want 422 Thai patient_data_blocked, got %d %.160s", c.name, status, body)
		}
	}
	rt.dataFactoryMu.Lock()
	stored := fmt.Sprintf("%+v", rt.dataFactoryRuns)
	rt.dataFactoryMu.Unlock()
	for _, c := range refuse {
		if strings.Contains(stored, c.leak) {
			t.Errorf("%s: refused record was stored", c.name)
		}
	}

	pass := []struct {
		name, parser, file, sha string
		row                     map[string]any
		want                    string
	}{
		{"clean names", "csv", "products.csv", "", row("p1", clean), `"cleaned":1`},
		{"Thai file name", "csv", "สินค้า-ธันวาคม.csv", "", row("p2", clean), `"cleaned":1`},
		{"server UUID file name and key", "csv", "abcdefa1-1017-4023-8700-abcdef012345.csv", "", row("abcdefa1-1017-4023-8700-abcdef012346", clean), `"cleaned":1`},
		{"phone and juristic tax ID", "csv", "vendors.csv", "", row("p3", map[string]any{"sku": "S3", "name": "โทร 0812345678 เลขผู้เสียภาษี 0105551234567"}), `"cleaned":1`},
		{"real file digest", "csv", "products.csv", digest, row("p4", clean), `"cleaned":1`},
		{"free-text patient row is dropped and counted", "chat_text", "team.txt", "", map[string]any{"row": 1, "key": "c2", "raw": "HN 651187 มาตรวจ", "cleaned": map[string]any{"text": "HN 651187"}}, `"patient_data":1`},
	}
	for _, c := range pass {
		if status, body := record(c.parser, c.file, c.sha, c.row); status != http.StatusOK || !strings.Contains(body, c.want) {
			t.Errorf("%s: want 200 with %s, got %d %.160s", c.name, c.want, status, body)
		}
	}
}
