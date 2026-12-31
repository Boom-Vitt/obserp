package bundle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDirectDiscoveryNeverContactsModelPorts(t *testing.T) {
	directMLXOnly.Store(true)
	defer directMLXOnly.Store(false)
	forbid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("model probe %s", r.URL.Path) }))
	defer forbid.Close()
	if got := detectRuntimes(context.Background(), func(port int) string {
		t.Errorf("attempt to resolve runtime port %d", port)
		return forbid.Listener.Addr().String()
	}); len(got) != 0 {
		t.Fatal(got)
	}
	runtimes, err := startModelRuntimes(Layout{})
	if err != nil {
		t.Fatal(err)
	}
	defer runtimes.Close()
	if len(runtimes.proxies) != 0 {
		t.Fatal("registered an inference proxy")
	}
}
