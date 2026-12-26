package clashproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultProbeURL = "https://www.gstatic.com/generate_204"

// NodeLatency represents a single tested Clash subscription node.
type NodeLatency struct {
	Name    string `json:"name"`
	DelayMs int    `json:"delay_ms"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

// Status exposes the live state of the Clash Verge fastest-node selector.
type Status struct {
	Available       bool          `json:"available"`
	Mode            string        `json:"mode"` // "auto" | "manual" | "fallback" | "direct"
	ProxyURL        string        `json:"proxy_url"`
	Group           string        `json:"group"`
	SelectedNode    string        `json:"selected_node"`
	SelectedDelayMs int           `json:"selected_delay_ms"`
	NodeCount       int           `json:"node_count"`
	AliveCount      int           `json:"alive_count"`
	LastProbeAtMs   int64         `json:"last_probe_at_ms"`
	Probing         bool          `json:"probing"`
	LastError       string        `json:"last_error,omitempty"`
	TopNodes        []NodeLatency `json:"top_nodes,omitempty"`
}

// Config configures the Clash Verge Mihomo selector.
type Config struct {
	SocketPath       string
	Group            string
	ProxyURL         string
	FallbackProxyURL string
	ProbeURL         string
	ProbeInterval    time.Duration
}

// Selector talks to Clash Verge's verge-mihomo Unix socket to probe subscription nodes
// and automatically keep the isolated Keeper-Manga group pointed at the fastest healthy node.
type Selector struct {
	cfg        Config
	ctlClient  *http.Client
	proxyTrans *http.Transport

	mu            sync.RWMutex
	available     bool
	mode          string
	activeProxy   string
	selectedNode  string
	selectedDelay int
	manualPinned  bool
	nodeCount     int
	aliveCount    int
	lastProbeAt   time.Time
	probing       bool
	lastError     string
	rankedNodes   []NodeLatency
	failStreak    int
	lastFailover  time.Time
	// failedUntil cools down nodes that recently failed at the transport layer.
	// Without it failover ping-pongs between the two fastest nodes forever.
	failedUntil map[string]time.Time
}

const (
	// failoverCooldown keeps a node that just failed PicACG out of rotation long
	// enough for the periodic generic probe not to immediately restore it.
	failoverCooldown = 10 * time.Minute
	// failoverThrottle bounds how often consecutive upstream failures may rotate
	// the group. Short enough for image storms to escape a bad node quickly.
	failoverThrottle = 15 * time.Second
)

func New(cfg Config) *Selector {
	if cfg.Group == "" {
		cfg.Group = "Keeper-Manga"
	}
	if cfg.ProbeURL == "" {
		cfg.ProbeURL = defaultProbeURL
	}
	if cfg.ProbeInterval <= 0 {
		cfg.ProbeInterval = 15 * time.Minute
	}

	ctlClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", cfg.SocketPath)
			},
			MaxIdleConns:    16,
			IdleConnTimeout: 30 * time.Second,
		},
	}

	s := &Selector{
		cfg:         cfg,
		ctlClient:   ctlClient,
		mode:        "auto",
		activeProxy: cfg.ProxyURL,
		failedUntil: make(map[string]time.Time),
	}
	s.proxyTrans = &http.Transport{
		Proxy:                 s.resolveProxyURL,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   12 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return s
}

func (s *Selector) resolveProxyURL(_ *http.Request) (*url.URL, error) {
	s.mu.RLock()
	raw := s.activeProxy
	s.mu.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	return url.Parse(raw)
}

// HTTPClient returns an HTTP client routed through the active Clash Verge isolated listener.
func (s *Selector) HTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	return &http.Client{
		Transport: s.proxyTrans,
		Timeout:   timeout,
	}
}

// Start runs an immediate background probe and periodic refresh until ctx is cancelled.
func (s *Selector) Start(ctx context.Context) {
	go func() {
		probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		if _, err := s.ProbeAndSelectFastest(probeCtx, ""); err != nil {
			log.Printf("[manga/clashproxy] initial probe note: %v", err)
		}
		cancel()

		ticker := time.NewTicker(s.cfg.ProbeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.mu.RLock()
				pinned := s.manualPinned
				s.mu.RUnlock()
				if pinned {
					continue
				}
				pCtx, pCancel := context.WithTimeout(ctx, 25*time.Second)
				if _, err := s.ProbeAndSelectFastest(pCtx, ""); err != nil {
					log.Printf("[manga/clashproxy] periodic probe note: %v", err)
				}
				pCancel()
			}
		}
	}()
}

// ReportResult records upstream transport outcomes; 3 consecutive failures trigger auto-failover.
func (s *Selector) ReportResult(success bool) {
	s.mu.Lock()
	if success {
		s.failStreak = 0
		s.mu.Unlock()
		return
	}
	s.failStreak++
	shouldFailover := s.failStreak >= 3 && !s.probing && time.Since(s.lastFailover) > failoverThrottle
	if shouldFailover {
		s.failStreak = 0
		s.lastFailover = time.Now()
	}
	s.mu.Unlock()

	if shouldFailover {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := s.failoverToNext(ctx); err != nil {
				log.Printf("[manga/clashproxy] failover failed: %v", err)
			}
		}()
	}
}

func (s *Selector) failoverToNext(ctx context.Context) error {
	s.mu.Lock()
	current := s.selectedNode
	ranked := append([]NodeLatency(nil), s.rankedNodes...)
	if current != "" {
		// The node just failed real traffic (not just the generic probe URL):
		// keep it out of rotation so the next failure moves on to a fresh node.
		s.failedUntil[current] = time.Now().Add(failoverCooldown)
	}
	s.mu.Unlock()

	// Fast path: switch immediately to the next alive candidate from the last
	// probe that is neither the current node nor cooling down after a failure.
	now := time.Now()
	for _, cand := range ranked {
		if !cand.OK || cand.Name == current {
			continue
		}
		s.mu.RLock()
		cooled := now.Before(s.failedUntil[cand.Name])
		s.mu.RUnlock()
		if cooled {
			continue
		}
		if err := s.selectMihomoNode(ctx, cand.Name); err != nil {
			continue
		}
		s.mu.Lock()
		s.selectedNode = cand.Name
		s.selectedDelay = cand.DelayMs
		s.manualPinned = false
		s.mode = "auto"
		s.mu.Unlock()
		s.proxyTrans.CloseIdleConnections()
		log.Printf("[manga/clashproxy] failover switched %s -> %s (%dms)", current, cand.Name, cand.DelayMs)
		return nil
	}

	// No usable candidate left (all alive nodes are current or cooled down):
	// clear the cooldowns and re-probe from scratch.
	s.mu.Lock()
	s.failedUntil = make(map[string]time.Time)
	s.mu.Unlock()
	_, err := s.ProbeAndSelectFastest(ctx, "")
	return err
}

// Status returns a snapshot of the selector state.
func (s *Selector) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	topN := len(s.rankedNodes)
	if topN > 20 {
		topN = 20
	}
	top := make([]NodeLatency, topN)
	copy(top, s.rankedNodes[:topN])
	var lastMs int64
	if !s.lastProbeAt.IsZero() {
		lastMs = s.lastProbeAt.UnixMilli()
	}
	return Status{
		Available:       s.available,
		Mode:            s.mode,
		ProxyURL:        s.activeProxy,
		Group:           s.cfg.Group,
		SelectedNode:    s.selectedNode,
		SelectedDelayMs: s.selectedDelay,
		NodeCount:       s.nodeCount,
		AliveCount:      s.aliveCount,
		LastProbeAtMs:   lastMs,
		Probing:         s.probing,
		LastError:       s.lastError,
		TopNodes:        top,
	}
}

// SelectNode manually pins a specific Clash node (or "auto" to resume automatic fastest selection).
func (s *Selector) SelectNode(ctx context.Context, nodeName string) (Status, error) {
	nodeName = strings.TrimSpace(nodeName)
	if nodeName == "" || strings.EqualFold(nodeName, "auto") {
		s.mu.Lock()
		s.manualPinned = false
		s.mode = "auto"
		s.mu.Unlock()
		return s.ProbeAndSelectFastest(ctx, "")
	}
	if err := s.selectMihomoNode(ctx, nodeName); err != nil {
		return s.Status(), err
	}
	delay := 0
	s.mu.RLock()
	prevSelected := s.selectedNode
	for _, n := range s.rankedNodes {
		if n.Name == nodeName && n.OK {
			delay = n.DelayMs
			break
		}
	}
	s.mu.RUnlock()
	s.mu.Lock()
	s.selectedNode = nodeName
	s.selectedDelay = delay
	s.manualPinned = true
	s.mode = "manual"
	s.available = true
	s.lastError = ""
	s.mu.Unlock()
	if prevSelected != nodeName {
		s.proxyTrans.CloseIdleConnections()
	}
	return s.Status(), nil
}

// ProbeAndSelectFastest benchmarks all subscription nodes in Keeper-Manga via Mihomo
// and selects the node with the lowest real latency.
func (s *Selector) ProbeAndSelectFastest(ctx context.Context, probeURL string) (Status, error) {
	if strings.TrimSpace(probeURL) == "" {
		probeURL = s.cfg.ProbeURL
	}

	s.mu.Lock()
	if s.probing {
		s.mu.Unlock()
		return s.Status(), nil
	}
	s.probing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.probing = false
		s.mu.Unlock()
	}()

	// Verify which proxy port is reachable on loopback.
	activeProxy := s.detectReachableProxy()

	if s.cfg.SocketPath == "" {
		s.setUnavailable(activeProxy, "mihomo_socket not configured")
		return s.Status(), errors.New("mihomo_socket not configured")
	}

	nodes, currentNow, err := s.fetchGroupNodes(ctx)
	if err != nil {
		s.setUnavailable(activeProxy, err.Error())
		return s.Status(), err
	}

	results := s.probeNodesConcurrent(ctx, nodes, probeURL, 8)
	sort.Slice(results, func(i, j int) bool {
		if results[i].OK != results[j].OK {
			return results[i].OK
		}
		if results[i].DelayMs != results[j].DelayMs {
			return results[i].DelayMs < results[j].DelayMs
		}
		return results[i].Name < results[j].Name
	})

	alive := 0
	fastestIdx := -1
	fallbackIdx := -1
	now := time.Now()
	s.mu.RLock()
	failedUntil := make(map[string]time.Time, len(s.failedUntil))
	for name, until := range s.failedUntil {
		failedUntil[name] = until
	}
	prevSelected := s.selectedNode
	prevProxy := s.activeProxy
	s.mu.RUnlock()
	for i := range results {
		if !results[i].OK {
			continue
		}
		alive++
		if fallbackIdx < 0 {
			fallbackIdx = i
		}
		if fastestIdx < 0 {
			// Prefer the fastest healthy node that has not recently failed real
			// traffic; a generic gstatic probe must not restore a broken node.
			if until, cooled := failedUntil[results[i].Name]; !cooled || !now.Before(until) {
				fastestIdx = i
			}
		}
	}
	if fastestIdx < 0 {
		// Every healthy node is cooling down: fall back to the fastest overall.
		fastestIdx = fallbackIdx
	}

	selected := currentNow
	selectedDelay := 0
	var selectErr string
	if fastestIdx >= 0 {
		fastest := &results[fastestIdx]
		if err := s.selectMihomoNode(ctx, fastest.Name); err != nil {
			selectErr = err.Error()
		} else {
			selected = fastest.Name
			selectedDelay = fastest.DelayMs
		}
	} else {
		selectErr = "no healthy Clash nodes responded to latency probe"
	}

	s.mu.Lock()
	s.available = true
	s.activeProxy = activeProxy
	if activeProxy == s.cfg.ProxyURL {
		s.mode = "auto"
	} else if activeProxy != "" {
		s.mode = "fallback"
	} else {
		s.mode = "direct"
	}
	s.selectedNode = selected
	s.selectedDelay = selectedDelay
	s.manualPinned = false
	s.nodeCount = len(nodes)
	s.aliveCount = alive
	s.lastProbeAt = time.Now()
	s.rankedNodes = results
	s.lastError = selectErr
	s.mu.Unlock()

	if selected != prevSelected || activeProxy != prevProxy {
		// The active egress changed: existing CONNECT/keep-alive tunnels are pinned
		// to the previous node and must not be reused.
		s.proxyTrans.CloseIdleConnections()
	}

	if fastestIdx >= 0 {
		log.Printf("[manga/clashproxy] selected fastest node=%q delay=%dms (%d/%d alive, proxy=%s)",
			selected, selectedDelay, alive, len(nodes), activeProxy)
	}
	return s.Status(), nil
}

func (s *Selector) setUnavailable(activeProxy, reason string) {
	mode := "direct"
	if activeProxy != "" {
		mode = "fallback"
	}
	s.mu.Lock()
	s.available = false
	s.activeProxy = activeProxy
	s.mode = mode
	s.lastError = reason
	s.lastProbeAt = time.Now()
	s.mu.Unlock()
}

func (s *Selector) detectReachableProxy() string {
	for _, candidate := range []string{s.cfg.ProxyURL, s.cfg.FallbackProxyURL} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" {
			continue
		}
		conn, err := net.DialTimeout("tcp", u.Host, 400*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return candidate
		}
	}
	return ""
}

func (s *Selector) fetchGroupNodes(ctx context.Context) ([]string, string, error) {
	endpoint := "http://localhost/proxies/" + url.PathEscape(s.cfg.Group)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := s.ctlClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("mihomo socket query: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", fmt.Errorf("mihomo group %q HTTP %d: %s", s.cfg.Group, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Now string   `json:"now"`
		All []string `json:"all"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, "", err
	}
	filtered := make([]string, 0, len(payload.All))
	for _, name := range payload.All {
		if isMetaOrInfoNode(name) {
			continue
		}
		filtered = append(filtered, name)
	}
	return filtered, payload.Now, nil
}

func isMetaOrInfoNode(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	switch trimmed {
	case "DIRECT", "REJECT", "PASS", "COMPATIBLE", "自动选择", "节点选择", "GLOBAL":
		return true
	}
	for _, kw := range []string{"剩余流量", "套餐到期", "重置", "到期时间", "官网"} {
		if strings.Contains(trimmed, kw) {
			return true
		}
	}
	return false
}

func (s *Selector) probeNodesConcurrent(ctx context.Context, nodes []string, probeURL string, concurrency int) []NodeLatency {
	if len(nodes) == 0 {
		return nil
	}
	if concurrency <= 0 {
		concurrency = 8
	}
	results := make([]NodeLatency, len(nodes))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, name := range nodes {
		wg.Add(1)
		go func(idx int, nodeName string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[idx] = NodeLatency{Name: nodeName, OK: false, Error: "cancelled"}
				return
			}
			defer func() { <-sem }()

			delay, err := s.probeSingleNode(ctx, nodeName, probeURL)
			if err != nil {
				results[idx] = NodeLatency{Name: nodeName, OK: false, Error: err.Error()}
			} else {
				results[idx] = NodeLatency{Name: nodeName, DelayMs: delay, OK: true}
			}
		}(i, name)
	}
	wg.Wait()
	return results
}

func (s *Selector) probeSingleNode(ctx context.Context, nodeName, probeURL string) (int, error) {
	u := fmt.Sprintf("http://localhost/proxies/%s/delay?timeout=4500&url=%s",
		url.PathEscape(nodeName),
		url.QueryEscape(probeURL),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	resp, err := s.ctlClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Delay int `json:"delay"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, err
	}
	if payload.Delay <= 0 {
		return 0, errors.New("zero delay")
	}
	return payload.Delay, nil
}

func (s *Selector) selectMihomoNode(ctx context.Context, nodeName string) error {
	endpoint := "http://localhost/proxies/" + url.PathEscape(s.cfg.Group)
	raw, _ := json.Marshal(map[string]string{"name": nodeName})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.ctlClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("select node %q HTTP %d: %s", nodeName, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
