//go:build !linux

package proxy

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCertificateAuthorityIssuesVerifiableHostCertificate(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "index.html"), []byte("blocked"), 0644); err != nil {
		t.Fatal(err)
	}
	authority, err := newCertificateAuthority(&testChecker{root: root})
	if err != nil {
		t.Fatalf("create authority: %v", err)
	}
	defer func() {
		if err := authority.close(); err != nil {
			t.Errorf("remove temporary CA certificate: %v", err)
		}
	}()
	certificate, err := authority.certificateFor("example.com:443")
	if err != nil {
		t.Fatalf("issue certificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatalf("parse issued certificate: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(authority.parsed)
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "example.com", Roots: roots}); err != nil {
		t.Fatalf("issued certificate did not verify for requested host: %v", err)
	}
}

func TestCertificateAuthorityIsFreshAndDoesNotPersistPrivateKey(t *testing.T) {
	first, err := newEphemeralCertificateAuthority()
	if err != nil {
		t.Fatalf("create first authority: %v", err)
	}
	defer func() {
		if err := first.close(); err != nil {
			t.Errorf("remove first temporary CA certificate: %v", err)
		}
	}()
	second, err := newEphemeralCertificateAuthority()
	if err != nil {
		t.Fatalf("create second authority: %v", err)
	}
	defer func() {
		if err := second.close(); err != nil {
			t.Errorf("remove second temporary CA certificate: %v", err)
		}
	}()

	if first.parsed.SerialNumber.Cmp(second.parsed.SerialNumber) == 0 {
		t.Fatal("expected a fresh CA serial number for each startup")
	}
	if string(first.parsed.RawSubjectPublicKeyInfo) == string(second.parsed.RawSubjectPublicKeyInfo) {
		t.Fatal("expected a fresh CA key for each startup")
	}

	for _, authority := range []*certificateAuthority{first, second} {
		contents, err := os.ReadFile(authority.certPath)
		if err != nil {
			t.Fatalf("read temporary CA certificate: %v", err)
		}
		if strings.Contains(string(contents), "PRIVATE KEY") {
			t.Fatal("temporary CA certificate file must not contain private key material")
		}
		if err := authority.close(); err != nil {
			t.Fatalf("remove temporary CA certificate: %v", err)
		}
		if _, err := os.Stat(authority.certPath); !os.IsNotExist(err) {
			t.Fatalf("expected temporary CA certificate to be removed, stat error: %v", err)
		}
	}
}

type testChecker struct {
	root string
}

type upstreamFallbackTestChecker struct {
	testChecker
	allowed bool
	calls   int
	target  string
}

func (checker *upstreamFallbackTestChecker) CheckWithReason(target string) (bool, string, error) {
	checker.calls++
	checker.target = target
	return checker.allowed, "AI URL-only decision", nil
}

func (c *testChecker) Check(target string) (bool, error) {
	return false, nil
}

func (c *testChecker) BlockedPagePath() string {
	return filepath.Join(c.root, "assets", "index.html")
}

func TestBasicConnectBlockedResponseRendersHTML(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve workspace root: %v", err)
	}
	checker := &testChecker{root: root}
	req := httptest.NewRequest(http.MethodConnect, "https://example.com", nil)
	req.Host = "example.com"
	res := httptest.NewRecorder()

	handleBasicConnect(res, req, checker)

	if status := res.Code; status != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", status)
	}
	if contentType := res.Header().Get("Content-Type"); !strings.Contains(strings.ToLower(contentType), "text/html") {
		t.Fatalf("expected HTML content type, got %q", contentType)
	}
	body := res.Body.String()
	if !strings.Contains(body, "危險網站") || !strings.Contains(body, "NicetOS") {
		t.Fatalf("expected blocked page HTML, got %q", body)
	}
}

func TestInspectedHTTPUsesURLOnlyCheckAfterUpstreamFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "index.html"), []byte("blocked: {{BLOCK_REASON}}"), 0644); err != nil {
		t.Fatal(err)
	}
	checker := &upstreamFallbackTestChecker{
		testChecker: testChecker{root: root},
		allowed:     false,
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1/unavailable", nil)
	res := httptest.NewRecorder()

	handleInspectedHTTP(res, req, checker)

	if checker.calls != 1 {
		t.Fatalf("expected one URL-only decision after upstream failure, got %d", checker.calls)
	}
	if checker.target != req.URL.String() {
		t.Fatalf("expected target %q, got %q", req.URL.String(), checker.target)
	}
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected blocked response, got %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), "AI URL-only decision") {
		t.Fatalf("expected AI reason in block page, got %q", res.Body.String())
	}
}

func TestInspectedHTTPReturnsBadGatewayWhenURLOnlyCheckAllows(t *testing.T) {
	root := t.TempDir()
	checker := &upstreamFallbackTestChecker{
		testChecker: testChecker{root: root},
		allowed:     true,
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1/unavailable", nil)
	res := httptest.NewRecorder()

	handleInspectedHTTP(res, req, checker)

	if checker.calls != 1 {
		t.Fatalf("expected one URL-only decision after upstream failure, got %d", checker.calls)
	}
	if res.Code != http.StatusBadGateway {
		t.Fatalf("expected upstream failure response after AI allowed URL, got %d", res.Code)
	}
}

func TestBlockedPageEscapesDynamicReason(t *testing.T) {
	root := t.TempDir()
	pageDir := filepath.Join(root, "assets")
	if err := os.MkdirAll(pageDir, 0755); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(pageDir, "index.html")
	if err := os.WriteFile(page, []byte("<p>{{BLOCK_REASON}}</p>"), 0644); err != nil {
		t.Fatal(err)
	}

	body, err := readBlockedPageBody(&testChecker{root: root}, `<script>alert("x")</script>`)
	if err != nil {
		t.Fatalf("render blocked page: %v", err)
	}
	if strings.Contains(string(body), "<script>") || !strings.Contains(string(body), "&lt;script&gt;") {
		t.Fatalf("dynamic reason was not safely escaped: %s", body)
	}
}
