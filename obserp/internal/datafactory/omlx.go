package datafactory

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const OMLXSeats = 8
const OMLXAlias = "obserp-chat"

// OMLXCommand starts from an empty home so the user's settings, other checkpoints,
// plugins and credentials cannot become part of the managed server.
func (s *Store) OMLXCommand(ctx context.Context, model LocalRoleBackend, port, app, home, key string) (*exec.Cmd, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !filepath.IsAbs(app) || filepath.Base(app) != "oMLX.app" || key == "" {
		return nil, errors.New("oMLX requires a signed app on Apple Silicon")
	}
	dir, err := s.chatCheckpoint(ctx, model, port)
	if err != nil {
		return nil, err
	}
	cli := filepath.Join(app, "Contents/MacOS/omlx-cli")
	real, err := filepath.EvalSymlinks(cli)
	if err != nil || real != cli {
		return nil, errors.New("oMLX CLI missing or redirected")
	}
	verify, err := phiguard.Command(ctx, s.Root, "/usr/bin/codesign", "--verify", "--deep", "--strict", "-R", `=anchor apple generic and identifier "app.omlx" and certificate leaf[subject.OU] = "PSK5Q5T46L" and info[CFBundleShortVersionString] = "0.8.5"`, app)
	if err != nil {
		return nil, err
	}
	verify.Env = sanitizedMLXEnv(home)
	if verify.Run() != nil {
		return nil, errors.New("oMLX signature or version rejected")
	}
	models := filepath.Join(home, "models")
	if err := phiguard.SymlinkInNewDir(home, "models", dir, OMLXAlias); err != nil {
		return nil, err
	}
	cmd, err := phiguard.Command(ctx, s.Root, cli, "serve", "--base-path", home, "--model-dir", models, "--host", "127.0.0.1", "--port", port, "--headless", "--no-cache", "--no-hf-cache", "--memory-guard", "safe", "--log-level", "error", "--max-concurrent-requests", strconv.Itoa(OMLXSeats))
	if err != nil {
		return nil, err
	}
	cmd.Dir = home
	cmd.Env = append(sanitizedMLXEnv(home), "OMLX_API_KEY="+key, "TMPDIR="+home, "PYTHONNOUSERSITE=1", "HF_HUB_DISABLE_TELEMETRY=1")
	if _, err := phiguard.Pipe(cmd); err != nil {
		return nil, err
	}
	return cmd, nil
}
