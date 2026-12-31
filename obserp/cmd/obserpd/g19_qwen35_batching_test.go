package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestG19Qwen35Batching(t *testing.T) {
	if aiSeatLimit[aiSeatText] != 12 || aiSeatLimit[aiSeatImage] != 1 || aiSeatLimit[aiSeatASR] != 1 || aiQueueCap != 32 {
		t.Errorf("seat limits %v, queue capacity %d", aiSeatLimit, aiQueueCap)
	}
	if got := (daemonEnv{}).promptBudgetTokens(datafactory.DefaultMLXChat); got != 32000 || defaultMLXContextTokens < 65536 {
		t.Errorf("default prompt budget %d, context %d", got, defaultMLXContextTokens)
	}
}

func TestG19TextQueueCapacity(t *testing.T) {
	var q aiQueue
	for range 12 {
		queueTurn(t, &q, aiSeatText).waitSeated(t)
	}
	for i := range 20 {
		queueTurn(t, &q, aiSeatText).position(t, i+1)
	}
	queueTurn(t, &q, aiSeatText).refused(t)
}

func TestG19Qwen35ChatCatalog(t *testing.T) {
	const repo = "mlx-community/Qwen3.5-4B-MLX-4bit"
	if datafactory.DefaultMLXChat != repo {
		t.Errorf("default MLX chat = %q, want %q", datafactory.DefaultMLXChat, repo)
	}
	var chats []string
	for _, m := range datafactory.AppleSiliconMLXCatalog {
		if m.Role == "chat" {
			chats = append(chats, m.Repo)
		}
		if m.Repo == repo && (!m.Vision || m.EstSizeGB != 2.9 || m.MinRAMGB != 8) {
			t.Errorf("wrong 4B catalog metadata: %+v", m)
		}
	}
	if !slices.Equal(chats, []string{repo, "lmstudio-community/Qwen3.5-9B-MLX-4bit", "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit"}) {
		t.Errorf("MLX chat priority = %v", chats)
	}
	var spec hfCatalogModel
	for _, m := range curatedHFCatalog {
		if strings.Contains(m.HFRepo, "Qwen3.8-27B") {
			t.Errorf("retired registry entry %q", m.HFRepo)
		}
		if m.HFRepo == repo {
			spec = m
		}
	}
	if spec.Revision != "32f3e8ecf65426fc3306969496342d504bfa13f3" || spec.Provider != "mlx" || spec.Role != "chat" ||
		!spec.Recommended || spec.EstSizeGB != 2.9 || spec.MinRAMGB != 8 || spec.License != "Apache-2.0" ||
		!slices.Equal(spec.Platforms, []string{"darwin/arm64"}) {
		t.Errorf("wrong 4B registry entry: %+v", spec)
	}
}
