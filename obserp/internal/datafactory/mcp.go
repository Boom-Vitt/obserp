package datafactory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

var mcpTools = []mcpToolSpec{
	{
		Name:        "factory_log",
		Description: "Save a user prompt and your final result into the data factory. Call once after answering, if this agent is not already collected from disk.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"source", "prompt", "response"},
			"properties": map[string]any{
				"source":   map[string]any{"type": "string", "description": "agent name, e.g. grok, cowork, chatgpt"},
				"prompt":   map[string]any{"type": "string"},
				"response": map[string]any{"type": "string"},
				"model":    map[string]any{"type": "string"},
			},
		},
	},
	{
		Name:        "factory_search",
		Description: "Search every past AI conversation in the data factory for a phrase.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string"},
				"limit": map[string]any{"type": "integer", "default": 20},
			},
		},
	},
	{
		Name:        "factory_show",
		Description: "Show the local data factory totals per agent and latest sessions.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	},
	{
		Name:        "factory_graph_search",
		Description: "Retrieve a strictly token-budgeted Graph-Vector context pack across all indexed workspace files, sessions, and task checkpoints.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":         map[string]any{"type": "string"},
				"budget_tokens": map[string]any{"type": "integer", "default": 2048},
				"hops":          map[string]any{"type": "integer", "default": 2},
			},
		},
	},
	{
		Name:        "factory_tasks",
		Description: "List checkpointed long-term Local AI tasks or inspect a specific task's working memory and step progress.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "optional task ID to inspect in full detail"},
			},
		},
	},
}

// ServeMCP serves newline-delimited JSON-RPC 2.0 MCP requests on in/out.
func (s *Store) ServeMCP(in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	send := func(v any) error { // every reply is screened whole before it leaves (D3i)
		enc := json.NewEncoder(phiguard.Writer(out)) // fresh per reply: an Encoder keeps its first write error (r8)
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
	allowed := false // set by initialize; tools stay refused until an allowlisted client initializes

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var req struct {
					JSONRPC string         `json:"jsonrpc"`
					ID      any            `json:"id"`
					Method  string         `json:"method"`
					Params  map[string]any `json:"params"`
				}
				if jsonErr := json.Unmarshal([]byte(trimmed), &req); jsonErr == nil && req.ID != nil {
					reply := map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
					}
					result, code, callErr := s.handleMCPRequest(req.Method, req.Params, &allowed)
					if callErr != nil {
						reply["error"] = map[string]any{
							"code":    code,
							"message": callErr.Error(),
						}
					} else {
						reply["result"] = result
					}
					writeErr := send(reply)
					refusal := map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32001, "message": phiguard.NoticeTH}}
					if errors.Is(writeErr, phiguard.ErrBlocked) {
						writeErr = send(refusal)
					}
					if errors.Is(writeErr, phiguard.ErrBlocked) { // the id itself carries patient data
						refusal["id"] = nil
						writeErr = send(refusal)
					}
					if writeErr != nil {
						return writeErr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *Store) handleMCPRequest(method string, params map[string]any, allowed *bool) (any, int, error) {
	if method == "initialize" {
		info, _ := params["clientInfo"].(map[string]any)
		name, _ := info["name"].(string)
		if *allowed = s.mcpClientAllowed(name); !*allowed {
			return nil, -32000, fmt.Errorf("client %q is not on the Data Factory MCP allowlist (%s)", name, filepath.Base(s.MCPClientsFile()))
		}
	} else if !*allowed && method != "ping" {
		return nil, -32000, errors.New("Data Factory MCP: initialize as an allowlisted client first")
	}
	switch method {
	case "initialize":
		proto, _ := params["protocolVersion"].(string)
		if proto == "" {
			proto = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "data-factory", "version": "0.1.0"},
		}, 0, nil
	case "ping":
		return map[string]any{}, 0, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, 0, nil
	case "tools/call":
		name, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		var text string
		switch name {
		case "factory_log":
			src, _ := args["source"].(string)
			prompt, _ := args["prompt"].(string)
			resp, _ := args["response"].(string)
			model, _ := args["model"].(string)
			if strings.TrimSpace(src) == "" || prompt == "" || resp == "" {
				return nil, -32602, errors.New("source, prompt, and response are required")
			}
			outPath, err := s.Log(src, prompt, resp, model)
			if err != nil {
				return nil, -32602, err
			}
			text = "saved to " + outPath
		case "factory_search":
			q, _ := args["query"].(string)
			if strings.TrimSpace(q) == "" {
				return nil, -32602, errors.New("query is required")
			}
			limit := 20
			if f, ok := args["limit"].(float64); ok && int(f) > 0 {
				limit = int(f)
			}
			hits, err := s.Search(context.Background(), q, "", limit)
			if err != nil {
				return nil, -32602, err
			}
			if len(hits) == 0 {
				text = "no matches"
			} else {
				var lines []string
				for _, h := range hits {
					lines = append(lines, fmt.Sprintf("[%s %s | %s] %s: %s", h.Source, h.Session, h.TS, h.Role, h.Snippet))
				}
				text = strings.Join(lines, "\n")
			}
		case "factory_show":
			ov, err := s.Overview(context.Background(), "")
			if err != nil {
				return nil, -32602, err
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "data-factory store: %s (%d sessions, %d messages, %d training pairs)\n",
				ov.StoreDir, ov.Sessions, ov.Messages, ov.Pairs)
			for _, ag := range ov.Agents {
				fmt.Fprintf(&sb, "- %s: %d sessions, %d messages\n", ag.Label, ag.Sessions, ag.Messages)
			}
			text = strings.TrimSpace(sb.String())
		case "factory_graph_search":
			q, _ := args["query"].(string)
			if strings.TrimSpace(q) == "" {
				return nil, -32602, errors.New("query is required")
			}
			budget := 2048
			if f, ok := args["budget_tokens"].(float64); ok && int(f) > 0 {
				budget = int(f)
			}
			hops := 2
			if f, ok := args["hops"].(float64); ok && int(f) >= 0 {
				hops = int(f)
			}
			pack, err := s.BuildContextPack(context.Background(), q, ContextPackOptions{
				BudgetTokens: budget,
				MaxHops:      hops,
			})
			if err != nil {
				return nil, -32602, err
			}
			if pack.FormattedPrompt == "" {
				text = "no graph-vector matches yet (run `obserp-cli data-factory pipeline` first)"
			} else {
				text = pack.FormattedPrompt
			}
		case "factory_tasks":
			taskID, _ := args["task_id"].(string)
			taskID = strings.TrimSpace(taskID)
			if taskID != "" {
				tk, found, err := s.GetLongTermTask(context.Background(), taskID)
				if err != nil {
					return nil, -32602, err
				}
				if !found {
					return nil, -32602, fmt.Errorf("task %s not found", taskID)
				}
				var sb strings.Builder
				fmt.Fprintf(&sb, "Task %s (%s): %s\nStatus: %s | Step %d/%d | Budget: %d tok\n",
					tk.ID, tk.Locale, tk.Title, tk.Status, tk.CurrentStep, tk.TotalSteps, tk.ContextBudgetTokens)
				if tk.WorkingMemory != "" {
					fmt.Fprintf(&sb, "Working memory:\n%s\n", tk.WorkingMemory)
				}
				for _, st := range tk.Steps {
					fmt.Fprintf(&sb, "- [%s] %d. %s (%d tok)\n", st.Status, st.StepIndex+1, st.Title, st.ContextTokensUsed)
				}
				if tk.FinalOutput != "" {
					fmt.Fprintf(&sb, "\nFinal Output:\n%s\n", tk.FinalOutput)
				}
				text = strings.TrimSpace(sb.String())
			} else {
				tasks, err := s.ListLongTermTasks(context.Background(), 20)
				if err != nil {
					return nil, -32602, err
				}
				if len(tasks) == 0 {
					text = "no long-term tasks recorded yet"
				} else {
					var sb strings.Builder
					for _, tk := range tasks {
						fmt.Fprintf(&sb, "- %s [%s] %s (%d/%d steps, %d tok budget)\n",
							tk.ID, tk.Status, tk.Title, tk.CurrentStep, tk.TotalSteps, tk.ContextBudgetTokens)
					}
					text = strings.TrimSpace(sb.String())
				}
			}
		default:
			return nil, -32601, fmt.Errorf("unknown tool %s", name)
		}
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}, 0, nil
	default:
		return nil, -32601, fmt.Errorf("unknown method %s", method)
	}
}

// mcpClientAllowed reports whether name is a line of the private mcp_clients.txt; a missing or unsafe file allows no one.
func (s *Store) mcpClientAllowed(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || validatePrivatePolicyFile(s, s.MCPClientsFile()) != nil {
		return false
	}
	raw, err := os.ReadFile(s.MCPClientsFile())
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == name {
			return true
		}
	}
	return false
}

func findToolBinary(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	var candidates []string
	candidates = append(candidates,
		filepath.Join("/opt/homebrew/bin", name),
		filepath.Join("/usr/local/bin", name),
	)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", name),
			filepath.Join(home, ".npm-global", "bin", name),
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// ResolveCLIBinary finds obserp-cli next to the running executable or on standard macOS paths.
func ResolveCLIBinary(explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		for _, candidate := range []string{
			filepath.Join(dir, "obserp-cli"),
			filepath.Join(dir, "..", "Resources", "obserp-cli"),
			// obserpd runs from obserp.app/Contents/Resources/bundle; the CLI ships in Contents/MacOS.
			filepath.Join(dir, "..", "..", "MacOS", "obserp-cli"),
		} {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return filepath.Clean(candidate)
			}
		}
	}
	if p := findToolBinary("obserp-cli"); p != "" {
		return p
	}
	return "obserp-cli"
}

func claudeDesktopConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		appData := strings.TrimSpace(os.Getenv("APPDATA"))
		if appData == "" {
			appData = home
		}
		return filepath.Join(appData, "Claude", "claude_desktop_config.json")
	default:
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}

func isClaudeDesktopConfigured(cfgPath string) bool {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok {
		return false
	}
	_, exists := servers["data-factory"]
	return exists
}

func isCLIClientConfigured(key string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	switch key {
	case "claude-code":
		return hasJSONMCPServer(filepath.Join(home, ".claude.json"), "data-factory")
	case "gemini":
		return hasJSONMCPServer(filepath.Join(home, ".gemini", "settings.json"), "data-factory")
	case "codex":
		raw, readErr := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
		if readErr != nil {
			return false
		}
		text := string(raw)
		return strings.Contains(text, "[mcp_servers.data-factory]") ||
			strings.Contains(text, `[mcp_servers."data-factory"]`) ||
			strings.Contains(text, "[mcp_servers.'data-factory']")
	default:
		return false
	}
}

func hasJSONMCPServer(cfgPath, serverName string) bool {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok {
		return false
	}
	_, exists := servers[serverName]
	return exists
}

// DetectMCPClients inspects Claude Code, Codex, Gemini CLI, and Claude Desktop.
func (s *Store) DetectMCPClients(_ string) []MCPClientStatus {
	type cliSpec struct {
		key, name, bin string
	}
	specs := []cliSpec{
		{key: "claude-code", name: "Claude Code", bin: "claude"},
		{key: "codex", name: "Codex", bin: "codex"},
		{key: "gemini", name: "Gemini CLI", bin: "gemini"},
	}
	out := make([]MCPClientStatus, 0, len(specs)+1)
	for _, sp := range specs {
		p := findToolBinary(sp.bin)
		out = append(out, MCPClientStatus{
			Key:        sp.key,
			Name:       sp.name,
			Installed:  p != "",
			Configured: p != "" && isCLIClientConfigured(sp.key),
			Detail:     p,
		})
	}
	cfgPath := claudeDesktopConfigPath()
	deskDirExists := false
	if cfgPath != "" {
		if info, err := os.Stat(filepath.Dir(cfgPath)); err == nil && info.IsDir() {
			deskDirExists = true
		}
	}
	out = append(out, MCPClientStatus{
		Key:        "claude-desktop",
		Name:       "Claude desktop",
		Installed:  deskDirExists,
		Configured: deskDirExists && isClaudeDesktopConfigured(cfgPath),
		Detail:     cfgPath,
	})
	return out
}

func matchesWantedClient(only []string, key, name string) bool {
	if len(only) == 0 {
		return true
	}
	lk, ln := strings.ToLower(key), strings.ToLower(name)
	for _, raw := range only {
		q := strings.ToLower(strings.TrimSpace(raw))
		if q != "" && (strings.Contains(lk, q) || strings.Contains(ln, q)) {
			return true
		}
	}
	return false
}

// InstallMCP connects the native obserp-cli data-factory MCP server to detected AI clients.
func (s *Store) InstallMCP(only []string, cliBinary string) []MCPInstallResult {
	cli := ResolveCLIBinary(cliBinary)
	const tag = "data-factory"

	type cliInstallSpec struct {
		key    string
		name   string
		exe    string
		remove []string
		add    []string
	}
	clis := []cliInstallSpec{
		{
			key:    "claude-code",
			name:   "Claude Code",
			exe:    "claude",
			remove: []string{"mcp", "remove", tag, "-s", "user"},
			add:    []string{"mcp", "add", "--scope", "user", tag, "--", cli, "data-factory", "mcp"},
		},
		{
			key:    "codex",
			name:   "Codex",
			exe:    "codex",
			remove: []string{"mcp", "remove", tag},
			add:    []string{"mcp", "add", tag, "--", cli, "data-factory", "mcp"},
		},
		{
			key:    "gemini",
			name:   "Gemini CLI",
			exe:    "gemini",
			remove: []string{"mcp", "remove", "-s", "user", tag},
			add:    []string{"mcp", "add", "-s", "user", tag, cli, "data-factory", "mcp"},
		},
	}

	var results []MCPInstallResult
	for _, spec := range clis {
		if !matchesWantedClient(only, spec.key, spec.name) {
			continue
		}
		binPath := findToolBinary(spec.exe)
		if binPath == "" {
			results = append(results, MCPInstallResult{
				Key:       spec.key,
				Name:      spec.name,
				Installed: false,
				Connected: false,
				Message:   "not installed, skipped",
			})
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var out []byte
		if rm, rmErr := phiguard.Command(ctx, "", binPath, spec.remove...); rmErr == nil {
			_ = rm.Run()
		}
		cmd, err := phiguard.Command(ctx, "", binPath, spec.add...)
		if err == nil {
			out, err = cmd.CombinedOutput()
		}
		cancel()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			lines := strings.Split(msg, "\n")
			results = append(results, MCPInstallResult{
				Key:       spec.key,
				Name:      spec.name,
				Installed: true,
				Connected: false,
				Message:   "failed: " + lines[len(lines)-1],
			})
			continue
		}
		results = append(results, MCPInstallResult{
			Key:       spec.key,
			Name:      spec.name,
			Installed: true,
			Connected: true,
			Message:   "connected. Start a new session to use it.",
		})
	}

	if matchesWantedClient(only, "claude-desktop", "Claude desktop") {
		cfgPath := claudeDesktopConfigPath()
		info, err := os.Stat(filepath.Dir(cfgPath))
		if err != nil || !info.IsDir() {
			results = append(results, MCPInstallResult{
				Key:       "claude-desktop",
				Name:      "Claude desktop",
				Installed: false,
				Connected: false,
				Message:   "not installed, skipped",
			})
			return results
		}
		data := make(map[string]any)
		raw, readErr := os.ReadFile(cfgPath)
		if readErr == nil {
			if jsonErr := json.Unmarshal(raw, &data); jsonErr != nil {
				results = append(results, MCPInstallResult{
					Key:       "claude-desktop",
					Name:      "Claude desktop",
					Installed: true,
					Connected: false,
					Message:   fmt.Sprintf("skipped, config left untouched: %v", jsonErr),
				})
				return results
			}
			_ = phiguard.WriteFile(filepath.Dir(cfgPath), filepath.Base(cfgPath)+".bak", raw, 0o600)
		} else if !errors.Is(readErr, os.ErrNotExist) {
			results = append(results, MCPInstallResult{
				Key:       "claude-desktop",
				Name:      "Claude desktop",
				Installed: true,
				Connected: false,
				Message:   fmt.Sprintf("skipped, config left untouched: %v", readErr),
			})
			return results
		}

		servers, ok := data["mcpServers"].(map[string]any)
		if !ok || servers == nil {
			if data["mcpServers"] != nil {
				results = append(results, MCPInstallResult{
					Key:       "claude-desktop",
					Name:      "Claude desktop",
					Installed: true,
					Connected: false,
					Message:   "skipped, config left untouched: mcpServers is not an object",
				})
				return results
			}
			servers = make(map[string]any)
		}
		servers[tag] = map[string]any{
			"command": cli,
			"args":    []string{"data-factory", "mcp"},
		}
		data["mcpServers"] = servers
		encoded, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			results = append(results, MCPInstallResult{
				Key:       "claude-desktop",
				Name:      "Claude desktop",
				Installed: true,
				Connected: false,
				Message:   fmt.Sprintf("skipped, config left untouched: %v", err),
			})
			return results
		}
		encoded = append(encoded, '\n')
		if err := phiguard.WriteFile(filepath.Dir(cfgPath), filepath.Base(cfgPath), encoded, 0o600); err != nil {
			results = append(results, MCPInstallResult{
				Key:       "claude-desktop",
				Name:      "Claude desktop",
				Installed: true,
				Connected: false,
				Message:   fmt.Sprintf("failed writing config: %v", err),
			})
			return results
		}
		results = append(results, MCPInstallResult{
			Key:       "claude-desktop",
			Name:      "Claude desktop",
			Installed: true,
			Connected: true,
			Message:   "connected. Quit and reopen the app to load it. (previous config saved as claude_desktop_config.json.bak)",
		})
	}

	return results
}

// RevealInFinder opens the store directory or reveals an exported training JSONL file in macOS Finder.
func (s *Store) RevealInFinder(target string) (string, error) {
	var path string
	var isDir bool
	switch target {
	case "store":
		path = s.Root
		isDir = true
	case "train":
		path = s.TrainFile()
	case "train_briefs":
		path = s.TrainBriefsFile()
	default:
		return "", errors.New("invalid reveal target; expected store, train, or train_briefs")
	}
	if runtime.GOOS != "darwin" {
		return path, errors.New("reveal in Finder is only supported on macOS")
	}
	if _, err := os.Stat(path); err != nil {
		return path, err
	}
	args := []string{"-R", path}
	if isDir {
		args = []string{path}
	}
	cmd, err := phiguard.Command(context.Background(), s.Root, "/usr/bin/open", args...)
	if err != nil {
		return path, err
	}
	if err := cmd.Run(); err != nil {
		return path, err
	}
	return path, nil
}
