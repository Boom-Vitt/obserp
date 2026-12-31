//go:build darwin && !ios && !mobileembed && cgo

package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>
#include <stdint.h>

static int obserp_remote_screen_access(void) {
    return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static int obserp_remote_ax_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

static void obserp_remote_display_size(int *outW, int *outH) {
    CGDirectDisplayID did = CGMainDisplayID();
    *outW = (int)CGDisplayPixelsWide(did);
    *outH = (int)CGDisplayPixelsHigh(did);
}

static void obserp_remote_mouse_event(double x, double y, int kind, int clickCount) {
    CGPoint pt = CGPointMake(x, y);
    CGEventType type = kCGEventMouseMoved;
    CGMouseButton btn = kCGMouseButtonLeft;
    if (kind == 1) {
        type = kCGEventLeftMouseDown;
        btn = kCGMouseButtonLeft;
    } else if (kind == 2) {
        type = kCGEventLeftMouseUp;
        btn = kCGMouseButtonLeft;
    } else if (kind == 3) {
        type = kCGEventRightMouseDown;
        btn = kCGMouseButtonRight;
    } else if (kind == 4) {
        type = kCGEventRightMouseUp;
        btn = kCGMouseButtonRight;
    }
    CGEventRef ev = CGEventCreateMouseEvent(NULL, type, pt, btn);
    if (!ev) return;
    if (clickCount > 1) {
        CGEventSetIntegerValueField(ev, kCGMouseEventClickState, clickCount);
    }
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
}

static void obserp_remote_scroll(double x, double y, int dy, int dx) {
    CGPoint pt = CGPointMake(x, y);
    CGEventRef mv = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (mv) {
        CGEventPost(kCGHIDEventTap, mv);
        CFRelease(mv);
    }
    CGEventRef ev = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 2, (int32_t)dy, (int32_t)dx);
    if (!ev) return;
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
}

static void obserp_remote_key(uint16_t keyCode, uint64_t flags) {
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keyCode, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keyCode, false);
    if (down) {
        if (flags != 0) CGEventSetFlags(down, (CGEventFlags)flags);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    if (up) {
        if (flags != 0) CGEventSetFlags(up, (CGEventFlags)flags);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

static void obserp_remote_unicode_chunk(const UniChar *chars, unsigned long len) {
    if (!chars || len == 0) return;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, 0, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, 0, false);
    if (down) {
        CGEventKeyboardSetUnicodeString(down, (UniCharCount)len, chars);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    if (up) {
        CGEventKeyboardSetUnicodeString(up, (UniCharCount)len, chars);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	xdraw "golang.org/x/image/draw"
)

type darwinRemoteHost struct {
	hostname string
}

func newPlatformRemoteHost() remoteHostController {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "Mac Server"
	}
	return &darwinRemoteHost{hostname: host}
}

var darwinRemoteKeyMap = map[string]struct {
	code  uint16
	flags uint64
}{
	"enter":     {code: 0x24, flags: 0},
	"escape":    {code: 0x35, flags: 0},
	"tab":       {code: 0x30, flags: 0},
	"backspace": {code: 0x33, flags: 0},
	"space":     {code: 0x31, flags: 0},
	"up":        {code: 0x7E, flags: 0},
	"down":      {code: 0x7D, flags: 0},
	"left":      {code: 0x7B, flags: 0},
	"right":     {code: 0x7C, flags: 0},
	"home":      {code: 0x73, flags: 0},
	"end":       {code: 0x77, flags: 0},
	"pageup":    {code: 0x74, flags: 0},
	"pagedown":  {code: 0x79, flags: 0},
	"cmd+c":     {code: 0x08, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+v":     {code: 0x09, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+r":     {code: 0x0F, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+w":     {code: 0x0D, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+l":     {code: 0x25, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+a":     {code: 0x00, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+z":     {code: 0x06, flags: uint64(C.kCGEventFlagMaskCommand)},
	"cmd+space": {code: 0x31, flags: uint64(C.kCGEventFlagMaskCommand)},
}

func (d *darwinRemoteHost) displaySize() (int, int) {
	var w, h C.int
	C.obserp_remote_display_size(&w, &h)
	return int(w), int(h)
}

func (d *darwinRemoteHost) Status() remoteHostStatus {
	w, h := d.displaySize()
	return remoteHostStatus{
		Supported:             true,
		Simulated:             false,
		Platform:              "darwin",
		Arch:                  runtime.GOARCH,
		Hostname:              d.hostname,
		DisplayWidth:          w,
		DisplayHeight:         h,
		ScreenRecordingGranted: C.obserp_remote_screen_access() == 1,
		AccessibilityGranted:  C.obserp_remote_ax_trusted() == 1,
	}
}

func (d *darwinRemoteHost) CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, int, int, error) {
	if C.obserp_remote_screen_access() != 1 {
		return nil, 0, 0, errors.New("screen_recording_required: enable Screen Recording in macOS System Settings for obserp")
	}
	logW, logH := d.displaySize()
	if logW <= 0 || logH <= 0 {
		return nil, 0, 0, errors.New("display_unavailable")
	}

	tmpDir, err := os.MkdirTemp("", "obserp-cap-*")
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpJPG := filepath.Join(tmpDir, "frame.jpg")

	capCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(capCtx, "screencapture", "-x", "-C", "-t", "jpg", tmpJPG)
	if out, capErr := cmd.CombinedOutput(); capErr != nil {
		return nil, 0, 0, fmt.Errorf("screencapture failed: %v (%s)", capErr, strings.TrimSpace(string(out)))
	}

	rawBytes, err := os.ReadFile(tmpJPG)
	if err != nil {
		return nil, 0, 0, err
	}
	srcImg, err := jpeg.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode captured frame: %w", err)
	}

	srcB := srcImg.Bounds()
	srcW := srcB.Dx()
	srcH := srcB.Dy()
	if srcW <= maxWidth && quality == 68 {
		return rawBytes, logW, logH, nil
	}

	targetW := maxWidth
	if srcW < targetW {
		targetW = srcW
	}
	targetH := int(float64(srcH) * float64(targetW) / float64(srcW))
	if targetH < 1 {
		targetH = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), srcImg, srcB, draw.Over, nil)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), logW, logH, nil
}

func (d *darwinRemoteHost) PerformAction(ctx context.Context, req remoteActionRequest) (remoteActionResult, error) {
	logW, logH := d.displaySize()
	if logW <= 0 || logH <= 0 {
		logW, logH = 1440, 900
	}

	px, py := mapNormalizedPoint(req.X, req.Y, logW, logH)
	res := remoteActionResult{OK: true, Action: req.Action, PX: px, PY: py}

	if req.Action == "quick_action" {
		switch req.Target {
		case "wake_display":
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			_ = exec.CommandContext(qCtx, "caffeinate", "-u", "-t", "2").Run()
			res.Message = "Display wake signal sent"
			return res, nil
		case "open_obserp":
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if err := exec.CommandContext(qCtx, "open", "-a", "obserp").Start(); err != nil {
				return res, fmt.Errorf("open obserp: %w", err)
			}
			res.Message = "Focused obserp window"
			return res, nil
		default:
			return res, fmt.Errorf("unknown quick_action %q", req.Target)
		}
	}

	if C.obserp_remote_ax_trusted() != 1 {
		return res, errors.New("accessibility_required: enable Accessibility in macOS System Settings for obserp")
	}

	switch req.Action {
	case "move":
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 0, 1)
	case "click":
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 1, 1)
		time.Sleep(12 * time.Millisecond)
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 2, 1)
	case "double_click":
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 1, 1)
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 2, 1)
		time.Sleep(24 * time.Millisecond)
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 1, 2)
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 2, 2)
	case "right_click":
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 3, 1)
		time.Sleep(12 * time.Millisecond)
		C.obserp_remote_mouse_event(C.double(px), C.double(py), 4, 1)
	case "scroll":
		dy := req.DeltaY
		dx := req.DeltaX
		if dy == 0 && dx == 0 {
			dy = -180
		}
		C.obserp_remote_scroll(C.double(px), C.double(py), C.int(dy), C.int(dx))
	case "key":
		spec, ok := darwinRemoteKeyMap[req.Key]
		if !ok {
			return res, fmt.Errorf("unsupported key %q", req.Key)
		}
		C.obserp_remote_key(C.ushort(spec.code), C.uint64_t(spec.flags))
		res.Message = "Sent key " + req.Key
	case "type":
		encoded := utf16.Encode([]rune(req.Text))
		for i := 0; i < len(encoded); i += 16 {
			end := i + 16
			if end > len(encoded) {
				end = len(encoded)
			}
			chunk := encoded[i:end]
			C.obserp_remote_unicode_chunk((*C.UniChar)(&chunk[0]), C.ulong(len(chunk)))
			time.Sleep(4 * time.Millisecond)
		}
		res.Message = fmt.Sprintf("Typed %d chars", len([]rune(req.Text)))
	default:
		return res, fmt.Errorf("unsupported action %q", req.Action)
	}
	return res, nil
}
