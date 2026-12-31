package bundle

import (
	"context"
	"net"
	"os"
	"testing"
)

func TestDesktopAttachmentRequiresTheProfilesListener(t *testing.T) {
	foreign, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	origin := "http://" + foreign.Addr().String()
	data := t.TempDir()
	ctx := context.Background()
	if OwnsERPListener(ctx, data, origin) {
		t.Fatal("accepted an unrecorded listener")
	}
	if err := writePID(data, os.Getppid()); err != nil {
		t.Fatal(err)
	}
	if OwnsERPListener(ctx, data, origin) {
		t.Fatal("another process owns that socket")
	}
	if err := writePID(data, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if !OwnsERPListener(ctx, data, origin) {
		t.Fatal("rejected recorded current process and loopback socket")
	}
}
