package networkcollector

import (
	"context"
	"encoding/binary"
	"go/parser"
	"go/token"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCollectorNeverImportsExec(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			if strings.Trim(imp.Path.Value, `"`) == "os/exec" {
				t.Fatalf("production file %s must not import os/exec", filepath.Base(name))
			}
		}
	}
}

func TestParseProcNetTCP(t *testing.T) {
	// 0100007F == 127.0.0.1 in little-endian u32; 0B00007F == 127.0.0.11; port 01BB == 443.
	proc4 := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 0100007F:C350 146433C6:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 55501 1 00000000",
		"   1: 0100007F:0C1C 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 55502 1 00000000",
		"   2: 0B00007F:C351 146433C6:01BB 01 00000000:00000000 00:00000000 00000000     0        0 55503 1 00000000",
	}, "\n")
	v4, err := parseProcNetTCP([]byte(proc4), false, 1000)
	if err != nil || len(v4) != 1 || v4[0].Inode != 55501 || v4[0].LocalAddr.String() != "127.0.0.1" || v4[0].RemoteAddr.String() != "198.51.100.20" || v4[0].RemotePort != 443 {
		t.Fatalf("unexpected Linux v4 parse: err=%v socks=%+v", err, v4)
	}

	// ::1 in Linux /proc/net/tcp6 is 00000000000000000000000001000000
	proc6 := strings.Join([]string{
		"  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000000000000000000001000000:C352 B80D0120000000000000000002000000:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 55509 1 00000000",
	}, "\n")
	v6, err := parseProcNetTCP([]byte(proc6), true, 1000)
	if err != nil || len(v6) != 1 || v6[0].LocalAddr.String() != "::1" || v6[0].RemoteAddr.String() != "2001:db8::2" {
		t.Fatalf("unexpected Linux v6 parse: err=%v socks=%+v", err, v6)
	}

	report := buildProcReport(append(v4, v6...), map[uint64]procOwner{
		55501: {PID: 101, Process: "obserpd"},
		55509: {PID: 102, Process: "llama-server"},
	}, captureTime)
	if len(report.Observations) != 2 || report.Observations[0].Process != "obserpd" || report.Observations[1].Process != "llama-server" {
		t.Fatalf("unexpected Linux report: %+v", report)
	}
}

func TestParseWindowsTCPTables(t *testing.T) {
	// Two IPv4 rows: row 0 ESTABLISHED (5) owned by pid 777; row 1 LISTEN (2) skipped; row 2 ACCESS DENIED pid skipped.
	buf4 := make([]byte, 4+3*24)
	binary.LittleEndian.PutUint32(buf4[0:4], 3)
	r0 := buf4[4 : 4+24]
	binary.LittleEndian.PutUint32(r0[0:4], mibTCPStateEstab)
	copy(r0[4:8], []byte{192, 0, 2, 10})
	binary.BigEndian.PutUint16(r0[8:10], 50123)
	copy(r0[12:16], []byte{198, 51, 100, 20})
	binary.BigEndian.PutUint16(r0[16:18], 443)
	binary.LittleEndian.PutUint32(r0[20:24], 777)

	r1 := buf4[4+24 : 4+48]
	binary.LittleEndian.PutUint32(r1[0:4], 2) // LISTEN
	copy(r1[4:8], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(r1[8:10], 3100)
	copy(r1[12:16], []byte{0, 0, 0, 0})
	binary.BigEndian.PutUint16(r1[16:18], 1)
	binary.LittleEndian.PutUint32(r1[20:24], 777)

	r2 := buf4[4+48 : 4+72]
	binary.LittleEndian.PutUint32(r2[0:4], mibTCPStateEstab)
	copy(r2[4:8], []byte{192, 0, 2, 10})
	binary.BigEndian.PutUint16(r2[8:10], 50124)
	copy(r2[12:16], []byte{198, 51, 100, 20})
	binary.BigEndian.PutUint16(r2[16:18], 443)
	binary.LittleEndian.PutUint32(r2[20:24], 888) // foreign user PID

	// One IPv6 ESTABLISHED row for pid 777.
	buf6 := make([]byte, 4+56)
	binary.LittleEndian.PutUint32(buf6[0:4], 1)
	r6 := buf6[4 : 4+56]
	l6 := netip.MustParseAddr("::1").As16()
	r6Addr := netip.MustParseAddr("2001:db8::5").As16()
	copy(r6[0:16], l6[:])
	binary.BigEndian.PutUint16(r6[20:22], 50125)
	copy(r6[24:40], r6Addr[:])
	binary.BigEndian.PutUint16(r6[44:46], 8443)
	binary.LittleEndian.PutUint32(r6[48:52], mibTCPStateEstab)
	binary.LittleEndian.PutUint32(r6[52:56], 777)

	report := newEmptyReport(captureTime)
	seen := make(map[string]struct{})
	lookup := func(pid int) (string, bool) {
		if pid == 777 {
			return "obserp.exe", true
		}
		return "", false
	}
	if err := appendWindowsTCP4Table(buf4, lookup, &report, seen); err != nil {
		t.Fatalf("appendWindowsTCP4Table failed: %v", err)
	}
	if err := appendWindowsTCP6Table(buf6, lookup, &report, seen); err != nil {
		t.Fatalf("appendWindowsTCP6Table failed: %v", err)
	}
	if len(report.Observations) != 2 || report.Observations[0].Process != "obserp.exe" || report.Observations[1].RemoteAddress != "2001:db8::5" {
		t.Fatalf("unexpected Windows report: %+v", report)
	}
}

func TestDarwinNativeCollectorLive(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin native socket test")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()
	server := <-accepted
	if server != nil {
		defer server.Close()
	}

	localPort := uint16(client.LocalAddr().(*net.TCPAddr).Port)
	remotePort := uint16(ln.Addr().(*net.TCPAddr).Port)
	myPID := os.Getpid()

	start := time.Now()
	report, err := collect(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("native collect failed: %v", err)
	}
	t.Logf("native darwin zero-fork collect took %s (%d observations)", elapsed, len(report.Observations))

	found := false
	for _, obs := range report.Observations {
		if obs.PID == myPID && obs.LocalPort == localPort && obs.RemotePort == remotePort {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("native darwin collector did not observe ephemeral socket pid=%d %d->%d (total=%d)", myPID, localPort, remotePort, len(report.Observations))
	}
}
