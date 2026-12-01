package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// reactAssets is built by `make build-webui` before compiling the Go binary.
//
//go:embed react
var reactAssets embed.FS

func serveReact(w http.ResponseWriter, r *http.Request) {
	data, err := reactAssets.ReadFile("react/index.html")
	if err != nil {
		http.Error(w, "UI build unavailable", http.StatusServiceUnavailable)
		return
	}
	nonce := uuid.NewString()
	// Mantine creates theme style elements with this nonce. Scripts remain same-origin only.
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'nonce-"+nonce+"'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(strings.ReplaceAll(string(data), "__CSP_NONCE__", nonce)))
}

func reactStatic() http.Handler {
	root, _ := fs.Sub(reactAssets, "react/assets")
	return http.StripPrefix("/ui/assets/", http.FileServer(http.FS(root)))
}
