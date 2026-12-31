package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// reviewVoiceFile runs after filescan. Only the returned text can become an
// untrusted attachment. ASR cannot clear the recording, name or metadata.
func (rt *daemonRuntime) reviewVoiceFile(ctx context.Context, actor erpwire.Actor, mime string, raw []byte) (string, error) {
	var format, codecs string
	switch mime {
	case "audio/wav":
		format, codecs = "wav", "pcm_s16le,pcm_s24le,pcm_s32le,pcm_f32le,pcm_u8"
	case "audio/mp4":
		format, codecs = "mov", "aac"
	case "audio/webm":
		format, codecs = "matroska", "opus"
	case "audio/mpeg":
		format, codecs = "mp3", "mp3,mp3float"
	case "audio/ogg":
		format, codecs = "ogg", "opus,vorbis"
	default:
		return "", errUnsafeAttachment
	}
	if len(raw) == 0 || len(raw) > asrMaxBytes {
		return "", errUnsafeAttachment
	}
	if rt == nil || rt.mobileMode || rt.dataFactory == nil || rt.now == nil || ctx.Err() != nil || actor.AuthorizeModule("assistant", "access", rt.now()) != nil {
		return "", errPhotoReviewUnavailable
	}
	ctx, cancel := context.WithTimeout(phiguard.Gate(ctx), 90*time.Second)
	defer cancel()
	s, reason := speechRuntimeFor(rt, ctx)
	if reason != "" || s.mlxModel == "" || s.decoder == "" || (s.mlxRepo != datafactory.DefaultMLXASR && !rt.dataFactory.TrustedStaffASR(s.mlxRepo, s.mlxModel)) {
		return "", errPhotoReviewUnavailable
	}
	release, err := rt.asrSeats.acquire(ctx, actor.UserID(), aiSeatASR, "", nil)
	if err != nil {
		return "", errPhotoReviewUnavailable
	}
	defer release()
	jail := osjail.Policy{DenyPaths: []string{rt.dataDir, rt.dataDir + ".secrets"}}
	wav, err := decodeVoiceFile(ctx, jail, s.decoder, format, codecs, raw)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil || actor.Validate(rt.now()) != nil {
		return "", errPhotoReviewUnavailable
	}
	text, err := transcribeMLX(rt.dataFactory, ctx, s.mlxRepo, s.mlxModel, wav, "th", jail)
	if errors.Is(err, phiguard.ErrBlocked) {
		return "", phiguard.ErrBlocked
	}
	if err != nil || ctx.Err() != nil || actor.Validate(rt.now()) != nil {
		return "", errPhotoReviewUnavailable
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 64<<10 {
		return "", errUnsafeAttachment
	}
	for _, v := range []string{text, thaiMonthNames(thaiSpokenNumbersToDigits(text))} {
		if !photoReviewSafe(v) || phiguard.Check(phiguard.Field{Name: "transcript", Text: v, Spoken: true}) != nil {
			return "", phiguard.ErrBlocked
		}
	}
	return text, nil
}

// Map every stream into a single-stream WAV muxer so mixed media fails.
// Bound output independently of the decoder. Never trim quiet tails.
func decodeVoiceFile(ctx context.Context, jail osjail.Policy, decoder, format, codecs string, raw []byte) ([]byte, error) {
	cmd, err := phiguard.JailCommand(ctx, jail, "", decoder, "-nostdin", "-v", "error", "-xerror", "-max_alloc", "33554432", "-threads", "1",
		"-protocol_whitelist", "pipe", "-f", format, "-codec_whitelist", codecs, "-i", "pipe:0",
		"-map", "0", "-map_metadata", "-1", "-map_chapters", "-1", "-af", "asetpts=N/SR/TB",
		"-t", "61", "-ac", "1", "-ar", "16000", "-bitexact", "-c:a", "pcm_s16le", "-f", "wav", "pipe:1")
	if err != nil {
		return nil, errPhotoReviewUnavailable
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, errPhotoReviewUnavailable
	}
	const maxWAV = 44 + 60*16000*2
	wav, readErr := io.ReadAll(io.LimitReader(out, maxWAV+1))
	if readErr != nil || len(wav) > maxWAV {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if readErr != nil || ctx.Err() != nil {
		return nil, errPhotoReviewUnavailable
	}
	if err != nil || len(wav) <= 44 || len(wav) > maxWAV || len(wav)%2 != 0 ||
		string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" || !audiblePCM(wav[44:]) {
		return nil, errUnsafeAttachment
	}
	// Streaming WAV has unknown length markers. Restore exact lengths in memory.
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(wav)-44))
	return wav, nil
}
