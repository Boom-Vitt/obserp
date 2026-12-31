package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const defaultPromptBudget = 32000

// promptTooLongTH answers a message that cannot fit even with all history and passages dropped.
const promptTooLongTH = "ข้อความนี้ยาวเกินกว่าที่ผู้ช่วยจะอ่านได้ในครั้งเดียว กรุณาย่อหรือแบ่งเป็นหลายข้อความแล้วส่งใหม่"

// Limit prompt overrides even when the served MLX context is larger.
const maxPromptBudget = 65536

func (e daemonEnv) promptBudgetTokens(_ string) int {
	budget := defaultPromptBudget
	if n, err := strconv.Atoi(strings.TrimSpace(e.PromptBudget)); err == nil && n >= 4096 {
		budget = n
	}
	return min(budget, maxPromptBudget, e.maxMLXContextTokens())
}

// estimateTokens never undercounts: weights were fitted against the Qwen3.5-9B and Qwen3.8-27B
// tokenizers on 290 Thai/English ERP chat samples (lowest estimate/real ratio 1.05).
// mlx_lm.server has no tokenize endpoint, so the count is estimated before sending.
func estimateTokens(s string) int {
	var w float64
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			w++
		case r < 128 && (r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\v' || r == '\f' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')):
			w += 1.0 / 3
		case r < 128:
			w++
		default:
			w += 0.65
		}
	}
	return int(math.Ceil(w))
}

func estimateMessageTokens(m map[string]any) int {
	n := 8 // role markers of the chat template
	if s, ok := m["content"].(string); ok {
		n += estimateTokens(s)
	} else if m["content"] != nil {
		raw, _ := json.Marshal(m["content"])
		n += estimateTokens(string(raw))
	}
	if calls, ok := m["tool_calls"]; ok {
		raw, _ := json.Marshal(calls)
		n += estimateTokens(string(raw))
	}
	return n
}

// estimateChatTokens counts messages plus the tool schemas the template renders into the prompt.
func estimateChatTokens(msgs, tools []map[string]any) int {
	n := 0
	for _, m := range msgs {
		n += estimateMessageTokens(m)
	}
	if len(tools) > 0 {
		raw, _ := json.Marshal(tools)
		n += 200 + estimateTokens(string(raw))
	}
	return n
}

type budgetFit struct {
	Msgs     []map[string]any
	History  int // history messages dropped
	Passages int // retrieved passages dropped (RAG hits, then the graph excerpt message)
	Tokens   int
	OK       bool
}

const graphContextOpen = "<local_graph_vector_context>"

func isGraphContextMsg(m map[string]any) bool {
	s, _ := m["content"].(string)
	return m["role"] == "user" && strings.HasPrefix(s, graphContextOpen)
}

// promptLayoutCache reports OBSERP_AI_PROMPT_LAYOUT=cache: the chat's system message stays byte-identical
// across turns so mlx_lm.server reuses its prompt cache, and this turn's retrieved data rides in the newest
// user message instead (search hits first). Any other value keeps the legacy layout.
func (e daemonEnv) promptLayoutCache() bool {
	return strings.TrimSpace(e.PromptLayout) == "cache"
}

// prefixReuse reports OBSERP_AI_PREFIX_REUSE=1: summary rolls run in chunks, so in the cache layout the cached
// thread prefix holds between rolls instead of shifting by one turn on every ask.
func (e daemonEnv) prefixReuse() bool {
	return strings.TrimSpace(e.PrefixReuse) == "1"
}

// fitPromptBudget drops the oldest history first, then the lowest-ranked RAG hits, then the graph
// excerpts. The system message (except its RAG block), the tools, the newest user message (except a RAG
// block at its start) and the tool rounds after it are never dropped. OK is false when they alone exceed
// the budget. The cache layout keeps the last exchange until hits and excerpts are gone, and drops a
// reply with its question so the history after the cached system prefix still opens with a user turn.
func fitPromptBudget(msgs, tools []map[string]any, budget int, cache bool) budgetFit {
	fit := budgetFit{Msgs: slices.Clone(msgs), Tokens: estimateChatTokens(msgs, tools)}
	newest := -1
	for i := len(fit.Msgs) - 1; i >= 0; i-- {
		if fit.Msgs[i]["role"] == "user" && !isGraphContextMsg(fit.Msgs[i]) {
			newest = i
			break
		}
	}
	isHistory := func(m map[string]any) bool {
		return !isGraphContextMsg(m) && (m["role"] == "user" || m["role"] == "assistant")
	}
	dropHistory := func(keep int) {
		left := 0
		for i := 1; i < newest; i++ {
			if isHistory(fit.Msgs[i]) {
				left++
			}
		}
		for i := 1; i < newest && left > keep; {
			m := fit.Msgs[i]
			if !isHistory(m) {
				i++
				continue
			}
			if fit.Tokens <= budget && !(cache && fit.History > 0 && m["role"] == "assistant") {
				break
			}
			fit.Tokens -= estimateMessageTokens(m)
			fit.Msgs = slices.Delete(fit.Msgs, i, i+1)
			fit.History++
			newest--
			left--
		}
	}
	keep := 0
	if cache {
		keep = 2
	}
	dropHistory(keep)
	for fit.Tokens > budget {
		i := -1
		if len(fit.Msgs) > 0 && fit.Msgs[0]["role"] == "system" {
			if s, _ := fit.Msgs[0]["content"].(string); strings.Contains(s, ragOpen) {
				i = 0
			}
		}
		if i < 0 && newest > 0 {
			// Only at the message start: the member's own text after it may quote the tag.
			if s, _ := fit.Msgs[newest]["content"].(string); strings.HasPrefix(s, ragOpen) {
				i = newest
			}
		}
		if i < 0 {
			break
		}
		content, _ := fit.Msgs[i]["content"].(string)
		trimmed, ok := dropLastRAGHit(content)
		if !ok {
			break
		}
		m := maps.Clone(fit.Msgs[i])
		m["content"] = trimmed
		fit.Tokens += estimateTokens(trimmed) - estimateTokens(content)
		fit.Msgs[i] = m
		fit.Passages++
	}
	if fit.Tokens > budget {
		if i := slices.IndexFunc(fit.Msgs, isGraphContextMsg); i >= 0 {
			fit.Tokens -= estimateMessageTokens(fit.Msgs[i])
			fit.Msgs = slices.Delete(fit.Msgs, i, i+1)
			fit.Passages++
			if i < newest {
				newest--
			}
		}
	}
	if keep > 0 && fit.Tokens > budget {
		dropHistory(0)
	}
	fit.OK = fit.Tokens <= budget
	return fit
}

const ragOpen, ragClose = "\n<rag_citations>\n", "\n</rag_citations>"

// dropLastRAGHit removes the last (lowest-scored) hit of the <rag_citations> block, and the block once empty.
func dropLastRAGHit(content string) (string, bool) {
	start := strings.Index(content, ragOpen)
	if start < 0 {
		return content, false
	}
	// json.Marshal escapes '<' inside hits, so the first closing tag after the block start is the block's own.
	end := strings.Index(content[start:], ragClose)
	if end < 0 {
		return content, false
	}
	end += start
	var hits []json.RawMessage
	if json.Unmarshal([]byte(content[start+len(ragOpen):end]), &hits) != nil || len(hits) == 0 {
		return content[:start] + content[end+len(ragClose):], true
	}
	hits = hits[:len(hits)-1]
	if len(hits) == 0 {
		return content[:start] + content[end+len(ragClose):], true
	}
	raw, _ := json.Marshal(hits)
	return content[:start] + ragOpen + string(raw) + content[end:], true
}

// kbPromptOverheadTokens covers the knowledge answer's Thai system prompt, labels and template.
const kbPromptOverheadTokens = 600

// fitKBPassages drops the lowest-ranked knowledge passages until the answer prompt fits; at least one stays.
func fitKBPassages(budget int, question string, passages []kbPassage) ([]kbPassage, int) {
	total := kbPromptOverheadTokens + estimateTokens(question)
	for _, p := range passages {
		total += estimateTokens(p.Title+clipSnippet(p.Content, 1600)) + 8
	}
	kept := len(passages)
	for kept > 1 && total > budget {
		kept--
		total -= estimateTokens(passages[kept].Title+clipSnippet(passages[kept].Content, 1600)) + 8
	}
	return passages[:kept], len(passages) - kept
}

// aiTrim names the request route and what the budget guard dropped, for the request log line.
type aiTrim struct {
	Route    string
	History  int
	Passages int
}

type aiTrimKey struct{}

func withAITrim(ctx context.Context, t aiTrim) context.Context {
	return context.WithValue(ctx, aiTrimKey{}, t)
}

// aiUsage is the OpenAI usage block; mlx_lm.server sends it in the last stream chunk when asked.
type aiUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// aiRequestLogLine carries counts and timings only, never prompt or answer text.
func aiRequestLogLine(ctx context.Context, fallbackRoute, model string, u aiUsage, ttft, total time.Duration) string {
	t, _ := ctx.Value(aiTrimKey{}).(aiTrim)
	if t.Route == "" {
		t.Route = fallbackRoute
	}
	return fmt.Sprintf("obserpd ai request route=%s model=%q prompt_tokens=%d completion_tokens=%d cached_tokens=%d ttft_ms=%d total_ms=%d history_trimmed=%d passages_trimmed=%d",
		t.Route, model, u.PromptTokens, u.CompletionTokens, u.PromptTokensDetails.CachedTokens, ttft.Milliseconds(), total.Milliseconds(), t.History, t.Passages)
}

func logAIRequest(ctx context.Context, fallbackRoute, model string, u aiUsage, ttft, total time.Duration) {
	log.Print(aiRequestLogLine(ctx, fallbackRoute, model, u, ttft, total))
}
