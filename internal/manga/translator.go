package manga

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
)

const (
	translatorDefaultPython   = "python3"
	translatorDefaultScript   = "/opt/manga-translator/translate_title.py"
	translatorDefaultBaseURL  = "https://opencode.ai/zen/go/v1"
	translatorDefaultModel    = "deepseek-v4.1-flash"
	translatorFallbackRelPath = "tools/manga-translator/translate_title.py"

	// translatorConcurrency bounds how many python processes may run at once.
	translatorConcurrency = 3
	// translatorTimeout caps one title; the script itself budgets ~29s of work.
	translatorTimeout = 45 * time.Second
)

// TitleTranslator turns a single ACG manga title into Chinese by running the bundled
// Python script (tools/manga-translator/translate_title.py).
//
// The script is started lazily in its warm “--serve“ NDJSON mode and kept alive so
// consecutive titles reuse the Python interpreter, prompt profile and LLM keep-alive
// connection. A worker that dies mid-request is killed and respawned; scripts without
// “--serve“ support (custom/test doubles) transparently fall back to one-shot mode.
// Nothing is cached: every title is translated fresh, no database or state files.
type TitleTranslator struct {
	pythonBin  string
	scriptPath string
	apiKey     string
	baseURL    string
	model      string
	proxyURL   string

	sem     chan struct{}
	timeout time.Duration

	// scriptOverride is a test seam: when set it bypasses on-disk script resolution.
	scriptOverride string
	// singleShot forces one-shot mode even if the script supports --serve (tests).
	singleShot bool

	workerMu         sync.Mutex
	worker           *translatorWorker
	serveUnsupported bool
}

// translatorWorker is one warm “translate_title.py --serve“ process.
type translatorWorker struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan []byte
	stderr *tailBuffer
	served int
}

// tailBuffer keeps the last few KiB of a child's stderr for diagnostics without
// unbounded growth or blocking the process when it logs a lot.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.buf.Write(p)
	if b.buf.Len() > 8192 {
		data := b.buf.Bytes()
		tail := append([]byte(nil), data[len(data)-4096:]...)
		b.buf.Reset()
		_, _ = b.buf.Write(tail)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// NewTitleTranslator builds a translator from the manga section of the service config.
func NewTitleTranslator(cfg config.MangaConfig) *TitleTranslator {
	apiKey := strings.TrimSpace(cfg.TranslateAPIKey)
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("OPENCODE_GO_API_KEY"))
	}
	t := &TitleTranslator{
		pythonBin:  strings.TrimSpace(cfg.TranslatePython),
		scriptPath: strings.TrimSpace(cfg.TranslateScript),
		apiKey:     apiKey,
		baseURL:    strings.TrimSpace(cfg.TranslateBaseURL),
		model:      strings.TrimSpace(cfg.TranslateModel),
		proxyURL:   strings.TrimSpace(cfg.TranslateProxyURL),
		sem:        make(chan struct{}, translatorConcurrency),
		timeout:    translatorTimeout,
	}
	if t.pythonBin == "" {
		t.pythonBin = translatorDefaultPython
	}
	if t.scriptPath == "" {
		t.scriptPath = translatorDefaultScript
	}
	if t.baseURL == "" {
		t.baseURL = translatorDefaultBaseURL
	}
	if t.model == "" {
		t.model = translatorDefaultModel
	}
	// An empty proxyURL is meaningful: it disables the wiki-lookup proxy in the script.
	return t
}

// Enabled reports whether translation can run at all: an API key is configured and both
// the interpreter and the script are reachable on this host.
func (t *TitleTranslator) Enabled() bool {
	if t == nil || t.apiKey == "" {
		return false
	}
	if _, err := exec.LookPath(t.pythonBin); err != nil {
		return false
	}
	_, err := t.resolveScript()
	return err == nil
}

// ScriptPath returns the resolved script path, or "" when nothing is found on disk.
func (t *TitleTranslator) ScriptPath() string {
	if t == nil {
		return ""
	}
	path, err := t.resolveScript()
	if err != nil {
		return ""
	}
	return path
}

// resolveScript prefers the configured path and falls back to the in-repo copy relative
// to the working directory or the executable directory (local `go run` / `make build`).
func (t *TitleTranslator) resolveScript() (string, error) {
	if t.scriptOverride != "" {
		return t.scriptOverride, nil
	}
	rel := filepath.FromSlash(translatorFallbackRelPath)
	var candidates []string
	if t.scriptPath != "" {
		candidates = append(candidates, t.scriptPath)
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, rel))
		// Walk up from the working directory so `go run ./cmd/...` and `go test`
		// (cwd = internal/manga) still find the checked-in copy under src/service.
		dir := cwd
		for i := 0; i < 6; i++ {
			candidates = append(candidates, filepath.Join(dir, rel))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, rel), filepath.Join(dir, "..", rel))
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		candidate = filepath.Clean(candidate)
		if _, dup := seen[candidate]; dup {
			continue
		}
		seen[candidate] = struct{}{}
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("manga title translator script not found (configured %q, fallback %q)", t.scriptPath, translatorFallbackRelPath)
}

// translatorOutput mirrors the script's stdout JSON contract.
type translatorOutput struct {
	OK         bool   `json:"ok"`
	Title      string `json:"title"`
	Translated string `json:"translated"`
	Error      string `json:"error"`
}

// TranslateTitle translates one title. The returned string is the translated title as
// produced by the script; nothing is cached or written anywhere.
func (t *TitleTranslator) TranslateTitle(ctx context.Context, title string) (string, error) {
	if t == nil {
		return "", errors.New("manga title translator is not configured")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return "", errors.New("title is required")
	}
	if t.apiKey == "" {
		return "", errors.New("manga title translator API key is not configured")
	}
	script, err := t.resolveScript()
	if err != nil {
		return "", err
	}

	// Bound concurrent translations instead of blocking unboundedly.
	select {
	case t.sem <- struct{}{}:
		defer func() { <-t.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	// Always bound the work: WithTimeout keeps the earlier of the two deadlines,
	// so a request-level deadline still wins when it is shorter.
	timeout := t.timeout
	if timeout <= 0 {
		timeout = translatorTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	translated, handled, err := t.translateWithWorker(runCtx, script, title)
	if handled {
		if err != nil {
			return "", t.mapRunError(runCtx, err, timeout)
		}
		return translated, nil
	}
	if err != nil {
		return "", t.mapRunError(runCtx, err, timeout)
	}

	// The script does not support --serve: use the original one-shot protocol.
	out, err := t.translateOnce(runCtx, script, title)
	if err != nil {
		return "", t.mapRunError(runCtx, err, timeout)
	}
	return out, nil
}

// Close terminates the warm worker, if any. Safe to call multiple times.
func (t *TitleTranslator) Close() {
	if t == nil {
		return
	}
	t.workerMu.Lock()
	defer t.workerMu.Unlock()
	t.resetWorkerLocked()
}

// translateWithWorker runs a request through the persistent --serve worker.
// handled=false with a nil error means serve mode is unavailable and the caller
// should use the one-shot protocol.
func (t *TitleTranslator) translateWithWorker(ctx context.Context, script, title string) (string, bool, error) {
	payload, err := json.Marshal(map[string]string{"text": title, "to": "zh"})
	if err != nil {
		return "", true, err
	}

	t.workerMu.Lock()
	defer t.workerMu.Unlock()
	if t.singleShot || t.serveUnsupported {
		return "", false, nil
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		w, err := t.ensureWorkerLocked(script)
		if err != nil {
			lastErr = err
			break
		}
		servedBefore := w.served
		line, err := w.request(ctx, payload)
		if err != nil {
			lastErr = err
			t.resetWorkerLocked()
			if runErr := ctx.Err(); runErr != nil {
				// Caller deadline/cancel: the stuck worker was killed; never
				// retry inside this request or fall through to one-shot.
				return "", true, runErr
			}
			if errors.Is(err, io.EOF) && servedBefore == 0 {
				// A brand-new worker exited without answering: the script
				// likely does not understand --serve. Retry once, then fall
				// back to one-shot mode permanently.
				continue
			}
			// Warm worker died mid-request: respawn and retry once.
			continue
		}
		w.served++

		out, parseErr := parseTranslatorOutput(line)
		if parseErr != nil {
			// Unparseable output means the worker desynchronised; drop it and
			// try a fresh one (or fall back to one-shot after the loop).
			lastErr = parseErr
			t.resetWorkerLocked()
			continue
		}
		if !out.OK {
			msg := strings.TrimSpace(out.Error)
			if msg == "" {
				msg = "manga title translation failed"
			}
			return "", true, errors.New(msg)
		}
		translated := strings.TrimSpace(out.Translated)
		if translated == "" {
			return "", true, errors.New("manga title translator returned an empty title")
		}
		return translated, true, nil
	}

	if lastErr == nil {
		lastErr = errors.New("manga title translator worker unavailable")
	}
	// Two worker attempts failed (script lacks --serve, keeps crashing, or emits
	// garbage). Disable serve mode and let the caller fall back to the proven
	// one-shot protocol instead of failing the request outright.
	log.Printf("[manga/translator] serve worker unavailable, falling back to one-shot: %v", lastErr)
	t.serveUnsupported = true
	return "", false, nil
}

// ensureWorkerLocked returns the live worker, starting one if needed.
func (t *TitleTranslator) ensureWorkerLocked(script string) (*translatorWorker, error) {
	if t.worker != nil {
		return t.worker, nil
	}
	cmd := exec.Command(t.pythonBin, script, "--serve")
	cmd.Env = t.childEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}

	w := &translatorWorker{
		cmd:    cmd,
		stdin:  stdin,
		lines:  make(chan []byte, 1),
		stderr: &tailBuffer{},
	}
	go func() {
		reader := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				w.lines <- trimmed
			}
			if err != nil {
				close(w.lines)
				return
			}
		}
	}()
	go func() {
		_, _ = io.Copy(w.stderr, stderr)
	}()

	t.worker = w
	return w, nil
}

// resetWorkerLocked kills and forgets the worker. The next request respawns it.
func (t *TitleTranslator) resetWorkerLocked() {
	w := t.worker
	t.worker = nil
	if w == nil {
		return
	}
	_ = w.stdin.Close()
	if w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
	}
	go func() {
		_ = w.cmd.Wait()
		// Drain so a blocked stdout reader can observe EOF and exit.
		for range w.lines {
		}
	}()
}

// request sends one NDJSON line and waits for one response line or ctx cancellation.
func (w *translatorWorker) request(ctx context.Context, payload []byte) ([]byte, error) {
	if _, err := w.stdin.Write(append(payload, '\n')); err != nil {
		return nil, err
	}
	select {
	case line, ok := <-w.lines:
		if !ok {
			return nil, io.EOF
		}
		return line, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// translateOnce is the single-shot fallback used by scripts without --serve support.
func (t *TitleTranslator) translateOnce(runCtx context.Context, script, title string) (string, error) {
	payload, err := json.Marshal(map[string]string{"text": title, "to": "zh"})
	if err != nil {
		return "", err
	}

	cmd := exec.CommandContext(runCtx, t.pythonBin, script)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = t.childEnv()

	runErr := cmd.Run()

	out, parseErr := parseTranslatorOutput(stdout.Bytes())
	if parseErr == nil {
		if !out.OK {
			msg := strings.TrimSpace(out.Error)
			if msg == "" {
				msg = "manga title translation failed"
			}
			return "", errors.New(msg)
		}
		translated := strings.TrimSpace(out.Translated)
		if translated == "" {
			return "", errors.New("manga title translator returned an empty title")
		}
		return translated, nil
	}

	if runCtx.Err() != nil {
		return "", runCtx.Err()
	}
	if runErr != nil {
		if detail := tailRunes(stderr.String(), 400); detail != "" {
			return "", fmt.Errorf("manga title translator failed: %v: %s", runErr, detail)
		}
		return "", fmt.Errorf("manga title translator failed: %w", runErr)
	}
	return "", fmt.Errorf("manga title translator returned invalid JSON: %v (%s)", parseErr, tailRunes(stdout.String(), 200))
}

// mapRunError turns a worker-path error into the same user-facing errors the
// single-shot path produces (timeouts keep their recognizable message).
func (t *TitleTranslator) mapRunError(runCtx context.Context, err error, timeout time.Duration) error {
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("manga title translation timed out after %s", timeout)
	}
	if runCtx.Err() != nil {
		return runCtx.Err()
	}
	return err
}

// childEnv is the full environment handed to the script: the parent environment with
// the translation settings overridden (never duplicated, so the last-wins behaviour of
// duplicate keys cannot bite). PYTHONUTF8 keeps stdout UTF-8 under a POSIX/C locale
// (alpine), and PYTHONDONTWRITEBYTECODE keeps the run write-free: no __pycache__.
func (t *TitleTranslator) childEnv() []string {
	overrides := map[string]string{
		"PYTHONUTF8":                 "1",
		"PYTHONDONTWRITEBYTECODE":    "1",
		"PYTHONUNBUFFERED":           "1",
		"KEEPER_TRANSLATE_API_KEY":   t.apiKey,
		"KEEPER_TRANSLATE_BASE_URL":  t.baseURL,
		"KEEPER_TRANSLATE_MODEL":     t.model,
		"KEEPER_TRANSLATE_PROXY_URL": t.proxyURL, // empty string disables the proxy
	}
	env := os.Environ()
	out := make([]string, 0, len(env)+len(overrides))
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			if _, replaced := overrides[kv[:i]]; replaced {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

// parseTranslatorOutput accepts the single JSON object the script prints, tolerating
// stray non-JSON lines around it.
func parseTranslatorOutput(raw []byte) (translatorOutput, error) {
	var out translatorOutput
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return out, errors.New("empty stdout")
	}
	if err := json.Unmarshal([]byte(text), &out); err == nil {
		return out, nil
	}
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if err := json.Unmarshal([]byte(line), &out); err == nil {
			return out, nil
		}
	}
	return out, errors.New("no JSON object on stdout")
}

func tailRunes(s string, limit int) string {
	s = strings.TrimSpace(s)
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return "…" + string(runes[len(runes)-limit:])
}
