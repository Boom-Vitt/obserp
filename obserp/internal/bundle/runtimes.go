package bundle

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// runtimeProbes are read-only GET requests to the default loopback ports of
// common local model servers. The first probe that answers on a port names it;
// a default port is a hint, not proof of the server's identity.
var runtimeProbes = []struct {
	name string
	port int
	path string
	want string
}{
	{"LM Studio", 1234, "/v1/models", `"data"`},
	{"llama.cpp server", 8080, "/props", `"default_generation_settings"`},
	{"MLX server or other OpenAI-compatible server", 8080, "/v1/models", `"data"`},
}

func loopbackAddress(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

// detectRuntimes never starts a server, sends no body and follows no redirect.
func detectRuntimes(ctx context.Context, address func(port int) string) []string {
	if DirectMLXOnly() {
		return nil
	}
	client := &http.Client{Timeout: 700 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answered := make([]bool, len(runtimeProbes))
	var wg sync.WaitGroup
	for i, probe := range runtimeProbes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := phiguard.NewRequest(ctx, http.MethodGet, "http://"+address(probe.port)+probe.path, nil)
			if err != nil {
				return
			}
			req.Header.Set("X-Obserp-Runtime-Probe", "1")
			res, err := client.Do(req)
			if err != nil {
				return
			}
			defer res.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
			answered[i] = res.StatusCode == http.StatusOK && strings.Contains(string(body), probe.want)
		}()
	}
	wg.Wait()
	found := []string{}
	ports := map[int]bool{}
	for i, probe := range runtimeProbes {
		if answered[i] && !ports[probe.port] {
			ports[probe.port] = true
			found = append(found, probe.name)
		}
	}
	return found
}
