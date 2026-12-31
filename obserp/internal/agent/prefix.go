// Package agent implements obserp's deterministic Go agent kernel:
// byte-0 KV-prefix caching with id_slot affinity, dynamic thinking_effort
// routing, CaMeL + ASI04 data-taint capability gating, and bounded subagent
// delegation.
package agent

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// ToolSpec describes one registered model tool and its capability boundary.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Capability  ToolCapability  `json:"-"`
}

// PrefixInput holds only deterministic, tenant-constant components placed at byte 0
// so KV-cache prefixes stay valid across every turn of a conversation.
type PrefixInput struct {
	SystemPrompt    string
	Tools           []ToolSpec
	WorkspaceSchema string
}

// CanonicalPrefix is the immutable byte-0 prefix plus its SHA-256 identity.
type CanonicalPrefix struct {
	PrefixText string
	PrefixHash string
	ToolOrder  []string
}

// BuildCanonicalPrefix deterministically formats SystemPrompt, sorted ToolSpecs,
// and WorkspaceSchema with zero timestamps or per-turn entropy.
func BuildCanonicalPrefix(in PrefixInput) CanonicalPrefix {
	tools := append([]ToolSpec(nil), in.Tools...)
	sort.Slice(tools, func(i, j int) bool {
		return tools[i].Name < tools[j].Name
	})

	var b strings.Builder
	b.WriteString("[SYSTEM]\n")
	b.WriteString(strings.TrimSpace(in.SystemPrompt))
	if schema := strings.TrimSpace(in.WorkspaceSchema); schema != "" {
		b.WriteString("\n\n[WORKSPACE_SCHEMA]\n")
		b.WriteString(schema)
	}
	toolNames := make([]string, 0, len(tools))
	if len(tools) > 0 {
		b.WriteString("\n\n[TOOLS]\n")
		for i, tool := range tools {
			toolNames = append(toolNames, tool.Name)
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(tool.Name)
			b.WriteString(": ")
			b.WriteString(strings.TrimSpace(tool.Description))
			if len(tool.Parameters) > 0 {
				var compact bytes.Buffer
				if json.Compact(&compact, tool.Parameters) == nil {
					b.WriteString(" schema=")
					b.Write(compact.Bytes())
				}
			}
		}
	}
	text := b.String()
	sum := sha256.Sum256([]byte(text))
	return CanonicalPrefix{
		PrefixText: text,
		PrefixHash: hex.EncodeToString(sum[:]),
		ToolOrder:  toolNames,
	}
}

// Message is one OpenAI/llama-server chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// JSONSchemaDef defines strict structured output constraints enforced by XGrammar.
type JSONSchemaDef struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

// JSONSchemaFormat selects server-side constrained decoding (XGrammar / llama-server).
type JSONSchemaFormat struct {
	Type       string        `json:"type"`
	JSONSchema JSONSchemaDef `json:"json_schema"`
}

// ChatRequest is sent to the local inference backend with byte-0 KV affinity.
type ChatRequest struct {
	Model           string            `json:"model"`
	Messages        []Message         `json:"messages"`
	CachePrompt     bool              `json:"cache_prompt"`
	IDSlot          int               `json:"id_slot"`
	ReasoningEffort string            `json:"reasoning_effort,omitempty"`
	MaxTokens       int               `json:"max_tokens,omitempty"`
	ResponseFormat  *JSONSchemaFormat `json:"response_format,omitempty"`
}

// BuildChatRequest constructs a prefix-cached request with immutable byte-0 system context.
func BuildChatRequest(model string, prefix CanonicalPrefix, slot int, effort string, history []Message, userTurn string, schema *JSONSchemaDef) ChatRequest {
	msgs := make([]Message, 0, 2+len(history))
	msgs = append(msgs, Message{
		Role:    "system",
		Content: prefix.PrefixText,
	})
	msgs = append(msgs, history...)
	msgs = append(msgs, Message{
		Role:    "user",
		Content: userTurn,
	})
	var rf *JSONSchemaFormat
	if schema != nil {
		copyDef := *schema
		copyDef.Strict = true
		rf = &JSONSchemaFormat{
			Type:       "json_schema",
			JSONSchema: copyDef,
		}
	}
	return ChatRequest{
		Model:           model,
		Messages:        msgs,
		CachePrompt:     true,
		IDSlot:          slot,
		ReasoningEffort: effort,
		ResponseFormat:  rf,
	}
}

type slotEntry struct {
	key  string
	slot int
}

// SlotRouter binds (orgID, conversationID, prefixHash) to a stable llama-server
// id_slot using bounded LRU eviction so follow-up turns reuse warm KV state.
type SlotRouter struct {
	mu       sync.Mutex
	maxSlots int
	nextSlot int
	lru      *list.List
	byKey    map[string]*list.Element
}

// NewSlotRouter creates a SlotRouter managing up to maxSlots KV cache slots.
func NewSlotRouter(maxSlots int) *SlotRouter {
	if maxSlots <= 0 {
		maxSlots = 8
	}
	return &SlotRouter{
		maxSlots: maxSlots,
		lru:      list.New(),
		byKey:    make(map[string]*list.Element, maxSlots),
	}
}

// SlotFor returns the persistent id_slot assigned to (orgID, conversationID, prefixHash).
func (r *SlotRouter) SlotFor(orgID, conversationID, prefixHash string) int {
	key := orgID + "|" + conversationID + "|" + prefixHash
	r.mu.Lock()
	defer r.mu.Unlock()
	if elem, ok := r.byKey[key]; ok {
		r.lru.MoveToFront(elem)
		return elem.Value.(*slotEntry).slot
	}
	var slot int
	if r.nextSlot < r.maxSlots {
		slot = r.nextSlot
		r.nextSlot++
	} else {
		oldest := r.lru.Back()
		evicted := oldest.Value.(*slotEntry)
		slot = evicted.slot
		delete(r.byKey, evicted.key)
		r.lru.Remove(oldest)
	}
	elem := r.lru.PushFront(&slotEntry{key: key, slot: slot})
	r.byKey[key] = elem
	return slot
}
