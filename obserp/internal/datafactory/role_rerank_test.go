package datafactory

import (
	"os"
	"testing"
)

// Opt-in: reranks with the real trusted venv and the cached checkpoint named by the env var.
func TestLiveRerankMLX(t *testing.T) {
	dir := os.Getenv("OBSERP_LIVE_MLX_RERANK_DIR")
	if dir == "" {
		t.Skip("live MLX rerank")
	}
	scores, err := NewStore("").RerankMLX(t.Context(), dir, "ลาพักร้อนได้กี่วันต่อปี", []string{
		"ระเบียบการลา: พนักงานมีสิทธิ์ลาพักร้อน 10 วันต่อปี",
		"Staff parking permits are issued by security.",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scores=%v", scores)
	if len(scores) != 2 || scores[0] <= scores[1] || scores[0] < 0.5 || scores[0] > 1 {
		t.Fatalf("unexpected rerank scores %v", scores)
	}
}
