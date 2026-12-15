package app_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"vaultpulse/internal/app"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := app.NewServer(logger)
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv.Handler()
}

func TestHealthAndReadyEndpoints(t *testing.T) {
	h := newTestServer(t)

	for _, path := range []string{"/healthz", "/readyz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s expected 200, got %d", path, rec.Code)
		}
	}
}

func TestDefaultTurkishAndEnglishToggle(t *testing.T) {
	h := newTestServer(t)

	// Default language should be Turkish (tr)
	reqTR := httptest.NewRequest(http.MethodGet, "/", nil)
	recTR := httptest.NewRecorder()
	h.ServeHTTP(recTR, reqTR)
	if recTR.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", recTR.Code)
	}
	if !strings.Contains(recTR.Body.String(), `lang="tr"`) {
		t.Fatalf("expected default lang=tr in HTML")
	}
	if strings.Contains(strings.ToLower(recTR.Body.String()), "https://fonts.googleapis.com") ||
		strings.Contains(strings.ToLower(recTR.Body.String()), "cdn") {
		t.Fatalf("expected no external CDN references in HTML")
	}

	// Switching via ?lang=en sets cookie and renders English
	reqEN := httptest.NewRequest(http.MethodGet, "/?lang=en", nil)
	recEN := httptest.NewRecorder()
	h.ServeHTTP(recEN, reqEN)
	if recEN.Code != http.StatusOK {
		t.Fatalf("expected 200 for /?lang=en, got %d", recEN.Code)
	}
	if !strings.Contains(recEN.Body.String(), `lang="en"`) {
		t.Fatalf("expected lang=en in HTML")
	}
	var langCookie *http.Cookie
	for _, c := range recEN.Result().Cookies() {
		if c.Name == "vp_lang" {
			langCookie = c
		}
	}
	if langCookie == nil || langCookie.Value != "en" {
		t.Fatalf("expected vp_lang=en cookie, got %+v", langCookie)
	}

	// Subsequent request with cookie preserves English
	reqCookie := httptest.NewRequest(http.MethodGet, "/", nil)
	reqCookie.AddCookie(langCookie)
	recCookie := httptest.NewRecorder()
	h.ServeHTTP(recCookie, reqCookie)
	if !strings.Contains(recCookie.Body.String(), `lang="en"`) {
		t.Fatalf("expected cookie to keep lang=en")
	}
}

func TestChatUnsetAndConfigured(t *testing.T) {
	h := newTestServer(t)

	t.Setenv("VK_LLM_ENDPOINT", "")
	t.Setenv("VK_LLM_MODEL", "")

	reqGet := httptest.NewRequest(http.MethodGet, "/chat?lang=en", nil)
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET /chat, got %d", recGet.Code)
	}
	if !strings.Contains(recGet.Body.String(), "AI not configured") {
		t.Fatalf("expected 'AI not configured' on /chat when VK_LLM_* unset")
	}

	form := url.Values{}
	form.Set("prompt", "ping")
	reqPost := httptest.NewRequest(http.MethodPost, "/chat?lang=en", strings.NewReader(form.Encode()))
	reqPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, reqPost)
	if !strings.Contains(recPost.Body.String(), "AI not configured") {
		t.Fatalf("expected 'AI not configured' on POST /chat when VK_LLM_* unset")
	}

	t.Setenv("VK_LLM_ENDPOINT", "https://llm.internal.local")
	t.Setenv("VK_LLM_MODEL", "pulse-v1")

	reqConfigured := httptest.NewRequest(http.MethodGet, "/chat?lang=en", nil)
	recConfigured := httptest.NewRecorder()
	h.ServeHTTP(recConfigured, reqConfigured)
	if strings.Contains(recConfigured.Body.String(), "AI not configured") {
		t.Fatalf("did not expect 'AI not configured' when VK_LLM_* is set")
	}
}

func TestMailDisabledWhenUnset(t *testing.T) {
	h := newTestServer(t)
	t.Setenv("VK_MAIL_HOST", "")
	t.Setenv("VK_MAIL_FROM", "")

	req := httptest.NewRequest(http.MethodGet, "/mail?lang=en", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET /mail, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "disabled") {
		t.Fatalf("expected mail form to indicate disabled state when VK_MAIL_* unset")
	}

	form := url.Values{}
	form.Set("to", "ops@example.com")
	form.Set("subject", "Test")
	form.Set("body", "Body")
	postReq := httptest.NewRequest(http.MethodPost, "/mail?lang=en", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on POST /mail when unconfigured, got %d", postRec.Code)
	}
}

func TestAppPresenceOnlyNeverLeaksSecrets(t *testing.T) {
	h := newTestServer(t)
	secretDB := "postgres://super_secret_user:super_secret_pass@db.internal:5432/vault"
	secretRedis := "redis://:super_secret_redis_token@cache.internal:6379/0"
	secretRustFS := "s3-super-secret-key-999"

	t.Setenv("DATABASE_URL", secretDB)
	t.Setenv("REDIS_URL", secretRedis)
	t.Setenv("RUSTFS_SECRET_KEY", secretRustFS)

	req := httptest.NewRequest(http.MethodGet, "/app?lang=en", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /app, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "SET") || !strings.Contains(body, "UNSET") {
		t.Fatalf("expected SET and UNSET presence indicators on /app")
	}
	for _, secret := range []string{secretDB, secretRedis, secretRustFS, "super_secret_pass", "super_secret_redis_token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret value leaked in /app response: %s", secret)
		}
	}
}

func TestLoginAndLogoutBypassAndSSO(t *testing.T) {
	h := newTestServer(t)
	t.Setenv("VK_AUTH_URL", "")
	t.Setenv("VK_AUTH_PATH", "")

	loginReq := httptest.NewRequest(http.MethodGet, "/login", nil)
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("expected 302 bypass redirect on /login when unset, got %d", loginRec.Code)
	}
	if loc := loginRec.Header().Get("Location"); loc != "/app" {
		t.Fatalf("expected redirect to /app, got %q", loc)
	}

	logoutReq := httptest.NewRequest(http.MethodGet, "/logout", nil)
	logoutRec := httptest.NewRecorder()
	h.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusFound {
		t.Fatalf("expected 302 bypass redirect on /logout when unset, got %d", logoutRec.Code)
	}

	t.Setenv("VK_AUTH_URL", "https://sso.vault.local")
	t.Setenv("VK_AUTH_PATH", "/oauth2/start")

	ssoReq := httptest.NewRequest(http.MethodGet, "/login", nil)
	ssoRec := httptest.NewRecorder()
	h.ServeHTTP(ssoRec, ssoReq)
	if ssoRec.Code != http.StatusFound {
		t.Fatalf("expected 302 SSO redirect on /login when set, got %d", ssoRec.Code)
	}
	if loc := ssoRec.Header().Get("Location"); !strings.HasPrefix(loc, "https://sso.vault.local/oauth2/start") {
		t.Fatalf("unexpected SSO redirect location: %q", loc)
	}
}
