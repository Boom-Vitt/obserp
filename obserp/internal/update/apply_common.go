package update

import (
	"archive/tar"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	// A real installer carries Node, Postgres and the ERP, so anything smaller is not one.
	minInstallerSize = 1 << 20
	// Cap on bytes written by extractTarGz (the uncompressed bundle is a few GiB).
	maxExtractBytes = 8 << 30
	maxExtractFiles = 200_000
)

var errUnsafeArchive = errors.New("update archive is not safe to extract")

// runningAppImage is $APPIMAGE when it names an existing regular file, else "".
func runningAppImage() string {
	p := os.Getenv("APPIMAGE")
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return p
}

// checkExecutable verifies a staged installer by its header: kind "pe" is a
// Windows PE file, "elf" a 64-bit x86-64 ELF file.
func checkExecutable(file, kind string) error {
	f, err := openNoFollow(file)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < minInstallerSize {
		return errors.New("update file is not a plausible installer")
	}
	head := make([]byte, 64)
	if _, err := io.ReadFull(f, head); err != nil {
		return errors.New("update file is not a plausible installer")
	}
	switch kind {
	case "pe":
		if head[0] != 'M' || head[1] != 'Z' {
			return errors.New("update file is not a Windows program")
		}
		sig := make([]byte, 4)
		off := int64(binary.LittleEndian.Uint32(head[0x3c:]))
		if _, err := f.ReadAt(sig, off); err != nil || string(sig) != "PE\x00\x00" {
			return errors.New("update file is not a Windows program")
		}
	case "elf":
		// class 64-bit, little endian, machine x86-64
		if string(head[:4]) != "\x7fELF" || head[4] != 2 || head[5] != 1 || head[18] != 0x3e || head[19] != 0 {
			return errors.New("update file is not a Linux x86-64 program")
		}
	default:
		return errors.New("unknown program kind")
	}
	return nil
}

// cleanEntry returns the slash-separated relative name of a tar entry, or false
// when it is nonlocal, contains "..", or holds a NUL byte.
func cleanEntry(name string) (string, bool) {
	if !filepath.IsLocal(name) || filepath.VolumeName(name) != "" || len(name) >= 2 && name[1] == ':' || strings.ContainsRune(name, 0) || strings.Contains(name, `\`) {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", false
		}
	}
	return path.Clean(name), true
}

// extractTarGz unpacks a .tar.gz into dest (an existing, empty folder). It
// accepts only directories, regular files and symlinks whose relative target
// stays inside dest; absolute names, "..", hard links, devices and FIFOs fail
// the whole extraction. File modes are kept (permission bits only).
func extractTarGz(src, dest string, maxBytes int64) error {
	f, err := openNoFollow(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	root, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	type symlink struct{ full, target string }
	var pending []symlink
	var total int64
	for count := 0; ; count++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if count >= maxExtractFiles {
			return errUnsafeArchive
		}
		name, ok := cleanEntry(hdr.Name)
		if !ok {
			return errUnsafeArchive
		}
		if name == "." {
			if hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeXGlobalHeader {
				return errUnsafeArchive
			}
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(name))
		if !within(root, full) {
			return errUnsafeArchive
		}
		dirs := path.Dir(name)
		if hdr.Typeflag == tar.TypeDir {
			dirs = name
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := makeDirs(root, dirs); err != nil {
			return err
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(full))
		if err != nil {
			return err
		}
		if !within(root, parent) {
			return errUnsafeArchive
		}
		full = filepath.Join(parent, filepath.Base(full))
		mode := os.FileMode(hdr.Mode) & 0o777
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.Chmod(full, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if hdr.Size < 0 || hdr.Size > maxBytes-total {
				return errUnsafeArchive
			}
			total += hdr.Size
			out, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, tr)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if err := os.Chmod(full, mode|0o600); err != nil {
				return err
			}
		case tar.TypeSymlink:
			target := hdr.Linkname
			if target == "" || strings.ContainsRune(target, 0) || strings.Contains(target, `\`) || filepath.IsAbs(target) || filepath.VolumeName(target) != "" || len(target) >= 2 && target[1] == ':' {
				return errUnsafeArchive
			}
			lexical := filepath.Join(filepath.Dir(full), filepath.FromSlash(target))
			if !within(root, lexical) || lexical == root {
				return errUnsafeArchive
			}
			pending = append(pending, symlink{full, target})
		default:
			return errUnsafeArchive
		}
	}
	for pass := 0; len(pending) > 0; pass++ {
		// shortcut: bound forward-link resolution to 40 passes; revisit if supported bundles need deeper chains.
		if pass >= 40 {
			return errUnsafeArchive
		}
		unresolved := pending[:0]
		for _, link := range pending {
			// Join would clean ".." before existing symlinks have been expanded.
			resolved, err := filepath.EvalSymlinks(filepath.Dir(link.full) + string(filepath.Separator) + filepath.FromSlash(link.target))
			if errors.Is(err, os.ErrNotExist) {
				unresolved = append(unresolved, link)
				continue
			}
			if err != nil {
				return err
			}
			if !within(root, resolved) || resolved == root {
				return errUnsafeArchive
			}
			if err := os.Symlink(link.target, link.full); err != nil {
				return err
			}
		}
		if len(unresolved) == len(pending) {
			return errUnsafeArchive
		}
		pending = unresolved
	}
	return nil
}

// makeDirs creates rel (slash-separated) under root one component at a time and
// refuses to pass through a symlink, so no entry can be written outside root.
func makeDirs(root, rel string) error {
	cur := root
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Mkdir(cur, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case !info.IsDir():
			return errUnsafeArchive
		}
	}
	return nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// windowsRelaunchCmd runs WindowsScript through powershell -EncodedCommand.
// The paths travel in environment variables, so none is parsed as code.
func windowsRelaunchCmd(powershell string, pid int, installer, installDir, log string) *exec.Cmd {
	units := utf16.Encode([]rune(WindowsScript))
	raw := make([]byte, 0, len(units)*2)
	for _, u := range units {
		raw = append(raw, byte(u), byte(u>>8))
	}
	cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(raw))
	cmd.Env = append(os.Environ(),
		"BBN_UPD_PID="+strconv.Itoa(pid),
		"BBN_UPD_INSTALLER="+installer,
		"BBN_UPD_DIR="+installDir,
		"BBN_UPD_LOG="+log,
	)
	return cmd
}

// relaunchEnv drops the variables an AppImage runtime sets for the process it is about to replace.
func relaunchEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		switch strings.SplitN(kv, "=", 2)[0] {
		case "APPIMAGE", "APPDIR", "ARGV0", "OWD":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// needLinuxTarPayload accepts a slim (bundle/obserpd) or legacy (bundle/node)
// tarball; TarScript then validates the chosen bundle in full.
func needLinuxTarPayload(root string) error {
	if err := needPayload(root, "obserp", "bundle/obserpd"); err == nil {
		return nil
	}
	return needPayload(root, "obserp", "bundle/node")
}

func needPayload(root string, rels ...string) error {
	for _, rel := range rels {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || info.IsDir() {
			return fmt.Errorf("update archive is incomplete")
		}
	}
	return nil
}
