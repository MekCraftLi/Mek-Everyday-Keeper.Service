package clashproxy

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSelectorProbesAndPicksFastestNode(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "mihomo.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	var mu sync.Mutex
	selected := "自动选择"
	delays := map[string]int{
		"日本01":  145,
		"新加坡03": 52,
		"香港02":  88,
		"美国01":  0, // fails
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/proxies/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/proxies/")
		if strings.HasSuffix(rest, "/delay") {
			name, _ := url.PathUnescape(strings.TrimSuffix(rest, "/delay"))
			d := delays[name]
			if d <= 0 {
				http.Error(w, "timeout", http.StatusGatewayTimeout)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"delay": d})
			return
		}
		name, _ := url.PathUnescape(rest)
		if name != "Keeper-Manga" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPut {
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			selected = body.Name
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mu.Lock()
		cur := selected
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"now": cur,
			"all": []string{"自动选择", "日本01", "新加坡03", "香港02", "美国01", "剩余流量: 99GB", "DIRECT"},
		})
	})

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	sel := New(Config{
		SocketPath:    sock,
		Group:         "Keeper-Manga",
		ProbeInterval: time.Hour,
	})
	st, err := sel.ProbeAndSelectFastest(context.Background(), "")
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if !st.Available {
		t.Fatalf("expected available=true")
	}
	if st.SelectedNode != "新加坡03" || st.SelectedDelayMs != 52 {
		t.Fatalf("expected 新加坡03 (52ms), got %q (%dms)", st.SelectedNode, st.SelectedDelayMs)
	}
	if st.NodeCount != 4 || st.AliveCount != 3 {
		t.Fatalf("expected 3/4 alive, got %d/%d", st.AliveCount, st.NodeCount)
	}

	// Verify manual pin works
	st2, err := sel.SelectNode(context.Background(), "香港02")
	if err != nil {
		t.Fatalf("manual select failed: %v", err)
	}
	if st2.SelectedNode != "香港02" || st2.Mode != "manual" {
		t.Fatalf("expected manual pin 香港02, got %q mode=%s", st2.SelectedNode, st2.Mode)
	}
}
