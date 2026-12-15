package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"vaultpulse/internal/app"
)

func TestResolvePort(t *testing.T) {
	if got := resolvePort(""); got != 8080 {
		t.Fatalf("expected default port 8080, got %d", got)
	}
	if got := resolvePort("9090"); got != 9090 {
		t.Fatalf("expected port 9090, got %d", got)
	}
	if got := resolvePort("invalid"); got != 8080 {
		t.Fatalf("expected fallback port 8080 on invalid input, got %d", got)
	}
}

func TestRootServerRoutes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := app.NewServer(logger)
	if err != nil {
		t.Fatalf("failed creating server: %v", err)
	}
	handler := srv.Handler()

	for _, route := range []string{"/", "/chat", "/mail", "/app", "/healthz", "/readyz"} {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("route %s expected 200, got %d", route, rec.Code)
		}
	}
}
