package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// openAIChat is the part of a /v1/chat/completions request that test servers read.
type openAIChat struct {
	Model          string           `json:"model"`
	Stream         bool             `json:"stream"`
	Messages       []map[string]any `json:"messages"`
	ResponseFormat map[string]any   `json:"response_format"`
	Tools          []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func readOpenAIChat(r *http.Request) openAIChat {
	var c openAIChat
	_ = json.NewDecoder(r.Body).Decode(&c)
	return c
}

// text returns message i's text, joining the text parts of multimodal content, or "".
func (c openAIChat) text(i int) string {
	if i < 0 || i >= len(c.Messages) {
		return ""
	}
	switch content := c.Messages[i]["content"].(type) {
	case string:
		return content
	case []any:
		var b strings.Builder
		for _, part := range content {
			if p, ok := part.(map[string]any); ok && p["type"] == "text" {
				s, _ := p["text"].(string)
				b.WriteString(s)
			}
		}
		return b.String()
	}
	return ""
}

// writeOpenAIReply answers a chat request with content, as server-sent events when it streams.
func writeOpenAIReply(w http.ResponseWriter, stream bool, content string) {
	raw, _ := json.Marshal(content)
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\ndata: [DONE]\n\n", raw)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s}}]}`, raw)
}

// writeOpenAIModels lists served model ids the way /v1/models does.
func writeOpenAIModels(w http.ResponseWriter, ids ...string) {
	data := make([]map[string]string, len(ids))
	for i, id := range ids {
		data[i] = map[string]string{"id": id}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// writeOpenAIEmbeddings answers /v1/embeddings with one vector per input.
func writeOpenAIEmbeddings(w http.ResponseWriter, vecs [][]float32) {
	data := make([]map[string]any, len(vecs))
	for i, v := range vecs {
		data[i] = map[string]any{"index": i, "embedding": v}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}
