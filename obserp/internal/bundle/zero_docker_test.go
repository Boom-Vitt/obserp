package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "obserp", "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	return root
}

// TestZeroDockerPolicy keeps container build and Compose files out of the
// repository. obserp ships native binaries; servers deploy with the systemd,
// launchd and Patroni manifests in deploy/enterprise-native.
func TestZeroDockerPolicy(t *testing.T) {
	root := repositoryRoot(t)
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed mid-walk by a concurrent build
		}
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && isDockerArtifact(d.Name()) && !gitIgnored(root, path) {
			rel, _ := filepath.Rel(root, path)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("zero-Docker policy: remove %s and deploy natively (deploy/enterprise-native)", strings.Join(found, ", "))
	}
}

func TestZeroDockerPolicyPatterns(t *testing.T) {
	for name, want := range map[string]bool{
		"Dockerfile": true, "Dockerfile.gpu": true, "api.Dockerfile": true, "Containerfile": true,
		"compose.yaml": true, "compose.override.yml": true, "docker-compose.yml": true, "Docker-Compose.prod.YAML": true,
		"docker.md": false, "compose.json": false, "patroni.yml": false, "otel-victoriametrics.yml": false, "zero_docker_test.go": false,
	} {
		if got := isDockerArtifact(name); got != want {
			t.Errorf("isDockerArtifact(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestZeroDockerInCI keeps containers out of CI: no workflow, action or script
// under .github may run a container runtime, a container job, service or
// action, or the Supabase CLI's container stack. CI's test database is native
// (.github/scripts/pg-stack.sh).
func TestZeroDockerInCI(t *testing.T) {
	root := repositoryRoot(t)
	var found []string
	err := filepath.WalkDir(filepath.Join(root, ".github"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		yaml := strings.HasSuffix(rel, ".yml") || strings.HasSuffix(rel, ".yaml")
		for i, line := range strings.Split(string(data), "\n") {
			if startsContainers(line, yaml) {
				found = append(found, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(line)))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("zero-Docker policy: CI runs natively, but these lines start containers or the Supabase CLI stack:\n%s", strings.Join(found, "\n"))
	}
}

var (
	containerTool = regexp.MustCompile(`(?:^|[^\w-])(?:docker|podman|nerdctl|colima|limactl|buildah|finch)\b(://)?`)
	supabaseStack = regexp.MustCompile(`\bsupabase\s+(?:start|stop|status|db\s|test\s+db)|["']supabase["']\s*,\s*\[?\s*["'](?:start|stop|status|db|test)["']|supabase/setup-cli`)
	containerYAML = regexp.MustCompile(`^\s*(?:-\s+)?(?:container|services):|^\s*using:\s*["']?docker|uses:\s*["']?docker://`)
	commentPrefix = []string{"#", "//", "/*", "*", "--"}
)

// startsContainers reports a line that runs a container runtime or the
// Supabase CLI stack. Comment lines run nothing. A docker:// image reference
// outside a YAML `uses:` (the action policy's pin check) is not a call.
func startsContainers(line string, yaml bool) bool {
	trimmed := strings.TrimSpace(line)
	for _, prefix := range commentPrefix {
		if strings.HasPrefix(trimmed, prefix) {
			return false
		}
	}
	if yaml && containerYAML.MatchString(line) {
		return true
	}
	for _, match := range containerTool.FindAllStringSubmatch(line, -1) {
		if match[1] == "" {
			return true
		}
	}
	return supabaseStack.MatchString(line)
}

func TestZeroDockerInCIPatterns(t *testing.T) {
	for _, c := range []struct {
		line string
		yaml bool
		want bool
	}{
		{`          docker exec "$db_container" psql -X -U postgres -f /tmp/x.sql`, true, true},
		{`          docker compose up -d`, true, true},
		{`const container = execFileSync("docker", ["ps"], { encoding: "utf8" })`, false, true},
		{`  const child = spawn('podman', args)`, false, true},
		{`colima start --memory 4`, false, true},
		{`/usr/local/bin/docker run --rm alpine`, false, true},
		{`      - uses: docker://alpine@sha256:0123`, true, true},
		{`    container: node:22`, true, true},
		{`    services:`, true, true},
		{`  using: docker`, true, true},
		{`          supabase start --workdir .local-stack`, true, true},
		{`        run: supabase test db --workdir .local-stack "$PWD/db/tests/a.sql"`, true, true},
		{`          supabase db reset --local --no-seed`, true, true},
		{`run("pnpm", ["exec", "supabase", "status", "-o", "env"])`, false, true},
		{`      - uses: supabase/setup-cli@1dedf2c611547ede7232d26866dd3c56ab903bbb # v1.7.3`, true, true},
		{`                   ref.match?(%r{\Adocker://[^\s@]+@sha256:[0-9a-fA-F]{64}\z})`, false, false},
		{`    def test_external_reusable_workflow_and_docker_digest(self):`, false, false},
		{`          # docker exec stays out of CI`, true, false},
		{`-- Supabase lets postgres create and drop pgvector`, false, false},
		{`        run: sh .github/scripts/supabase-stack.sh start`, true, false},
		{`        run: sh .github/scripts/pgtap.sh "$PWD/db/tests/workspace_oidc.sql"`, true, false},
		{`  assert.doesNotMatch(body, /setup-cli|prune|pkill/)`, false, false},
		{`test('the ERP UI sweep runs without unused Docker stacks', () => {`, false, false},
		{`const options = { container: true, services: [] }`, false, false},
		{`const container = ".local-stack/bin/psql"`, false, false},
	} {
		if got := startsContainers(c.line, c.yaml); got != c.want {
			t.Errorf("startsContainers(%q, yaml=%v) = %v, want %v", c.line, c.yaml, got, c.want)
		}
	}
}

// isDockerArtifact matches, ignoring case, Dockerfile*, *.dockerfile,
// Containerfile* and docker-compose* or compose* YAML files.
func isDockerArtifact(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "dockerfile") || strings.HasSuffix(n, ".dockerfile") || strings.HasPrefix(n, "containerfile") {
		return true
	}
	ext := filepath.Ext(n)
	return (ext == ".yml" || ext == ".yaml") && (strings.HasPrefix(n, "docker-compose") || strings.HasPrefix(n, "compose"))
}

// gitIgnored reports files git ignores, such as scratch exports and build
// output. Tracked files are never ignored, and without git it reports false,
// so the policy fails closed.
func gitIgnored(root, path string) bool {
	return exec.Command("git", "-C", root, "check-ignore", "-q", path).Run() == nil
}
