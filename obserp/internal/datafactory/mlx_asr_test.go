package datafactory

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Exercise the real trust checks, sandbox and Python protocol with tiny stand-ins for Metal and weights.
func TestASRResidentJailedWorker(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS speech sandbox")
	}
	base := findCleanBasePythonForTest(t)
	if base == "" {
		t.Skip("no trusted Python for ASR fixture")
	}
	root := makePrivateTestDir(t)
	s := NewStore(root)
	defer s.Close()
	venv := filepath.Join(root, "venv")
	if out, err := exec.Command(base, "-m", "venv", "--without-pip", venv).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	py := filepath.Join(venv, "bin", "python3")
	out, err := exec.Command(py, "-I", "-c", "import site; print(site.getsitepackages()[0])").Output()
	if err != nil {
		t.Fatal(err)
	}
	site := strings.TrimSpace(string(out))
	writeFakeMLXModule(t, site, "0.32.2", false, false, false, false, "")
	for name, body := range map[string]string{
		"mlx/core.py": `from types import SimpleNamespace
metal = SimpleNamespace(is_available=lambda: True)
float32 = "fp32"
array = lambda a: a
`,
		"numpy.py": `float32 = float
class Samples:
    def astype(self, dtype): return 1
def frombuffer(buf, dtype, offset):
    assert offset == 44 and buf[36:40] == b"data"
    return Samples()
`,
		"mlx_audio/stt.py": `import os
from types import SimpleNamespace
class Speech:
    preprocessor_config = SimpleNamespace(normalize_valid_frames=False)
    def generate(self, audio, language, **kw):
        if language == "denied":
            for directory in ("erp", "erp.secrets"):
                try:
                    open(os.path.join(directory, "fixture")).close()
                except PermissionError:
                    continue
                raise AssertionError("jail did not deny fixture")
        if language == "spoken":
            return SimpleNamespace(text="ค้นประวัติเลขบัตร หนึ่ง หนึ่ง ศูนย์ หนึ่ง 7002 30708")
        if language == "crash": os._exit(2)
        if ".parakeet." in self.__module__:
            assert self.preprocessor_config.normalize_valid_frames and kw["dtype"] == "fp32"
        else:
            assert kw == dict(temperature=0.0, condition_on_previous_text=False)
        print("library output")
        return SimpleNamespace(text=str(os.getpid()) + language)
def load(path, **kw):
    Speech.__module__ = "test." + os.path.basename(path) + ".model"
    return Speech()
`,
	} {
		path := filepath.Join(site, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.TrustMLXRuntime(t.Context(), py); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "parakeet")
	trust := func() {
		makeInertModelDir(t, dir, "{}", "", "")
		if _, err := s.TrustMLXModelDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	trust()
	jail := osjail.Policy{DenyPaths: []string{filepath.Join(root, "erp"), filepath.Join(root, "erp.secrets")}}
	for _, dir := range jail.DenyPaths {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wav, err := os.ReadFile("../../cmd/obserpd/testdata/voice/question.wav")
	if err != nil {
		t.Fatal(err)
	}
	// Strip FFmpeg's LIST metadata as the bitexact voice decoder does.
	data := bytes.Index(wav, []byte("data"))
	if data < 36 {
		t.Fatal("missing PCM data")
	}
	wav = append(wav[:36], wav[data:]...)
	old := availableMemory
	defer func() { availableMemory = old }()
	loads := 0
	availableMemory = func() (uint64, bool) { loads++; return 8 << 30, true }
	call := func(lang string) string {
		t.Helper()
		got, err := s.TranscribeMLX(t.Context(), dir, wav, lang, jail)
		if err != nil || !strings.HasSuffix(got, lang) {
			t.Fatalf("ASR %s: %q %v", lang, got, err)
		}
		return strings.TrimSuffix(got, lang)
	}
	first := call("denied")
	t.Run("30x20sPCM", func(t *testing.T) {
		clip := make([]byte, 44+20*16000*2)
		copy(clip, wav[:44])
		binary.LittleEndian.PutUint32(clip[4:], uint32(len(clip)-8))
		binary.LittleEndian.PutUint32(clip[40:], uint32(len(clip)-44))
		random := rand.NewChaCha8([32]byte{19})
		// Offset 45 is base64-aligned. These samples spell an identifier only when encoded.
		marker, err := base64.StdEncoding.DecodeString("+HN12345678+")
		if err != nil {
			t.Fatal(err)
		}
		for i := range 30 {
			_, _ = random.Read(clip[44:])
			if i == 0 {
				copy(clip[45:], marker)
			}
			got, err := s.TranscribeMLX(t.Context(), dir, clip, "th", jail)
			if err != nil || got != first+"th" || loads != 1 {
				t.Fatalf("clip %d did not pass through the same jailed worker (loads=%d): %v", i+1, loads, err)
			}
		}
	})
	t.Run("spokenPHI", func(t *testing.T) {
		got, err := s.TranscribeMLX(t.Context(), dir, wav, "spoken", jail)
		if got != "" || !errors.Is(err, phiguard.ErrBlocked) {
			t.Fatal("worker returned a spoken identifier")
		}
	})
	wav = wav[:46] // Lifecycle checks only need one PCM sample after the full fixture.
	if second := call("en"); second != first || loads != 1 || !s.WorkerWarm("asr") {
		t.Fatalf("workers %s %s, loads %d", first, second, loads)
	}
	if _, err := s.TranscribeMLX(t.Context(), dir, nil, "th", jail); err == nil || call("th") != first {
		t.Fatal("bad clip should fail without poisoning worker")
	}
	jail.DenyPaths[0] = filepath.Join(root, "other")
	second := call("th")
	if second == first {
		t.Fatal("reused old jail")
	}
	worker := s.asrWorker
	if err := worker.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	third := call("th")
	if third == second || loads != 3 || worker.cmd.ProcessState == nil {
		t.Fatalf("failed restart, loads %d", loads)
	}
	dir = filepath.Join(root, "whisper")
	trust()
	if call("en") == third {
		t.Fatal("changed model reused worker")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.TranscribeMLX(ctx, dir, wav, "th", jail); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if !s.ReleaseIdleEmbedder(time.Now().Add(time.Minute), func() time.Duration { return time.Second }, false) || s.WorkerWarm("asr") {
		t.Fatal("idle ASR not released")
	}
	before := loads
	if _, err := s.TranscribeMLX(t.Context(), dir, wav, "crash", jail); err == nil || loads-before != 2 || s.WorkerWarm("asr") {
		t.Fatalf("expected exactly one retry, loads %d, err %v", loads-before, err)
	}
}

func TestASRPaxaRejectsWrongDecoderBeforeLoadingMLX(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python 3")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"whisper"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-S", "-c", mlxASRScript, dir, dir, strconv.Itoa(os.Getpid()), "poopey")
	if out, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("Paxa PoopeyASR required")) {
		t.Fatalf("wrong decoder: %v %s", err, out)
	}
	cmd = exec.CommandContext(t.Context(), python, "-I", "-S", "-c", mlxASRScript, dir, dir, strconv.Itoa(os.Getpid()), "pathumma")
	if out, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("Pathumma RNNT required")) {
		t.Fatalf("wrong decoder: %v %s", err, out)
	}
}

func TestASRPaxaConfigAndPauseSplitting(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python 3")
	}
	// Import just the pure helpers, without Metal or a checkpoint.
	const check = `import runpy
from array import array
worker = runpy.run_path("mlx_asr.py")
detect = worker["is_poopey"]
cfg = dict(chars=["a"], cut={"hidden": [1024, 512]}, df=384, db=512, dc=256)
assert detect(cfg)
for key in cfg:
    assert not detect({k: v for k, v in cfg.items() if k != key})
assert not detect(dict(cfg, chars="ab"))
assert not detect(dict(cfg, cut=[]))
assert not detect({"model_type": "whisper"})
assert not detect({"target": "nemo.collections.asr.models"})

sr = 16000
clip = array("f", [1]) * (60 * sr)
for second in (2, 24, 49):
    clip[second*sr:second*sr+320] = array("f", [0]) * 320
parts = []
def decode(part):
    parts.append(part)
    return (" first ", "", "last ")[len(parts)-1]

transcribe = worker["transcribe_poopey"]
assert transcribe(clip, decode) == "first last"
assert [len(p) for p in parts] == [24*sr, 25*sr, 11*sr]
assert parts[0] + parts[1] + parts[2] == clip
parts.clear()
assert transcribe(clip[:28*sr], decode) == "first"
assert len(parts) == 1
parts.clear()
assert transcribe(clip[:28*sr+1], decode) == "first"
assert [len(p) for p in parts] == [24*sr, 4*sr+1]
`
	if out, err := exec.CommandContext(t.Context(), python, "-I", "-S", "-c", check).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
