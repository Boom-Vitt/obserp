package datafactory

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

//go:embed mlx_asr.py
var mlxASRScript string

// Staff audio cannot follow an inventory fallback. A missing pin means Paxa.
func staffDecoder(model string) string {
	pin := os.Getenv("OBSERP_ASR_MODEL")
	if pin == "" {
		pin = DefaultMLXASR
	}
	if model == pin {
		switch model {
		case paxaMLXASR:
			return "poopey"
		case pathummaMLXASR:
			return "pathumma"
		}
	}
	return ""
}

// TrustedStaffASR rechecks the cached plan before accepting audio. Match mlx_asr.py.
func (s *Store) TrustedStaffASR(model, modelDir string) bool {
	decoder := staffDecoder(model)
	if decoder == "" {
		return false
	}
	dir, err := s.validateTrustedMLXModelDir(modelDir)
	if err != nil {
		return false
	}
	weights, err := os.Stat(filepath.Join(dir, "model.safetensors"))
	if err != nil || !weights.Mode().IsRegular() || weights.Size() == 0 {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	var cfg map[string]any
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	_, chars := cfg["chars"].([]any)
	_, cut := cfg["cut"].(map[string]any)
	poopey := chars && cut && cfg["df"] != nil && cfg["db"] != nil && cfg["dc"] != nil
	if decoder == "pathumma" {
		return !poopey && cfg["model_type"] == "parakeet" && cfg["target"] == "nemo.collections.asr.models.rnnt_bpe_models.EncDecRNNTBPEModel"
	}
	return poopey
}

// TranscribeStaff never hands a staff recording to a generic decoder.
func (s *Store) TranscribeStaff(ctx context.Context, model, modelDir string, wav []byte, language string, jail osjail.Policy) (string, error) {
	decoder := staffDecoder(model)
	if decoder == "" {
		return "", errors.New("unavailable speech model")
	}
	return s.transcribeMLX(ctx, modelDir, wav, language, jail, decoder)
}

// TranscribeMLX runs one offline MLX transcription of a canonical 16 kHz mono PCM16
// WAV on a trusted speech checkpoint. The worker runs inside jail, so it cannot reach the
// network or the denied ERP data while it holds the audio.
func (s *Store) TranscribeMLX(ctx context.Context, modelDir string, wav []byte, language string, jail osjail.Policy) (string, error) {
	return s.transcribeMLX(ctx, modelDir, wav, language, jail, "auto")
}

func (s *Store) transcribeMLX(ctx context.Context, modelDir string, wav []byte, language string, jail osjail.Policy, decoder string) (string, error) {
	s.asrMu.Lock()
	defer s.asrMu.Unlock()
	defer func() { s.asrLast = time.Now() }()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// FFmpeg's canonical mono 16 kHz PCM16 header. Speech trimming may leave stale size fields.
	if len(wav) <= 44 || len(wav) > 44+60*16000*2 || len(wav)%2 != 0 ||
		string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" ||
		binary.LittleEndian.Uint32(wav[16:]) != 16 || binary.LittleEndian.Uint16(wav[20:]) != 1 ||
		binary.LittleEndian.Uint16(wav[22:]) != 1 || binary.LittleEndian.Uint32(wav[24:]) != 16000 ||
		binary.LittleEndian.Uint16(wav[34:]) != 16 || len(language) == 0 || len(language) > 255 {
		return "", errors.New("invalid MLX speech request")
	}
	if err := phiguard.Check(phiguard.Field{Name: "language", Text: language}); err != nil {
		return "", err
	}
	dir, err := s.validateTrustedMLXModelDir(modelDir)
	if err != nil {
		return "", err
	}
	rt, err := s.resolveTrustedMLXRuntime(ctx)
	if err != nil {
		return "", err
	}
	jail.ReadOnlyPaths = append(slices.Clone(jail.ReadOnlyPaths), dir)
	// Snapshot the entire policy (including the denied profile) and verified runtime.
	// On macOS cmd.Path itself identifies sandbox-exec, not the interpreter.
	identity, err := json.Marshal(struct {
		Runtime verifiedMLXRuntime
		Jail    osjail.Policy
		Decoder string
	}{rt, jail, decoder})
	if err != nil {
		return "", err
	}
	if w := s.asrWorker; w != nil && (w.dir != dir || w.runtimeKey != string(identity)) {
		stopWorker(&s.asrWorker)
	}
	for range 2 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if s.asrWorker == nil {
			if err := s.checkMemoryReleasingIdle(ctx, dir); err != nil {
				return "", err
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			cmd, err := phiguard.JailCommand(context.Background(), jail, s.Root, rt.RealExecutable, "-I", "-S", "-c", mlxASRScript, rt.SitePackages, dir, strconv.Itoa(os.Getpid()), decoder)
			if err != nil {
				return "", err
			}
			cmd.Dir, cmd.Env = s.Root, sanitizedMLXEnv(home)
			// This private pipe carries binary PCM only to the jailed speech process.
			// Text-model requests still use phiguard.Pipe. Screen the spoken result below.
			reader, input, err := os.Pipe()
			if err != nil {
				return "", err
			}
			cmd.Stdin = reader
			w, err := startMLXWorker(cmd, dir, string(identity), input)
			reader.Close()
			if err != nil {
				return "", err
			}
			// Reap an unexpected exit even if the user never records another clip.
			w.done = make(chan struct{})
			go func() { _ = cmd.Wait(); close(w.done) }()
			s.asrWorker = w
		}
		var res struct {
			Text  *string `json:"text"`
			Error string  `json:"error"`
		}
		if err := exchangeMLX(ctx, &s.asrWorker, func(w io.Writer) error {
			// Big-endian WAV byte count, one-byte language length, language, WAV.
			header := make([]byte, 5+len(language))
			binary.BigEndian.PutUint32(header, uint32(len(wav)))
			header[4] = byte(len(language))
			copy(header[5:], language)
			if _, err := w.Write(header); err != nil {
				return err
			}
			_, err := w.Write(wav)
			return err
		}, &res); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		if res.Error != "" || res.Text == nil {
			return "", errors.New("invalid direct MLX speech response")
		}
		if err := phiguard.Check(phiguard.Field{Name: "transcript", Text: *res.Text, Spoken: true}); err != nil {
			return "", err
		}
		return *res.Text, nil
	}
	return "", errors.New("direct MLX speech worker failed")
}
