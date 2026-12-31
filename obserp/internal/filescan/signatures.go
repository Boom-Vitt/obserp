package filescan

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const clamAVTimeout = 15 * time.Second

var ErrAntivirusUnavailable = errors.New("filescan: antivirus scan incomplete")

// Standard EICAR antivirus test signature (split to avoid static false positives on source).
var eicarSignature = []byte("X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + "EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*")

var blockedExecutableExts = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true,
	".dmg": true, ".pkg": true, ".app": true, ".msi": true,
	".bat": true, ".cmd": true, ".ps1": true, ".vbs": true,
	".sh": true, ".js": true, ".mjs": true, ".cjs": true,
	".jar": true, ".apk": true, ".ipa": true, ".lnk": true,
	".scr": true, ".com": true, ".pif": true, ".hta": true,
	".wsf": true, ".wsh": true, ".reg": true, ".cpl": true,
}

var blockedMacroExts = map[string]bool{
	".docm": true, ".xlsm": true, ".pptm": true,
}

var blockedMarkupExts = map[string]bool{
	".html": true, ".htm": true, ".xhtml": true, ".svg": true,
}

func checkBlockedExtension(ext string) error {
	if blockedMacroExts[ext] {
		return fmt.Errorf("%w: macro-enabled extension %q", ErrBlockedOfficeMacro, ext)
	}
	if blockedExecutableExts[ext] {
		return fmt.Errorf("%w: blocked extension %q", ErrBlockedExecutable, ext)
	}
	return nil
}

func isBlockedMarkupExtension(ext string) bool {
	return blockedMarkupExts[ext]
}

func hasEICAR(b []byte) bool {
	return bytes.Contains(b, eicarSignature)
}

// detectExecutableHeader checks binary executable magic bytes and shebang scripts at offset 0.
func detectExecutableHeader(b []byte) (string, bool) {
	if len(b) < 2 {
		return "", false
	}
	if len(b) >= 4 {
		switch {
		case b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F':
			return "ELF binary", true
		case bytes.Equal(b[:4], []byte{0xFE, 0xED, 0xFA, 0xCE}),
			bytes.Equal(b[:4], []byte{0xFE, 0xED, 0xFA, 0xCF}),
			bytes.Equal(b[:4], []byte{0xCE, 0xFA, 0xED, 0xFE}),
			bytes.Equal(b[:4], []byte{0xCF, 0xFA, 0xED, 0xFE}):
			return "Mach-O binary", true
		case bytes.Equal(b[:4], []byte{0xCA, 0xFE, 0xBA, 0xBE}),
			bytes.Equal(b[:4], []byte{0xCA, 0xFE, 0xBA, 0xBF}),
			bytes.Equal(b[:4], []byte{0xBE, 0xBA, 0xFE, 0xCA}):
			return "Mach-O fat / Java class binary", true
		case bytes.Equal(b[:4], []byte{0x00, 'a', 's', 'm'}):
			return "WebAssembly binary", true
		}
	}
	if len(b) >= 8 && bytes.Equal(b[:4], []byte("dex\n")) && b[7] == 0x00 {
		return "Android DEX binary", true
	}
	if b[0] == 'M' && b[1] == 'Z' && isPEHeader(b) {
		return "Windows PE/MZ executable", true
	}
	// Shebang script (with optional UTF-8 BOM).
	trimmed := bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if len(trimmed) >= 2 && trimmed[0] == '#' && trimmed[1] == '!' {
		return "shebang script", true
	}
	return "", false
}

// isPEHeader distinguishes real/synthetic Windows PE/MZ binaries from plain text starting with "MZ".
func isPEHeader(b []byte) bool {
	if len(b) >= 0x40 {
		off := binary.LittleEndian.Uint32(b[0x3c:0x40])
		if off >= 0x40 && int64(off)+4 <= int64(len(b)) {
			if bytes.Equal(b[off:off+4], []byte{'P', 'E', 0x00, 0x00}) {
				return true
			}
		}
	}
	limit := min(len(b), 4096)
	head := b[:limit]
	if bytes.Contains(head, []byte{'P', 'E', 0x00, 0x00}) {
		return true
	}
	if bytes.Contains(head, []byte("This program cannot be run in DOS mode")) {
		return true
	}
	return false
}

var (
	reScriptTag      = regexp.MustCompile(`(?i)<\s*script\b`)
	rePHPHeader      = regexp.MustCompile(`(?i)<\?\s*php\b`)
	reHTMLTagHandler = regexp.MustCompile(`(?i)<[^>]{0,512}\bon[a-z]{2,20}\s*=`)
	rePowerShellEnc  = regexp.MustCompile(`(?i)\bpowershell(?:\.exe)?\b[^\r\n]{0,80}\s-(?:e|en|enc|encodedcommand)\b`)
	reEvalBase64     = regexp.MustCompile(`(?i)\beval\s*\(\s*base64_decode\b`)
	reCmdExec        = regexp.MustCompile(`(?i)\bcmd\.exe\s*/c\b`)
	reCSVDDE         = regexp.MustCompile(`(?im)(?:^|[,\t;"])\s*[=+\-@][^,\r\n]{0,200}(?:cmd\s*\||powershell\b|mshta\b|wscript\b|cscript\b|rundll32\b|\bdde\s*\(|\bwebservice\s*\(|\bimportxml\s*\()`)
	reDDEAuto        = regexp.MustCompile(`(?i)\bDDEAUTO\b`)
)

func scanTextSignatures(b []byte) error {
	switch {
	case reScriptTag.Match(b):
		return fmt.Errorf("%w: <script> tag", ErrBlockedMalwareSignature)
	case rePHPHeader.Match(b):
		return fmt.Errorf("%w: PHP code", ErrBlockedMalwareSignature)
	case reHTMLTagHandler.Match(b):
		return fmt.Errorf("%w: HTML/SVG event handler", ErrBlockedMalwareSignature)
	case rePowerShellEnc.Match(b):
		return fmt.Errorf("%w: encoded PowerShell dropper", ErrBlockedMalwareSignature)
	case reEvalBase64.Match(b):
		return fmt.Errorf("%w: eval(base64_decode) webshell", ErrBlockedMalwareSignature)
	case reCmdExec.Match(b):
		return fmt.Errorf("%w: cmd.exe execution payload", ErrBlockedMalwareSignature)
	case reCSVDDE.Match(b), reDDEAuto.Match(b):
		return fmt.Errorf("%w: CSV DDE formula injection", ErrBlockedMalwareSignature)
	}
	return nil
}

func looksLikeHTMLOrSVG(b []byte) bool {
	s := bytes.TrimSpace(bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}))
	if len(s) == 0 || s[0] != '<' {
		return false
	}
	head := strings.ToLower(string(s[:min(len(s), 512)]))
	return strings.HasPrefix(head, "<!doctype html") ||
		strings.HasPrefix(head, "<html") ||
		strings.HasPrefix(head, "<svg") ||
		(strings.HasPrefix(head, "<?xml") && (strings.Contains(head, "<svg") || strings.Contains(head, "<html")))
}

func isPDFMagic(b []byte) bool {
	return len(b) >= 5 && bytes.Equal(b[:5], []byte("%PDF-"))
}

func isZIPMagic(b []byte) bool {
	return len(b) >= 4 && b[0] == 'P' && b[1] == 'K' &&
		((b[2] == 0x03 && b[3] == 0x04) || (b[2] == 0x05 && b[3] == 0x06) || (b[2] == 0x07 && b[3] == 0x08))
}

func sniffAudioMagic(b []byte) string {
	if len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WAVE")) {
		return "audio/wav"
	}
	if len(b) >= 4 && bytes.Equal(b[:4], []byte("OggS")) {
		return "audio/ogg"
	}
	if len(b) >= 3 && bytes.Equal(b[:3], []byte("ID3")) {
		return "audio/mpeg"
	}
	if len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0 && (b[1]&0x06) != 0x00 {
		// MPEG Layer I/II/III frame sync (exclude JPEG FF D8/D9 which is matched earlier).
		return "audio/mpeg"
	}
	if len(b) >= 12 && bytes.Equal(b[4:8], []byte("ftyp")) {
		brand := string(b[8:12])
		switch brand {
		case "M4A ", "M4B ", "mp42", "isom", "iso2", "mp41", "dash", "aac ":
			return "audio/mp4"
		}
	}
	if len(b) >= 16 && bytes.Equal(b[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		if bytes.Contains(b[:min(len(b), 64)], []byte("webm")) {
			return "audio/webm"
		}
	}
	return ""
}

// scanWithClamAV optionally runs local native clamdscan or clamscan when installed in PATH.
// A detection always blocks. Local review also stops if installed scanners all fail.
func scanWithClamAV(ctx context.Context, data []byte, localReview bool) (bool, error) {
	type candidate struct {
		bin  string
		args []string
	}
	candidates := []candidate{
		{bin: "clamdscan", args: []string{"--stream", "--no-summary", "-"}},
		{bin: "clamscan", args: []string{"--no-summary", "-"}},
	}

	attempted := false
	for _, c := range candidates {
		path, err := exec.LookPath(c.bin)
		if err != nil {
			continue
		}
		attempted = true
		scanCtx, cancel := context.WithTimeout(ctx, clamAVTimeout)
		cmd, err := phiguard.Command(scanCtx, "", path, c.args...)
		if err != nil {
			cancel()
			return false, err
		}
		cmd.Stdin = bytes.NewReader(data)
		out, runErr := cmd.CombinedOutput()
		cancel()

		if runErr == nil {
			return true, nil
		}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
			if localReview {
				return true, ErrBlockedMalwareSignature
			}
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = "malware detected by ClamAV"
			}
			return true, fmt.Errorf("%w: %s", ErrBlockedMalwareSignature, msg)
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if attempted && localReview {
		return false, ErrAntivirusUnavailable
	}
	return false, nil
}
