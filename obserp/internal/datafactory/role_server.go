package datafactory

import (
	"context"
	_ "embed"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// mlxServerScript serves chat, OCR and image chat from one resident copy of each checkpoint.
//
//go:embed mlx_server.py
var mlxServerScript string

//go:embed omnivoice.py
var omniVoiceScript string

// The demo and installed app can share model files, but each profile must
// approve the exact checkpoint and interpreter before a worker can be started.
func (s *Store) omniVoiceModel() (string, error) {
	dirs, err := readPrivatePolicyLines(s, s.TrustedMLXModelsFile())
	if err != nil {
		return "", err
	}
	for _, name := range []string{"mlx-community--OmniVoice-bf16", "mlx-community--OmniVoice-8bit", "k2-fsa--OmniVoice"} {
		for _, dir := range dirs {
			if filepath.Base(dir) == name {
				if path, err := s.validateTrustedMLXModelDir(dir); err == nil {
					return path, nil
				}
			}
		}
	}
	return "", os.ErrNotExist
}

func (s *Store) OmniVoiceCommand(ctx context.Context) (*exec.Cmd, error) {
	if err := bundle.CheckLocalModels(); err != nil {
		return nil, err
	}
	dir, err := s.omniVoiceModel()
	if err != nil {
		return nil, err
	}
	if err := s.checkMemoryReleasingIdle(ctx, dir); err != nil {
		return nil, err
	}
	rt, err := s.resolveTrustedMLXRuntime(ctx)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cmd, err := phiguard.Command(ctx, s.Root, rt.RealExecutable, "-I", "-S", "-c", omniVoiceScript, rt.SitePackages, dir)
	if err != nil {
		return nil, err
	}
	cmd.Dir = s.Root
	cmd.Env = append(sanitizedMLXEnv(home), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1")
	return cmd, nil
}

func (s *Store) chatCheckpoint(ctx context.Context, model LocalRoleBackend, port string) (string, error) {
	if err := bundle.CheckLocalModels(); err != nil {
		return "", err
	}
	if _, err := net.LookupPort("tcp", port); err != nil {
		return "", err
	}
	dir, err := s.validateTrustedMLXModelDir(model.Path)
	if err != nil {
		return "", err
	}
	if err := s.checkMemoryReleasingIdle(ctx, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// MLXChatServerCommand rechecks machine trust at launch, including when restarting a crashed process.
func (s *Store) MLXChatServerCommand(ctx context.Context, model LocalRoleBackend, port string, plan []LocalRoleBackend) (*exec.Cmd, error) {
	dir, err := s.chatCheckpoint(ctx, model, port)
	if err != nil {
		return nil, err
	}
	rt, err := s.resolveTrustedMLXRuntime(ctx)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	checkpoints := map[string]string{model.Model: dir}
	for _, m := range plan {
		// OCR and image chat run on this server too, so a separate vision checkpoint is an alias.
		// An OCR parser runs in its own worker (mlx_ocr.py) instead.
		if (m.Role == "chat" || m.Role == "vision" || m.Role == "ocr" && !IsMLXOCRParser(m.Path)) && m.Backend == "mlx" && checkpoints[m.Model] == "" {
			if approved, e := s.validateTrustedMLXModelDir(m.Path); e == nil {
				checkpoints[m.Model] = approved
			}
		}
	}
	aliases, err := json.Marshal(checkpoints)
	if err != nil {
		return nil, err
	}
	cmd, err := phiguard.Command(ctx, s.Root, rt.RealExecutable, "-I", "-S", "-c", mlxServerScript, rt.SitePackages, dir, model.Model, port, string(aliases))
	if err != nil {
		return nil, err
	}
	// Renew the weights' Metal residency each second: macOS drops it while the GPU idles, a busy Mac then
	// compresses the 35B and the next answer waits on it (AU4 H3: kb 19-33 s, 2-4 s with this). The server
	// stops on the chat idle timeout, which releases the memory.
	cmd.Dir, cmd.Env = s.Root, append(sanitizedMLXEnv(home), "MLX_METAL_RESIDENCY_REFRESH_INTERVAL_MS=1000")
	// Request lines and load errors go to the daemon log; at the default INFO level the server
	// never logs prompts or answers (bodies are debug-only).
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	// The command retains this writer until Wait or process exit.
	if _, err := phiguard.Pipe(cmd); err != nil {
		return nil, err
	}
	return cmd, nil
}
