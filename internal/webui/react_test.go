package webui

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/maniack/tgaia/internal/webauth"
)

func TestReactDocumentUsesFreshStyleNonceAndEmbeddedAssets(t *testing.T) {
	seen := ""
	for range 2 {
		response := httptest.NewRecorder()
		serveReact(response, httptest.NewRequest("GET", "/ui/", nil))
		if response.Code != 200 {
			t.Fatal(response.Code)
		}
		html := response.Body.String()
		match := regexp.MustCompile(`name="csp-nonce" content="([^"]+)"`).FindStringSubmatch(html)
		if len(match) != 2 || match[1] == "__CSP_NONCE__" || match[1] == seen {
			t.Fatal("missing or reused nonce")
		}
		seen = match[1]
		policy := response.Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "'nonce-"+seen+"'") || strings.Contains(policy, "unsafe-inline") || strings.Contains(policy, "unsafe-eval") {
			t.Fatalf("unexpected CSP: %s", policy)
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("document must not cache nonce")
		}
		scripts := regexp.MustCompile(`src="(/ui/assets/[^"]+)"`).FindAllStringSubmatch(html, -1)
		if len(scripts) == 0 {
			t.Fatal("frontend was not built")
		}
		for _, script := range scripts {
			r := httptest.NewRecorder()
			reactStatic().ServeHTTP(r, httptest.NewRequest("GET", script[1], nil))
			if r.Code != 200 || r.Body.Len() == 0 {
				t.Fatal("missing built asset", script[1])
			}
		}
	}
}

func TestReactRoutesRequireAuthentication(t *testing.T) {
	handler := (&Server{Auth: &webauth.Auth{}}).Handler()
	for _, path := range []string{"/", "/ui/", "/ui/assets/missing.js", "/legacy/"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if response.Code != 302 || response.Header().Get("Location") != "/login" {
			t.Fatalf("%s is not protected: %d", path, response.Code)
		}
	}
}
