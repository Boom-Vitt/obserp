package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/cas"
)

func TestCLI_InitPutGetStats(t *testing.T) {
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "obserp-cas")

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build obserp-cas failed: %v\n%s", err, out)
	}

	repoDir := filepath.Join(tmpDir, "cas-repo")
	runCLI := func(args ...string) (string, string, error) {
		cmd := exec.Command(binPath, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}

	// 1. init
	if out, errOut, err := runCLI("init", "--repo", repoDir); err != nil {
		t.Fatalf("init failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}

	// 2. put v1 & v2 (pseudo-random 512 KiB payload + prepended header to exercise FastCDC dedup)
	dataV1 := make([]byte, 512*1024)
	var x uint64 = 0x123456789abcdef0
	for i := 0; i < len(dataV1); i++ {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		dataV1[i] = byte(x)
	}
	dataV2 := append([]byte("prepended-header-"), dataV1...)
	fileV1 := filepath.Join(tmpDir, "v1.dat")
	fileV2 := filepath.Join(tmpDir, "v2.dat")
	if err := os.WriteFile(fileV1, dataV1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileV2, dataV2, 0o600); err != nil {
		t.Fatal(err)
	}

	putOut, errOut, err := runCLI("put", "--repo", repoDir, fileV1, "sample.dat")
	if err != nil {
		t.Fatalf("put v1 failed: %v\nstdout=%s\nstderr=%s", err, putOut, errOut)
	}
	if !strings.Contains(putOut, "version") {
		t.Fatalf("expected human-readable stats in put output, got:\n%s", putOut)
	}

	if out, errOut, err := runCLI("put", "--repo", repoDir, fileV2, "sample.dat"); err != nil {
		t.Fatalf("put v2 failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}

	// 3. get latest (v2) and explicit --version 1
	outV2 := filepath.Join(tmpDir, "got-v2.dat")
	if out, errOut, err := runCLI("get", "--repo", repoDir, "sample.dat", outV2); err != nil {
		t.Fatalf("get latest failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	gotV2, err := os.ReadFile(outV2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotV2, dataV2) {
		t.Fatal("CLI get latest content mismatch")
	}

	outV1 := filepath.Join(tmpDir, "got-v1.dat")
	if out, errOut, err := runCLI("get", "--repo", repoDir, "--version", "1", "sample.dat", outV1); err != nil {
		t.Fatalf("get --version 1 failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	gotV1, err := os.ReadFile(outV1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotV1, dataV1) {
		t.Fatal("CLI get --version 1 content mismatch")
	}

	// 4. stats (human + --json)
	statsText, errOut, err := runCLI("stats", "--repo", repoDir)
	if err != nil {
		t.Fatalf("stats failed: %v\nstderr=%s", err, errOut)
	}
	if !strings.Contains(statsText, "x") {
		t.Fatalf("expected dedup ratio in stats text, got:\n%s", statsText)
	}

	statsJSON, errOut, err := runCLI("stats", "--repo", repoDir, "--json")
	if err != nil {
		t.Fatalf("stats --json failed: %v\nstderr=%s", err, errOut)
	}
	var st cas.RepoStats
	if err := json.Unmarshal([]byte(statsJSON), &st); err != nil {
		t.Fatalf("invalid stats JSON %q: %v", statsJSON, err)
	}
	if st.Files != 2 || st.UniqueNames != 1 || st.PackCount < 1 || st.DedupRatio <= 1.0 {
		t.Fatalf("unexpected CLI stats: %+v", st)
	}

	// 5. Error paths must return non-zero exit code + stderr message
	if _, errOut, err := runCLI("put", "--repo", repoDir, fileV1, "../escape"); err == nil || strings.TrimSpace(errOut) == "" {
		t.Fatalf("expected error on invalid name, err=%v stderr=%q", err, errOut)
	}
	if _, errOut, err := runCLI("get", "--repo", repoDir, "nonexistent", filepath.Join(tmpDir, "nope")); err == nil || strings.TrimSpace(errOut) == "" {
		t.Fatalf("expected error on missing manifest, err=%v stderr=%q", err, errOut)
	}
}

func TestCLI_ZstdAndCrossDriverInterop(t *testing.T) {
	tmpDir := t.TempDir()
	tursoBin := filepath.Join(tmpDir, "obserp-cas-turso")
	sqliteBin := filepath.Join(tmpDir, "obserp-cas-sqlite")

	if out, err := exec.Command("go", "build", "-o", tursoBin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build turso binary failed: %v\n%s", err, out)
	}
	if out, err := exec.Command("go", "build", "-tags", "cas_sqlite", "-o", sqliteBin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build cas_sqlite binary failed: %v\n%s", err, out)
	}

	execBin := func(bin string, args ...string) (string, string, error) {
		cmd := exec.Command(bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}

	// Verify each binary reports its expected driver.
	repoSQLite := filepath.Join(tmpDir, "repo-sqlite-origin")
	out, errOut, err := execBin(sqliteBin, "init", "--repo", repoSQLite)
	if err != nil || !strings.Contains(out, "driver: sqlite3") {
		t.Fatalf("sqlite init failed: err=%v stdout=%q stderr=%q", err, out, errOut)
	}

	repoTurso := filepath.Join(tmpDir, "repo-turso-origin")
	out, errOut, err = execBin(tursoBin, "init", "--repo", repoTurso)
	if err != nil || !strings.Contains(out, "driver: turso") {
		t.Fatalf("turso init failed: err=%v stdout=%q stderr=%q", err, out, errOut)
	}

	compData := bytes.Repeat([]byte("obserp-cross-driver-zstd-payload-line-0123456789\n"), 4000)
	rawData := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef, 0x42, 0x99, 0x13}, 12000)
	compFile := filepath.Join(tmpDir, "comp.txt")
	rawFile := filepath.Join(tmpDir, "raw.bin")
	if err := os.WriteFile(compFile, compData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rawFile, rawData, 0o600); err != nil {
		t.Fatal(err)
	}

	// Invalid --compress must be rejected.
	if _, errOut, err := execBin(tursoBin, "put", "--repo", repoTurso, "--compress", "lz4", compFile, "bad.txt"); err == nil || !strings.Contains(errOut, "unsupported --compress") {
		t.Fatalf("expected invalid --compress rejection, err=%v stderr=%q", err, errOut)
	}

	// Direction 1: cas_sqlite creates & writes raw + zstd -> tursogo reads, verifies identical Stats, and writes another file -> cas_sqlite reads it back!
	if out, errOut, err := execBin(sqliteBin, "put", "--repo", repoSQLite, "--compress", "zstd", compFile, "docs/comp.txt"); err != nil {
		t.Fatalf("sqlite put zstd failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	if out, errOut, err := execBin(sqliteBin, "put", "--repo", repoSQLite, rawFile, "docs/raw.bin"); err != nil {
		t.Fatalf("sqlite put raw failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}

	getCheck := func(bin, repo, name string, want []byte) {
		t.Helper()
		dst := filepath.Join(tmpDir, filepath.Base(bin)+"-"+strings.ReplaceAll(name, "/", "_"))
		if out, errOut, err := execBin(bin, "get", "--repo", repo, name, dst); err != nil {
			t.Fatalf("%s get %s failed: %v\nstdout=%s\nstderr=%s", filepath.Base(bin), name, err, out, errOut)
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s get %s mismatch: got %d bytes, want %d bytes", filepath.Base(bin), name, len(got), len(want))
		}
	}
	statsOf := func(bin, repo string) cas.RepoStats {
		t.Helper()
		raw, errOut, err := execBin(bin, "stats", "--repo", repo, "--json")
		if err != nil {
			t.Fatalf("%s stats failed: %v\nstderr=%s", filepath.Base(bin), err, errOut)
		}
		var st cas.RepoStats
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			t.Fatalf("%s stats JSON invalid %q: %v", filepath.Base(bin), raw, err)
		}
		return st
	}

	getCheck(tursoBin, repoSQLite, "docs/comp.txt", compData)
	getCheck(tursoBin, repoSQLite, "docs/raw.bin", rawData)
	stSQLite1 := statsOf(sqliteBin, repoSQLite)
	stTurso1 := statsOf(tursoBin, repoSQLite)
	if stSQLite1 != stTurso1 {
		t.Fatalf("cross-driver stats mismatch on sqlite-origin repo:\n  sqlite=%+v\n  turso =%+v", stSQLite1, stTurso1)
	}
	if stSQLite1.StoredBytes >= stSQLite1.LogicalBytes/2 {
		t.Fatalf("expected zstd compression savings in CLI stats: %+v", stSQLite1)
	}

	// Turso writes a new zstd file into the sqlite-origin repo; sqlite reads it back.
	if out, errOut, err := execBin(tursoBin, "put", "--repo", repoSQLite, "--compress", "zstd", compFile, "docs/from-turso.txt"); err != nil {
		t.Fatalf("turso put into sqlite repo failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	getCheck(sqliteBin, repoSQLite, "docs/from-turso.txt", compData)
	if a, b := statsOf(sqliteBin, repoSQLite), statsOf(tursoBin, repoSQLite); a != b {
		t.Fatalf("cross-driver stats mismatch after turso write: sqlite=%+v turso=%+v", a, b)
	}

	// Direction 2: tursogo creates & writes raw + zstd -> cas_sqlite reads & matches Stats identically.
	if out, errOut, err := execBin(tursoBin, "put", "--repo", repoTurso, "--compress", "zstd", compFile, "docs/comp.txt"); err != nil {
		t.Fatalf("turso put zstd failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	if out, errOut, err := execBin(tursoBin, "put", "--repo", repoTurso, rawFile, "docs/raw.bin"); err != nil {
		t.Fatalf("turso put raw failed: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	getCheck(sqliteBin, repoTurso, "docs/comp.txt", compData)
	getCheck(sqliteBin, repoTurso, "docs/raw.bin", rawData)
	if a, b := statsOf(tursoBin, repoTurso), statsOf(sqliteBin, repoTurso); a != b {
		t.Fatalf("cross-driver stats mismatch on turso-origin repo: turso=%+v sqlite=%+v", a, b)
	}
}
