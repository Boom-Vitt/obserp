package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

type speechRequest struct {
	Text        string `json:"text"`
	Voice       string `json:"voice"`
	Lang        string `json:"lang"`
	DeviceVoice bool   `json:"device_voice,omitempty"`
}

func (rt *daemonRuntime) handleVoiceSpeak(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if err := actor.AuthorizeModule("assistant", "access", now); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	var req speechRequest
	if rpcutil.DecodeJSON(r, 16384, &req) != nil || strings.TrimSpace(req.Text) == "" || utf8.RuneCountInString(req.Text) > 1200 || len(req.Lang) > 32 || len(req.Voice) > 128 {
		rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
		return
	}
	if req.Lang == "" {
		req.Lang = "th"
	}
	if phiguard.Check(phiguard.Field{Name: "text", Text: req.Text}, phiguard.Field{Name: "voice", Text: req.Voice}, phiguard.Field{Name: "lang", Text: req.Lang}) != nil {
		refuseTypedPatientData(w)
		return
	}
	// The first MLX load can take seconds. Only allow local speech after the
	// normal checks above. Warm the worker with a fixed, non-user phrase.
	if req.DeviceVoice && rt.synthesizeSpeech == nil {
		s := &rt.tts
		w.Header().Set("Cache-Control", "no-store")
		if !s.mu.TryLock() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		cold := s.cmd == nil
		warm := cold && !s.warming && rt.aiLifetime != nil && !rt.mobileMode && runtime.GOOS == "darwin"
		if warm {
			s.warming = true
		}
		s.mu.Unlock()
		if warm {
			go func() {
				defer func() { s.mu.Lock(); s.warming = false; s.mu.Unlock() }()
				ctx, cancel := context.WithTimeout(rt.aiLifetime, 60*time.Second)
				defer cancel()
				_, _ = rt.speakLocal(ctx, speechRequest{Text: "พร้อม", Lang: "th"})
			}()
		}
		if cold {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	synth := rt.synthesizeSpeech
	if synth == nil {
		synth = rt.speakLocal
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	wav, err := synth(ctx, req)
	if err != nil || len(wav) <= 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		rpcutil.WriteJSON(w, 503, map[string]string{"code": "tts_model_unavailable", "fallback": "browser"})
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(wav)
}

type speechWorker struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	input   io.WriteCloser
	output  io.ReadCloser
	idle    *time.Timer
	warming bool
}

var errNoSpeechModel = errors.New("no local speech model")

func (s *speechWorker) stop() {
	if s.cmd == nil {
		return
	}
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	s.input.Close()
	_ = s.cmd.Process.Kill()
	_ = s.cmd.Wait()
	s.cmd = nil
	s.input = nil
	s.output = nil
}

func (s *speechWorker) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop()
}

func (rt *daemonRuntime) startSpeechWorker() error {
	if rt.dataFactory == nil || rt.mobileMode || runtime.GOOS != "darwin" || rt.aiLifetime == nil {
		return errNoSpeechModel
	}
	cmd, err := rt.dataFactory.OmniVoiceCommand(rt.aiLifetime)
	if err != nil {
		return errNoSpeechModel
	}
	in, err := phiguard.Pipe(cmd)
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	rt.tts.cmd, rt.tts.input, rt.tts.output = cmd, in, out
	return nil
}

func (rt *daemonRuntime) speakLocal(ctx context.Context, req speechRequest) ([]byte, error) {
	s := &rt.tts
	if !s.mu.TryLock() {
		return nil, errNoSpeechModel
	}
	defer s.mu.Unlock()
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	if s.cmd == nil {
		if err := rt.startSpeechWorker(); err != nil {
			return nil, err
		}
	}
	proc := s.cmd.Process
	interrupt := context.AfterFunc(ctx, func() { _ = proc.Kill() })
	defer interrupt()
	if err := json.NewEncoder(s.input).Encode(req); err != nil {
		s.stop()
		return nil, err
	}
	var size uint32
	if binary.Read(s.output, binary.BigEndian, &size) != nil || size <= 44 || size > 32<<20 {
		s.stop()
		return nil, errNoSpeechModel
	}
	wav := make([]byte, size)
	if _, err := io.ReadFull(s.output, wav); err != nil {
		s.stop()
		return nil, err
	}
	if !interrupt() {
		s.stop()
		return nil, ctx.Err()
	}
	var timer *time.Timer
	timer = time.AfterFunc(90*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle == timer {
			s.stop()
		}
	})
	s.idle = timer
	return wav, nil
}
