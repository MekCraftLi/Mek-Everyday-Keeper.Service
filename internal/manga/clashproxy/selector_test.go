package clashproxy

import (
	"context"
	"encoding/json"
	"fmt"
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

// newFailoverTestSelector wires a selector to a fake mihomo socket with three
// healthy nodes ordered 日本01 < 日本02 < 日本03 by latency.
func newFailoverTestSelector(t *testing.T) (*Selector, *string) {
	t.Helper()
	// Abstract sockets avoid the ~104 byte sun_path limit that t.TempDir() paths
	// can exceed under long scratch directories.
	sock := fmt.Sprintf("@clashproxy-%d", time.Now().UnixNano())
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	selected := "自动选择"
	delays := map[string]int{
		"日本01": 40,
		"日本02": 60,
		"日本03": 90,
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
			"all": []string{"自动选择", "日本01", "日本02", "日本03", "DIRECT"},
		})
	})

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })

	sel := New(Config{
		SocketPath:    sock,
		Group:         "Keeper-Manga",
		ProbeInterval: time.Hour,
	})
	return sel, &selected
}

// TestFailoverAdvancesThroughRankedNodesWithoutPingPong pins the PicACG regression:
// repeated failures must walk 日本01 → 日本02 → 日本03 instead of bouncing between
// the top two nodes forever.
func TestFailoverAdvancesThroughRankedNodesWithoutPingPong(t *testing.T) {
	sel, _ := newFailoverTestSelector(t)

	st, err := sel.ProbeAndSelectFastest(context.Background(), "")
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if st.SelectedNode != "日本01" {
		t.Fatalf("expected fastest 日本01, got %q", st.SelectedNode)
	}

	for _, want := range []string{"日本02", "日本03"} {
		if err := sel.failoverToNext(context.Background()); err != nil {
			t.Fatalf("failover: %v", err)
		}
		if got := sel.Status().SelectedNode; got != want {
			t.Fatalf("expected failover to advance to %s, got %s", want, got)
		}
	}

	sel.mu.RLock()
	failed := map[string]time.Time{}
	for name, until := range sel.failedUntil {
		failed[name] = until
	}
	sel.mu.RUnlock()
	for _, name := range []string{"日本01", "日本02"} {
		until, ok := failed[name]
		if !ok || !until.After(time.Now()) {
			t.Fatalf("expected %s to be cooling down, got %#v", name, failed)
		}
	}
	if _, ok := failed["日本03"]; ok {
		t.Fatalf("the newly selected node must not be marked as failed: %#v", failed)
	}
}

// TestFailoverClearsCooldownsWhenAllNodesCooled covers the last-resort branch:
// once every alive node has failed, cooldowns reset and a fresh probe runs.
func TestFailoverClearsCooldownsWhenAllNodesCooled(t *testing.T) {
	sel, _ := newFailoverTestSelector(t)
	if _, err := sel.ProbeAndSelectFastest(context.Background(), ""); err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := sel.failoverToNext(context.Background()); err != nil {
			t.Fatalf("failover %d: %v", i, err)
		}
	}
	if got := sel.Status().SelectedNode; got != "日本01" {
		t.Fatalf("expected a fresh probe to restore the fastest node 日本01, got %s", got)
	}
	sel.mu.RLock()
	remaining := len(sel.failedUntil)
	sel.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("expected cooldowns to be cleared, %d entries remain", remaining)
	}
}

// TestProbeAndSelectFastestSkipsCooledDownNode ensures the periodic gstatic probe
// does not blindly restore a node that just failed PicACG traffic.
func TestProbeAndSelectFastestSkipsCooledDownNode(t *testing.T) {
	sel, _ := newFailoverTestSelector(t)
	if _, err := sel.ProbeAndSelectFastest(context.Background(), ""); err != nil {
		t.Fatalf("initial probe failed: %v", err)
	}
	sel.mu.Lock()
	sel.failedUntil["日本01"] = time.Now().Add(failoverCooldown)
	sel.mu.Unlock()

	st, err := sel.ProbeAndSelectFastest(context.Background(), "")
	if err != nil {
		t.Fatalf("second probe failed: %v", err)
	}
	if st.SelectedNode != "日本02" {
		t.Fatalf("expected cooled-down 日本01 to be skipped in favor of 日本02, got %s", st.SelectedNode)
	}
}
