package manga

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
)

const translatorHelperEnv = "KEEPER_TRANSLATE_HELPER"

// TestTitleTranslatorHelperProcess is the mock interpreter the translator spawns.
// During a normal `go test ./...` the marker env var is absent, so it returns
// immediately; the tests below re-execute the test binary in its place (no python
// and no network needed). The shim created by newTestTitleTranslator strips the
// --serve flag (the testing package rejects unknown flags) and exports
// KEEPER_TRANSLATE_HELPER_SERVE so this helper can implement both protocols.
func TestTitleTranslatorHelperProcess(t *testing.T) {
	if os.Getenv(translatorHelperEnv) != "1" {
		return
	}
	logHelperStart()
	mode := os.Getenv("KEEPER_TRANSLATE_HELPER_MODE")

	if os.Getenv("KEEPER_TRANSLATE_HELPER_SERVE") == "1" {
		if mode == "no-serve" {
			// Simulates a custom script that does not understand --serve.
			os.Exit(2)
		}
		runHelperServeLoop(mode)
		return
	}

	raw, _ := io.ReadAll(os.Stdin)
	var req struct {
		Text string `json:"text"`
		To   string `json:"to"`
	}
	_ = json.Unmarshal(raw, &req)

	out, code := helperOutput(mode, req.Text, req.To)
	encoded, _ := json.Marshal(out)
	_, _ = os.Stdout.Write(append(encoded, '\n'))
	os.Exit(code)
}

func runHelperServeLoop(mode string) {
	reader := bufio.NewReader(os.Stdin)
	for {
		line, err := reader.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if err != nil {
				os.Exit(0)
			}
			continue
		}
		var req struct {
			Text string `json:"text"`
			To   string `json:"to"`
		}
		_ = json.Unmarshal([]byte(trimmed), &req)

		out, code := helperOutput(mode, req.Text, req.To)
		encoded, _ := json.Marshal(out)
		_, _ = os.Stdout.Write(append(encoded, '\n'))
		if code != 0 {
			os.Exit(code)
		}
		if mode == "die-after-first" {
			os.Exit(0)
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func helperOutput(mode, text, to string) (map[string]any, int) {
	out := map[string]any{"ok": true, "title": text, "translated": "中文标题"}
	switch mode {
	case "echo", "die-after-first":
		out["translated"] = text + "|" + to
	case "env":
		out["translated"] = strings.Join([]string{
			os.Getenv("KEEPER_TRANSLATE_MODEL"),
			os.Getenv("KEEPER_TRANSLATE_BASE_URL"),
			os.Getenv("PYTHONUTF8"),
			os.Getenv("KEEPER_TRANSLATE_API_KEY"),
			os.Getenv("PYTHONDONTWRITEBYTECODE"),
			os.Getenv("KEEPER_TRANSLATE_PROXY_URL"),
		}, "|")
	case "sleep":
		time.Sleep(2 * time.Second)
	case "fail":
		return map[string]any{"ok": false, "error": "API key rejected by provider"}, 2
	}
	return out, 0
}

func logHelperStart() {
	path := os.Getenv("KEEPER_TRANSLATE_HELPER_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString("start\n")
	_ = f.Close()
}

// newTestTitleTranslator points the translator at a shell shim that re-executes this
// test binary as the mock interpreter. The shim removes --serve from the argv handed
// to the Go test binary (which would reject it as an unknown flag) and exports a marker
// so the helper knows which protocol to speak.
func newTestTitleTranslator(t *testing.T, mode string) *TitleTranslator {
	t.Helper()
	t.Setenv(translatorHelperEnv, "1")
	t.Setenv("KEEPER_TRANSLATE_HELPER_MODE", mode)
	t.Setenv("KEEPER_TEST_BIN", os.Args[0])

	dir := t.TempDir()
	shim := filepath.Join(dir, "mock-python")
	script := "#!/bin/sh\n" +
		"serve=0\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = \"--serve\" ]; then serve=1; fi\n" +
		"done\n" +
		"export KEEPER_TRANSLATE_HELPER_SERVE=$serve\n" +
		"exec \"$KEEPER_TEST_BIN\" -test.run=TestTitleTranslatorHelperProcess\n"
	if err := os.WriteFile(shim, []byte(script), 0o700); err != nil {
		t.Fatalf("write mock interpreter: %v", err)
	}

	tr := NewTitleTranslator(config.MangaConfig{
		TranslatePython:   shim,
		TranslateScript:   "unused-test-script.py",
		TranslateAPIKey:   "test-api-key",
		TranslateBaseURL:  "https://translate.invalid/v1",
		TranslateModel:    "test-model",
		TranslateProxyURL: "",
	})
	// Bypass on-disk script resolution: the mock is the shim + test binary.
	tr.scriptOverride = filepath.Join(dir, "mock-script.py")
	t.Cleanup(tr.Close)
	return tr
}

func countHelperStarts(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(raw), "start")
}

func TestTitleTranslatorTranslatesTitle(t *testing.T) {
	tr := newTestTitleTranslator(t, "ok")
	if !tr.Enabled() {
		t.Fatal("expected translator to be enabled with an API key and mock script")
	}
	got, err := tr.TranslateTitle(context.Background(), "  喫茶ステラと死神の蝶  ")
	if err != nil {
		t.Fatalf("TranslateTitle: %v", err)
	}
	if got != "中文标题" {
		t.Fatalf("unexpected translation: %q", got)
	}
}

// TestTitleTranslatorReusesWarmWorker pins the latency optimization: consecutive
// titles must share one warm --serve process instead of paying Python startup and a
// fresh TLS handshake per call.
func TestTitleTranslatorReusesWarmWorker(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "starts.log")
	t.Setenv("KEEPER_TRANSLATE_HELPER_LOG", logPath)

	tr := newTestTitleTranslator(t, "echo")
	for i := 0; i < 3; i++ {
		title := fmt.Sprintf("題名%d", i)
		got, err := tr.TranslateTitle(context.Background(), title)
		if err != nil {
			t.Fatalf("TranslateTitle #%d: %v", i, err)
		}
		if want := title + "|zh"; got != want {
			t.Fatalf("unexpected translation #%d: %q", i, got)
		}
	}
	if got := countHelperStarts(t, logPath); got != 1 {
		t.Fatalf("expected exactly 1 warm worker for 3 translations, got %d starts", got)
	}
}

// TestTitleTranslatorRestartsDeadWorker covers a worker that exits between requests:
// the next call must respawn it and still succeed.
func TestTitleTranslatorRestartsDeadWorker(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "starts.log")
	t.Setenv("KEEPER_TRANSLATE_HELPER_LOG", logPath)

	tr := newTestTitleTranslator(t, "die-after-first")
	for i := 0; i < 2; i++ {
		title := fmt.Sprintf("題名%d", i)
		got, err := tr.TranslateTitle(context.Background(), title)
		if err != nil {
			t.Fatalf("TranslateTitle #%d: %v", i, err)
		}
		if want := title + "|zh"; got != want {
			t.Fatalf("unexpected translation #%d: %q", i, got)
		}
	}
	if got := countHelperStarts(t, logPath); got != 2 {
		t.Fatalf("expected a respawn for the second title, got %d starts", got)
	}
}

// TestTitleTranslatorFallsBackToSingleShotWithoutServe covers custom/test scripts that
// reject --serve: the request must still succeed through the legacy one-shot protocol,
// and later requests must not retry serve mode.
func TestTitleTranslatorFallsBackToSingleShotWithoutServe(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "starts.log")
	t.Setenv("KEEPER_TRANSLATE_HELPER_LOG", logPath)

	tr := newTestTitleTranslator(t, "no-serve")
	got, err := tr.TranslateTitle(context.Background(), "テスト")
	if err != nil {
		t.Fatalf("TranslateTitle: %v", err)
	}
	if got != "中文标题" {
		t.Fatalf("unexpected translation: %q", got)
	}
	if !tr.serveUnsupported {
		t.Fatal("expected serve mode to be disabled after repeated startup failures")
	}
	// Two failed --serve starts + one one-shot start.
	if got := countHelperStarts(t, logPath); got != 3 {
		t.Fatalf("expected 3 helper starts (2 serve + 1 one-shot), got %d", got)
	}

	if _, err := tr.TranslateTitle(context.Background(), "テスト2"); err != nil {
		t.Fatalf("second TranslateTitle: %v", err)
	}
	if got := countHelperStarts(t, logPath); got != 4 {
		t.Fatalf("expected the second title to use one-shot directly (4 starts), got %d", got)
	}
}

// TestTitleTranslatorSingleShotOption pins the explicit test seam: when singleShot is
// set the worker is never spawned.
func TestTitleTranslatorSingleShotOption(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "starts.log")
	t.Setenv("KEEPER_TRANSLATE_HELPER_LOG", logPath)

	tr := newTestTitleTranslator(t, "echo")
	tr.singleShot = true
	got, err := tr.TranslateTitle(context.Background(), "テスト")
	if err != nil {
		t.Fatalf("TranslateTitle: %v", err)
	}
	if got != "テスト|zh" {
		t.Fatalf("unexpected translation: %q", got)
	}
	if got := countHelperStarts(t, logPath); got != 1 {
		t.Fatalf("expected exactly 1 one-shot process, got %d", got)
	}
}

func TestTitleTranslatorSendsTrimmedRequest(t *testing.T) {
	tr := newTestTitleTranslator(t, "echo")
	got, err := tr.TranslateTitle(context.Background(), "  喫茶ステラと死神の蝶\n")
	if err != nil {
		t.Fatalf("TranslateTitle: %v", err)
	}
	if want := "喫茶ステラと死神の蝶|zh"; got != want {
		t.Fatalf("expected stdin %q, got %q", want, got)
	}
}

func TestTitleTranslatorPassesEnvToScript(t *testing.T) {
	// A stale parent value must be replaced by the configured (empty) proxy URL, and
	// duplicate keys must not reach the child at all.
	t.Setenv("KEEPER_TRANSLATE_PROXY_URL", "http://stale-parent-proxy.invalid:7897")
	tr := newTestTitleTranslator(t, "env")
	got, err := tr.TranslateTitle(context.Background(), "テスト")
	if err != nil {
		t.Fatalf("TranslateTitle: %v", err)
	}
	want := "test-model|https://translate.invalid/v1|1|test-api-key|1|"
	if got != want {
		t.Fatalf("expected child env %q, got %q", want, got)
	}
}

func TestTitleTranslatorReportsScriptError(t *testing.T) {
	tr := newTestTitleTranslator(t, "fail")
	if _, err := tr.TranslateTitle(context.Background(), "テスト"); err == nil || !strings.Contains(err.Error(), "API key rejected") {
		t.Fatalf("expected script error to surface, got %v", err)
	}
}

func TestTitleTranslatorTimesOut(t *testing.T) {
	tr := newTestTitleTranslator(t, "sleep")
	tr.timeout = 50 * time.Millisecond
	start := time.Now()
	_, err := tr.TranslateTitle(context.Background(), "テスト")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("timeout did not interrupt the process (took %s)", elapsed)
	}
}

func TestTitleTranslatorEnabledRequiresAPIKey(t *testing.T) {
	t.Setenv("OPENCODE_GO_API_KEY", "")
	tr := NewTitleTranslator(config.MangaConfig{
		TranslatePython: os.Args[0],
		TranslateScript: "unused-test-script.py",
	})
	if tr.Enabled() {
		t.Fatal("expected translator without an API key to be disabled")
	}
	if _, err := tr.TranslateTitle(context.Background(), "テスト"); err == nil {
		t.Fatal("expected TranslateTitle to fail without an API key")
	}
}

func TestTitleTranslatorEnabledRequiresInterpreter(t *testing.T) {
	t.Setenv("OPENCODE_GO_API_KEY", "test-key")
	tr := NewTitleTranslator(config.MangaConfig{
		TranslatePython: "definitely-missing-python-interpreter",
		TranslateScript: "unused-test-script.py",
	})
	if tr.Enabled() {
		t.Fatal("expected translator without a usable interpreter to be disabled")
	}
}

// TestTitleTranslatorFallsBackToBundledScript pins the local-dev fallback: the container
// default /opt/manga-translator/translate_title.py does not exist here, so the checked-in
// copy under tools/manga-translator must be resolved instead.
func TestTitleTranslatorFallsBackToBundledScript(t *testing.T) {
	t.Setenv("OPENCODE_GO_API_KEY", "test-key")
	tr := NewTitleTranslator(config.MangaConfig{
		TranslatePython: os.Args[0],
		TranslateScript: filepath.Join(t.TempDir(), "missing", "translate_title.py"),
	})
	path := tr.ScriptPath()
	if !strings.HasSuffix(filepath.ToSlash(path), "tools/manga-translator/translate_title.py") {
		t.Fatalf("expected the bundled script to be resolved, got %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("bundled script does not exist: %v", err)
	}
	if !tr.Enabled() {
		t.Fatal("expected translator to be enabled through the bundled script")
	}
}

func TestParseTranslatorOutputToleratesNoise(t *testing.T) {
	out, err := parseTranslatorOutput([]byte("warning: something\n{\"ok\":true,\"translated\":\"译名\"}\n"))
	if err != nil {
		t.Fatalf("parseTranslatorOutput: %v", err)
	}
	if !out.OK || out.Translated != "译名" {
		t.Fatalf("unexpected parsed output: %#v", out)
	}
	if _, err := parseTranslatorOutput([]byte("not json at all")); err == nil {
		t.Fatal("expected non-JSON stdout to fail")
	}
}
