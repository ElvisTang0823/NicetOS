package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	proxy "nicetos/go"
)

func TestPythonInvocationUsesPyLauncher(t *testing.T) {
	cmd, args := choosePythonInvocation("py", "http://example.com")
	if cmd != "py" {
		t.Fatalf("expected py launcher, got %q", cmd)
	}
	if len(args) < 4 || args[0] != "-3" || args[1] != "-c" {
		t.Fatalf("expected py -3 -c invocation, got %#v", args)
	}
}

func TestPythonExecutablePrefersBundledRuntime(t *testing.T) {
	root := t.TempDir()
	bundledPython := filepath.Join(root, "python_runtime", "python.exe")
	if err := os.MkdirAll(filepath.Dir(bundledPython), 0755); err != nil {
		t.Fatalf("create bundled Python directory: %v", err)
	}
	if err := os.WriteFile(bundledPython, []byte("bundled runtime placeholder"), 0644); err != nil {
		t.Fatalf("write bundled Python placeholder: %v", err)
	}

	command, args := pythonExecutable(root)
	if command != bundledPython {
		t.Fatalf("expected bundled Python %q, got %q", bundledPython, command)
	}
	if len(args) != 0 {
		t.Fatalf("expected no launcher arguments for bundled Python, got %#v", args)
	}
}

func TestProxyRootUsesWorkingDirectoryForGoRun(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte("# app entry point\n"), 0644); err != nil {
		t.Fatalf("write application entry point: %v", err)
	}
	executable := filepath.Join(t.TempDir(), "go-build", "nicetos.exe")

	if got := proxyRootFrom(executable, root); got != root {
		t.Fatalf("expected working directory %q, got %q", root, got)
	}
}

func TestBundledPythonIncludesRequestsPackageFiles(t *testing.T) {
	paths := []string{
		"python_runtime/Lib/site-packages/requests/__init__.py",
		"python_runtime/Lib/site-packages/requests/_internal_utils.py",
		"python_runtime/Lib/site-packages/bs4/__init__.py",
	}
	for _, path := range paths {
		contents, err := bundledAssets.ReadFile(path)
		if err != nil {
			t.Errorf("embedded Python runtime is missing %s: %v", path, err)
			continue
		}
		if len(contents) == 0 {
			t.Errorf("embedded Python runtime file %s is empty", path)
		}
	}

	root := t.TempDir()
	if err := writeBundledAssets(root); err != nil {
		t.Fatalf("extract embedded Python runtime: %v", err)
	}
	if err := verifyBundledPythonAssets(root); err != nil {
		t.Fatalf("verify extracted Python packages: %v", err)
	}
	for _, path := range paths {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err != nil {
			t.Errorf("extracted Python runtime is missing %s: %v", path, err)
		}
	}

	requestsInit := filepath.Join(root, "python_runtime", "Lib", "site-packages", "requests", "__init__.py")
	if err := os.Remove(requestsInit); err != nil {
		t.Fatalf("remove Requests entry point for verification test: %v", err)
	}
	if err := verifyBundledPythonAssets(root); err == nil {
		t.Fatal("expected verification to fail when the Requests entry point is missing")
	}
	if err := ensureBundledPythonAssets(root); err != nil {
		t.Fatalf("repair missing embedded Python packages: %v", err)
	}
	if err := verifyBundledPythonAssets(root); err != nil {
		t.Fatalf("verify repaired Python packages: %v", err)
	}
}

func TestPythonScriptArgsPreserveLauncherArguments(t *testing.T) {
	args := pythonScriptArgs([]string{"-3"}, "C:\\NicetOS\\python\\get.py")
	expected := []string{"-3", "C:\\NicetOS\\python\\get.py"}
	if len(args) != len(expected) {
		t.Fatalf("expected %#v, got %#v", expected, args)
	}
	for i := range expected {
		if args[i] != expected[i] {
			t.Fatalf("expected %#v, got %#v", expected, args)
		}
	}
}

func TestPythonCheckURLUnknownDecisionIsUnknown(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	if err := os.WriteFile(scriptPath, []byte("print(0)\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	allowed, err := pythonCheckURL(root, "https://example.com", "")
	if !errors.Is(err, proxy.ErrUnknownDecision) {
		t.Fatalf("expected unknown decision error, got %v", err)
	}
	if allowed {
		t.Fatal("expected unknown decision 0 to remain unknown, not allow")
	}
}

func TestUnknownDomainIsBlockedWhenAIHasNoDecision(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	if err := os.WriteFile(scriptPath, []byte("print(0)\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, err := checker.Check("https://example.com")
	if err != nil {
		t.Fatalf("check URL: %v", err)
	}
	if allowed {
		t.Fatal("expected non-whitelisted domain to be blocked without an AI decision")
	}
}

func TestGemmaBlockReasonIsPassedToBlockedPage(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	script := `def check_url_with_details(url): return {"decision":"BLOCK","category":"Gambling","confidence":0.93,"reason":"The page promotes betting.","source":"Gemma4"}`
	if err := os.WriteFile(scriptPath, []byte(script+"\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, reason, err := checker.CheckWithReason("https://example.com")
	if err != nil {
		t.Fatalf("check URL: %v", err)
	}
	if allowed {
		t.Fatal("expected Gemma BLOCK decision to block the URL")
	}
	for _, expected := range []string{"Gambling", "93%", "The page promotes betting."} {
		if !strings.Contains(reason, expected) {
			t.Errorf("expected block reason to contain %q, got %q", expected, reason)
		}
	}
}

func TestUnknownGemmaReasonIsPassedToBlockedPage(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	script := `def check_url_with_details(url): return {"decision":"UNKNOWN","category":"AI 模組不可用","confidence":0,"reason":"requests_loader 無法載入","source":"NicetOS"}`
	if err := os.WriteFile(scriptPath, []byte(script+"\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, reason, err := checker.CheckWithReason("https://example.com")
	if err != nil {
		t.Fatalf("check URL: %v", err)
	}
	if allowed {
		t.Fatal("expected unknown Gemma4 decision to remain blocked")
	}
	if !strings.Contains(reason, "requests_loader 無法載入") {
		t.Fatalf("expected blocked reason to include the underlying Gemma4 failure, got %q", reason)
	}
}

func TestPythonCheckURLWithContentPassesProxyBody(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	script := `def check_url_with_details(url, page_html=None):
    decision = "ALLOW" if page_html == b"<html>proxy</html>" else "BLOCK"
    return {"decision": decision, "category": "test", "confidence": 1.0, "reason": "content received", "source": "test"}`
	if err := os.WriteFile(scriptPath, []byte(script+"\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	details, err := pythonCheckURLWithContent(root, "https://example.com", "", []byte("<html>proxy</html>"))
	if err != nil {
		t.Fatalf("check URL with proxy content: %v", err)
	}
	if details.Decision != "ALLOW" {
		t.Fatalf("expected the Python checker to receive proxy content, got %#v", details)
	}
}

func TestPageContentDecisionsUseSeparateCacheEntries(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	script := `def check_url_with_details(url, page_html=None):
    decision = "ALLOW" if page_html == b"<html>safe</html>" else "BLOCK"
    return {"decision": decision, "category": "test", "confidence": 1.0, "reason": "content decision", "source": "test"}`
	if err := os.WriteFile(scriptPath, []byte(script+"\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, _, err := checker.CheckWithContent("https://example.com/first", "text/html", []byte("<html>safe</html>"))
	if err != nil {
		t.Fatalf("check safe page: %v", err)
	}
	if !allowed {
		t.Fatal("expected safe page content to be allowed")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/second", "text/html", []byte("<html>unsafe</html>"))
	if err != nil {
		t.Fatalf("check unsafe page: %v", err)
	}
	if allowed {
		t.Fatal("expected different page content to receive its own BLOCK decision")
	}
}

func TestAllowedHTMLOnlyCachesSameOriginPassiveAssets(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	script := `def check_url_with_details(url, page_html=None):
    decision = "ALLOW" if page_html == b"<html>safe</html>" else "BLOCK"
    return {"decision": decision, "category": "test", "confidence": 1.0, "reason": "content decision", "source": "test"}`
	if err := os.WriteFile(scriptPath, []byte(script+"\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, _, err := checker.CheckWithContent("https://example.com/page", "text/html", []byte("<html>safe</html>"))
	if err != nil {
		t.Fatalf("check safe page: %v", err)
	}
	if !allowed {
		t.Fatal("expected safe HTML page to be allowed")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/site.css", "text/css; charset=utf-8", nil)
	if err != nil {
		t.Fatalf("check same-origin stylesheet: %v", err)
	}
	if !allowed {
		t.Fatal("expected passive asset on an approved origin to be allowed")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/app.js", "application/javascript", nil)
	if err != nil {
		t.Fatalf("check same-origin script: %v", err)
	}
	if allowed {
		t.Fatal("expected active script to receive its own URL decision")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/image.png", "image/png", nil)
	if err != nil {
		t.Fatalf("check same-origin image: %v", err)
	}
	if allowed {
		t.Fatal("expected image content to receive its own URL decision")
	}

	allowed, _, err = checker.CheckWithContent("https://cdn.example.net/image.png", "image/png", nil)
	if err != nil {
		t.Fatalf("check asset on a different origin: %v", err)
	}
	if allowed {
		t.Fatal("expected an unapproved origin to receive its own AI decision")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/unsafe", "text/html", []byte("<html>unsafe</html>"))
	if err != nil {
		t.Fatalf("check unsafe page: %v", err)
	}
	if allowed {
		t.Fatal("expected a different HTML page to be independently blocked")
	}

	allowed, _, err = checker.CheckWithContent("https://example.com/site.css", "text/css", nil)
	if err != nil {
		t.Fatalf("check asset after blocked HTML: %v", err)
	}
	if allowed {
		t.Fatal("expected a blocked HTML decision to revoke the temporary origin allowance")
	}
}

func TestUnknownDomainIsBlockedWhenPythonFails(t *testing.T) {
	root := t.TempDir()
	scriptPath := filepath.Join(root, "main.py")
	if err := os.WriteFile(scriptPath, []byte("raise RuntimeError('inference failed')\n"), 0644); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	checker := newSiteChecker(root)
	allowed, err := checker.Check("https://example.com")
	if err != nil {
		t.Fatalf("check URL: %v", err)
	}
	if allowed {
		t.Fatal("expected non-whitelisted domain to be blocked when Python fails")
	}
}

func TestOllamaEnvironmentOverridesGlobalSettings(t *testing.T) {
	environment := ollamaEnvironment([]string{
		"PATH=C:\\Windows",
		"OLLAMA_HOST=localhost:11434",
		"OLLAMA_MODELS=C:\\Users\\someone\\.ollama\\models",
		"OLLAMA_NO_CLOUD=0",
	}, "127.0.0.1:12345", "E:\\NicetOS\\ollama\\runtime-models")

	for _, entry := range []string{
		"OLLAMA_HOST=127.0.0.1:12345",
		"OLLAMA_MODELS=E:\\NicetOS\\ollama\\runtime-models",
		"OLLAMA_NO_CLOUD=1",
	} {
		if !containsString(environment, entry) {
			t.Errorf("expected environment to contain %q, got %#v", entry, environment)
		}
	}
	for _, entry := range environment {
		if strings.HasPrefix(entry, "OLLAMA_HOST=localhost:") ||
			strings.HasPrefix(entry, "OLLAMA_MODELS=C:\\Users\\") ||
			strings.HasPrefix(entry, "OLLAMA_NO_CLOUD=0") {
			t.Errorf("global Ollama setting leaked into child environment: %q", entry)
		}
	}
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
