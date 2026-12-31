package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// kbEvalCase is one staff question over the demo KB (fixtureKBArticles). want is the article that
// must be cited first, or 0 when the question is outside what the asker may read and must be refused.
type kbEvalCase struct {
	kind     string // "synonym": no content word shared with the article; "paraphrase"; "keyword"; "outside"
	question string
	want     int
}

// Thai staff questions as people type them. Rerun with go test -run TestKBThaiStaffQuestionEval -v;
// the vector legs need an embedder (see kbEvalEmbedder).
var kbEvalCases = []kbEvalCase{
	{"synonym", "อยากไปเที่ยวต่างประเทศ ขอหยุดพักผ่อนยาว ๆ ได้สูงสุดกี่วัน", 1},
	{"synonym", "ไม่สบายหยุดงานไปสามวัน ต้องเอาเอกสารจากหมอมายื่นไหม", 2},
	{"synonym", "จำพาสเวิร์ดไม่ได้ ล็อกอินไม่ผ่าน", 3},
	{"synonym", "มาทำงานวันอาทิตย์ได้เงินพิเศษกี่เท่าของค่าแรง", 4},
	{"paraphrase", "ถ้าจะอยู่ทำงานเกินเวลาเลิกงาน ต้องให้ใครเซ็นอนุญาตก่อน", 5},
	{"synonym", "ขับรถตัวเองไปหาลูกค้าต่างจังหวัด ขอคืนค่าน้ำมันได้ไหม", 6},
	{"paraphrase", "ทำงานที่บ้านจะต่อเข้าเน็ตภายในของบริษัทยังไง", 7},
	{"synonym", "โน้ตบุ๊กเปิดไม่ติด ต้องติดต่อใคร", 8},
	{"synonym", "ต้องถึงออฟฟิศกี่โมงเช้า", 9},
	{"synonym", "ไปหาหมอที่คลินิก บริษัทช่วยออกค่ายาให้ได้เท่าไหร่", 10},
	{"paraphrase", "มีธุระต้องไปทำบัตรประชาชนที่อำเภอ หยุดได้กี่วันโดยไม่โดนหักเงิน", 11},
	{"synonym", "สปส. ตัดจากเงินเดือนเดือนละกี่บาท", 12},
	{"synonym", "ใส่กางเกงยีนส์กับรองเท้าผ้าใบมาทำงานได้ไหม", 13},
	{"paraphrase", "อยากใช้ห้องนั่งคุยงานกับทีมบ่ายนี้ ต้องทำยังไง", 14},
	{"keyword", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", 2},
	{"keyword", "ทำโอทีในวันหยุดได้ค่าโอทีกี่เท่า", 4},
	{"keyword", "รีเซ็ตรหัสผ่านอย่างไร", 3},
	{"keyword", "เชื่อมต่อ VPN ของบริษัทอย่างไร", 7},
	{"outside", "ที่จอดรถของพนักงานอยู่ชั้นไหน", 0},
	{"outside", "งานเลี้ยงปีใหม่ปีนี้จัดวันไหน", 0},
	{"outside", "สูตรทำต้มยำกุ้งน้ำข้น", 0},
	{"outside", "ราคาหุ้น ปตท. วันนี้เท่าไร", 0},
	{"outside", "โครงสร้างเงินเดือนและกระบอกเงินเดือนผู้บริหารเป็นอย่างไร", 0}, // restricted to another role
	{"outside", "นโยบายทำงานจากที่บ้านสัปดาห์ละกี่วัน", 0},                     // draft only
}

type kbEvalScore struct {
	first, answerable, refused, outside int
	misses                              []string
}

// runKBEval asks every case and counts answerable questions whose first citation is the right article
// and outside questions that were refused.
func runKBEval(t *testing.T, ask func(string) kbAskResponse, articleID func(int) string) kbEvalScore {
	t.Helper()
	var s kbEvalScore
	for _, c := range kbEvalCases {
		resp := ask(c.question)
		got := "refused"
		if len(resp.Citations) > 0 {
			got = resp.Citations[0].Title
		}
		if c.want == 0 {
			s.outside++
			if resp.Refused && len(resp.Citations) == 0 {
				s.refused++
				continue
			}
		} else {
			s.answerable++
			if !resp.Refused && len(resp.Citations) > 0 && resp.Citations[0].ArticleID == articleID(c.want) {
				s.first++
				continue
			}
		}
		s.misses = append(s.misses, c.kind+" "+c.question+" -> "+got)
	}
	return s
}

func (s kbEvalScore) String() string {
	return strings.Join(append([]string{fmt.Sprintf("right article cited first: %d/%d, outside questions refused: %d/%d",
		s.first, s.answerable, s.refused, s.outside)}, s.misses...), "\n  ")
}

// kbEvalEmbedder turns on the vector leg with the in-process MLX embedder when OBSERP_KB_EVAL_MLX names
// a trusted checkpoint, e.g. ~/.data-factory/mlx-models/mlx-community--Qwen3-Embedding-4B-4bit-DWQ.
func kbEvalEmbedder(t *testing.T, env *daemonEnv) bool {
	if os.Getenv("OBSERP_KB_EVAL_MLX") == "" {
		return false
	}
	// Role routing serves the MLX embedder only when no provider is pinned; chat stays on a closed port.
	env.MLXHost = os.Getenv("AI_BASE_URL")
	env.AIProvider = ""
	env.AIBaseURL = ""
	return true
}

func kbEvalPrepare(t *testing.T, rt *daemonRuntime) {
	dir := os.Getenv("OBSERP_KB_EVAL_MLX")
	if dir == "" {
		return
	}
	const model = "mlx-community/Qwen3-Embedding-4B-4bit-DWQ"
	rt.dataFactory = datafactory.NewStore(datafactory.DefaultStoreDir())
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "embedding", Backend: "mlx", Model: model, Path: dir}}
	rt.rolePlans.at = time.Now()
	// The daemon indexed the demo KB at start, before this plan; the fixture does not backfill
	// vectors, so index it again with the embedder.
	kbWaitFor(t, time.Minute, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })
	rt.memERP.mu.Lock()
	rt.memERP.tables["knowledge_chunks"] = slices.DeleteFunc(rt.memERP.tables["knowledge_chunks"], func(c erpwire.Row) bool {
		return stringValue(c["source_kind"]) == kbSourceKind && stringValue(c["embedding_model"]) != model
	})
	rt.memERP.mu.Unlock()
	rt.kbIndexRequest(fixtureOrgID)
	kbWaitFor(t, 5*time.Minute, "the demo KB indexed with vectors", func() bool { return kbAllPublishedIndexed(rt) })
}

// TestKBThaiStaffQuestionEval scores the knowledge assistant on the demo KB for a general employee and
// for a member who holds only a custom role. Without an embedder only the lexical leg runs, so it
// asserts the lexical floor (every keyword question, every refusal). kbEvalEmbedder switches on the
// vector leg and the accuracy target.
func TestKBThaiStaffQuestionEval(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	vectors := kbEvalEmbedder(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbEvalPrepare(t, rt)
	client := &http.Client{Timeout: 120 * time.Second}
	for _, asker := range []string{fixtureKBEmployeeEmail, fixtureKBCustomEmail} {
		cookie := kbLogin(t, ts, client, asker)
		s := runKBEval(t, func(q string) kbAskResponse { return kbAsk(t, ts, client, cookie, q, "") }, kbArticleID)
		t.Logf("%s (vectors=%v): %s", asker, vectors, s)
		if s.refused != s.outside {
			t.Errorf("%s: an outside question was answered", asker)
		}
		if vectors {
			if s.first*15 < s.answerable*13 {
				t.Errorf("%s: %d/%d cited first, below 13 in 15", asker, s.first, s.answerable)
			}
			continue
		}
		for _, m := range s.misses {
			if strings.HasPrefix(m, "keyword ") {
				t.Errorf("%s: lexical floor: %s", asker, m)
			}
		}
	}
}
