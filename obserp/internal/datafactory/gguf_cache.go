package datafactory

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func hasGGUFHeader(path string) bool {
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() <= 24 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var header [24]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return false
	}
	version := binary.LittleEndian.Uint32(header[4:8])
	return string(header[:4]) == "GGUF" && (version == 2 || version == 3) && binary.LittleEndian.Uint64(header[8:16]) > 0
}

// Loose GGUF files carry no role capabilities, so only advertise recognized
// local families, with a colocated, unambiguous projector for image/audio input.
func cachedGGUFs(ctx context.Context, home string) []LocalRoleBackend {
	var out []LocalRoleBackend
	for _, cache := range []struct{ source, root string }{
		{"huggingface_hub", huggingFaceHubDir(home)}, {"lmstudio", filepath.Join(home, ".lmstudio", "models")},
	} {
		_ = filepath.WalkDir(cache.root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != cache.root && (d.Name() == "blobs" || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			name := strings.ToLower(d.Name())
			if !strings.HasSuffix(name, ".gguf") || strings.Contains(name, "mmproj") || !completeGGUF(cache.root, path) {
				return nil
			}
			add := func(role, projector string) {
				out = append(out, LocalRoleBackend{Role: role, Backend: "llamacpp", Model: d.Name(), Path: path, Projector: projector, Source: cache.source})
			}
			// Some vendors use a generic model.gguf filename within a named repository.
			if name == "model.gguf" {
				parts, _ := filepath.Rel(cache.root, path)
				dirs := strings.Split(filepath.ToSlash(parts), "/")
				if cache.source == "lmstudio" && len(dirs) >= 3 {
					name = strings.ToLower(dirs[1])
				}
				if cache.source == "huggingface_hub" && len(dirs) >= 4 {
					items := strings.SplitN(dirs[0], "--", 3)
					if len(items) == 3 {
						name = strings.ToLower(items[2])
					}
				}
			}
			switch {
			case strings.Contains(name, "embedding"), strings.HasPrefix(name, "bge-"), strings.HasPrefix(name, "nomic-embed-"):
				add("embedding", "")
			case qwen3Chat.MatchString(name), strings.HasPrefix(name, "qwen2.5-") && !strings.Contains(name, "-vl-") && strings.Contains(name, "instruct"):
				add("chat", "")
			case strings.HasPrefix(name, "qwen3.5-"), strings.HasPrefix(name, "qwen3.8-"), strings.HasPrefix(name, "qwen2.5-vl-"), strings.HasPrefix(name, "gemma-4-"):
				add("chat", "")
				if p := ggufProjector(cache.root, filepath.Dir(path)); p != "" {
					add("ocr", p)
				}
			case strings.HasPrefix(name, "typhoon-ocr2-0.8b"):
				if p := ggufProjector(cache.root, filepath.Dir(path)); p != "" {
					add("ocr", p)
				}
			case strings.HasPrefix(name, "voxtral-mini-3b"):
				if p := ggufProjector(cache.root, filepath.Dir(path)); p != "" {
					add("asr", p)
				}
			}
			return nil
		})
	}
	return out
}

var qwen3Chat = regexp.MustCompile(`^qwen3-[0-9.]+b[-.]`)
var shardSuffix = regexp.MustCompile(`^(.*)-([0-9]{5})-of-([0-9]{5})[.]gguf$`)

func completeGGUF(root, path string) bool {
	parts := shardSuffix.FindStringSubmatch(filepath.Base(path))
	if parts == nil {
		return cacheGGUF(root, path)
	}
	count, _ := strconv.Atoi(parts[3])
	if parts[2] != "00001" || count < 1 || count > 1024 {
		return false
	}
	for i := 1; i <= count; i++ {
		name := fmt.Sprintf("%s-%05d-of-%05d.gguf", parts[1], i, count)
		if !cacheGGUF(root, filepath.Join(filepath.Dir(path), name)) {
			return false
		}
	}
	return true
}

func cacheGGUF(root, path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, resolved)
	return err == nil && filepath.IsLocal(rel) && hasGGUFHeader(resolved)
}

func ggufProjector(root, dir string) string {
	entries, _ := os.ReadDir(dir)
	var match string
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, "mmproj") && strings.HasSuffix(name, ".gguf") && cacheGGUF(root, filepath.Join(dir, e.Name())) {
			if match != "" {
				return ""
			}
			match = filepath.Join(dir, e.Name())
		}
	}
	return match
}
