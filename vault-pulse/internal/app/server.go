package app

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed all:web
var embeddedWeb embed.FS

type EnvPresence struct {
	Key    string `json:"key"`
	Status string `json:"status"`
}

type LLMConfig struct {
	Configured bool
	Endpoint   string
	Model      string
	Keys       []string
}

type MailConfig struct {
	Configured bool
	Host       string
	Port       string
	Sender     string
	Keys       []string
}

type AuthConfig struct {
	SSOEnabled bool
	AuthURL    string
	AuthPath   string
}

type MonitorItem struct {
	ID       string `json:"id"`
	NameTR   string `json:"name_tr"`
	NameEN   string `json:"name_en"`
	Latency  string `json:"latency"`
	Health   string `json:"health"`
	LoadPct  int    `json:"load_pct"`
}

type Server struct {
	logger      *slog.Logger
	tmpl        *template.Template
	staticFS    http.Handler
	draining    atomic.Bool
	startedAt   time.Time
	lookupEnv   func(string) (string, bool)
	allEnv      func() []string
}

func NewServer(logger *slog.Logger) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}

	tmplFS, err := fs.Sub(embeddedWeb, "web/templates")
	if err != nil {
		return nil, fmt.Errorf("sub templates fs: %w", err)
	}
	tmpl, err := template.New("").ParseFS(tmplFS, "*.html")
	if err != nil {
		return nil, fmt.Errorf("parse html templates: %w", err)
	}

	staticSub, err := fs.Sub(embeddedWeb, "web/static")
	if err != nil {
		return nil, fmt.Errorf("sub static fs: %w", err)
	}

	return &Server{
		logger:    logger,
		tmpl:      tmpl,
		staticFS:  http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))),
		startedAt: time.Now().UTC(),
		lookupEnv: os.LookupEnv,
		allEnv:    os.Environ,
	}, nil
}

func (s *Server) SetDraining(draining bool) {
	s.draining.Store(draining)
}

func (s *Server) IsDraining() bool {
	return s.draining.Load()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Probe endpoints registered first, before any app routes or auth middleware.
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Static assets (self-hosted fonts, CSS, JS)
	mux.Handle("GET /static/", s.staticFS)

	// Application routes
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /api/pulse", s.handlePulseAPI)
	mux.HandleFunc("GET /chat", s.handleChatGet)
	mux.HandleFunc("POST /chat", s.handleChatPost)
	mux.HandleFunc("GET /mail", s.handleMailGet)
	mux.HandleFunc("POST /mail", s.handleMailPost)
	mux.HandleFunc("GET /app", s.handleApp)
	mux.HandleFunc("GET /login", s.handleLogin)
	mux.HandleFunc("GET /logout", s.handleLogout)

	return s.withSecurityHeaders(s.withRequestLogging(mux))
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok","service":"vault-pulse"}`))
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if s.IsDraining() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"draining","service":"vault-pulse"}`))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ready","service":"vault-pulse"}`))
}

func (s *Server) resolveLang(w http.ResponseWriter, r *http.Request) string {
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang"))); q == "en" || q == "tr" {
		http.SetCookie(w, &http.Cookie{
			Name:     "vp_lang",
			Value:    q,
			Path:     "/",
			MaxAge:   86400 * 30,
			HttpOnly: false,
			SameSite: http.SameSiteLaxMode,
		})
		return q
	}
	if c, err := r.Cookie("vp_lang"); err == nil {
		v := strings.ToLower(strings.TrimSpace(c.Value))
		if v == "en" || v == "tr" {
			return v
		}
	}
	return "tr"
}

type pageData struct {
	Lang          string
	ActiveRoute   string
	Title         string
	Subtitle      string
	Uptime        string
	Auth          AuthConfig
	LLM           LLMConfig
	Mail          MailConfig
	EnvItems      []EnvPresence
	Monitors      []MonitorItem
	StatusMessage string
	ErrorMessage  string
	PromptInput   string
	ReplyOutput   string
	MailTo        string
	MailSubject   string
	MailBody      string
	UI            map[string]string
}

func (s *Server) buildBaseData(w http.ResponseWriter, r *http.Request, route string) pageData {
	lang := s.resolveLang(w, r)
	uptime := time.Since(s.startedAt).Round(time.Second).String()
	return pageData{
		Lang:        lang,
		ActiveRoute: route,
		Uptime:      uptime,
		Auth:        s.inspectAuth(),
		LLM:         s.inspectLLM(),
		Mail:        s.inspectMail(),
		EnvItems:    s.inspectAppEnv(),
		Monitors:    sampleMonitors(),
		UI:          uiStrings(lang),
	}
}

func (s *Server) renderTemplate(w http.ResponseWriter, name string, status int, data pageData) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.logger.Error("template execution failed", "template", name, "error", err)
		http.Error(w, "internal template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/")
	if data.Lang == "en" {
		data.Title = "Vault Pulse — Telemetry & Edge Command"
		data.Subtitle = "Stateless Go edge telemetry console with real-time pulse monitors."
	} else {
		data.Title = "Vault Pulse — Telemetri ve Uç Komuta"
		data.Subtitle = "Gerçek zamanlı nabız monitörlerine sahip durumsuz Go telemetri konsolu."
	}
	s.renderTemplate(w, "index.html", http.StatusOK, data)
}

func (s *Server) handlePulseAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	payload := struct {
		Timestamp string        `json:"timestamp"`
		Draining  bool          `json:"draining"`
		Monitors  []MonitorItem `json:"monitors"`
	}{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Draining:  s.IsDraining(),
		Monitors:  sampleMonitors(),
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleChatGet(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/chat")
	data.Title = "Vault Pulse — " + data.UI["nav_chat"]
	data.Subtitle = data.UI["chat_subtitle"]
	s.renderTemplate(w, "chat.html", http.StatusOK, data)
}

func (s *Server) handleChatPost(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/chat")
	data.Title = "Vault Pulse — " + data.UI["nav_chat"]
	data.Subtitle = data.UI["chat_subtitle"]

	if err := r.ParseForm(); err != nil {
		data.ErrorMessage = data.UI["invalid_form"]
		s.renderTemplate(w, "chat.html", http.StatusBadRequest, data)
		return
	}
	prompt := strings.TrimSpace(r.FormValue("prompt"))
	data.PromptInput = prompt

	if !data.LLM.Configured {
		data.ErrorMessage = "AI not configured"
		s.renderTemplate(w, "chat.html", http.StatusOK, data)
		return
	}

	if prompt == "" {
		data.ErrorMessage = data.UI["prompt_required"]
		s.renderTemplate(w, "chat.html", http.StatusBadRequest, data)
		return
	}

	// Stateless gateway preview using configured VK_LLM_* parameters without external network call.
	data.StatusMessage = data.UI["llm_ready_status"]
	data.ReplyOutput = fmt.Sprintf("[%s @ %s] %s: %s", data.LLM.Model, data.LLM.Endpoint, data.UI["llm_ack_prefix"], prompt)
	s.renderTemplate(w, "chat.html", http.StatusOK, data)
}

func (s *Server) handleMailGet(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/mail")
	data.Title = "Vault Pulse — " + data.UI["nav_mail"]
	data.Subtitle = data.UI["mail_subtitle"]
	s.renderTemplate(w, "mail.html", http.StatusOK, data)
}

func (s *Server) handleMailPost(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/mail")
	data.Title = "Vault Pulse — " + data.UI["nav_mail"]
	data.Subtitle = data.UI["mail_subtitle"]

	if !data.Mail.Configured {
		data.ErrorMessage = data.UI["mail_disabled_msg"]
		s.renderTemplate(w, "mail.html", http.StatusServiceUnavailable, data)
		return
	}

	if err := r.ParseForm(); err != nil {
		data.ErrorMessage = data.UI["invalid_form"]
		s.renderTemplate(w, "mail.html", http.StatusBadRequest, data)
		return
	}
	to := strings.TrimSpace(r.FormValue("to"))
	subject := strings.TrimSpace(r.FormValue("subject"))
	body := strings.TrimSpace(r.FormValue("body"))
	data.MailTo = to
	data.MailSubject = subject
	data.MailBody = body

	if to == "" || subject == "" || body == "" {
		data.ErrorMessage = data.UI["mail_fields_required"]
		s.renderTemplate(w, "mail.html", http.StatusBadRequest, data)
		return
	}

	data.StatusMessage = fmt.Sprintf("%s (%s:%s -> %s)", data.UI["mail_queued_msg"], data.Mail.Host, data.Mail.Port, to)
	s.renderTemplate(w, "mail.html", http.StatusOK, data)
}

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	data := s.buildBaseData(w, r, "/app")
	data.Title = "Vault Pulse — " + data.UI["nav_app"]
	data.Subtitle = data.UI["app_subtitle"]
	s.renderTemplate(w, "app.html", http.StatusOK, data)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	auth := s.inspectAuth()
	if !auth.SSOEnabled {
		// SSO not configured: bypass authentication and return to /app or /
		target := sanitizeRedirect(r.URL.Query().Get("next"), "/app")
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	loginTarget := strings.TrimRight(auth.AuthURL, "/") + "/" + strings.TrimLeft(auth.AuthPath, "/")
	http.Redirect(w, r, loginTarget, http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	auth := s.inspectAuth()
	http.SetCookie(w, &http.Cookie{
		Name:     "vp_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	if !auth.SSOEnabled {
		target := sanitizeRedirect(r.URL.Query().Get("next"), "/")
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	logoutTarget := strings.TrimRight(auth.AuthURL, "/") + "/" + strings.TrimLeft(auth.AuthPath, "/") + "?action=logout"
	http.Redirect(w, r, logoutTarget, http.StatusFound)
}

func (s *Server) inspectLLM() LLMConfig {
	var keys []string
	for _, entry := range s.allEnv() {
		k, v, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(k, "VK_LLM_") && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	endpoint, _ := s.lookupEnv("VK_LLM_ENDPOINT")
	if endpoint == "" {
		endpoint, _ = s.lookupEnv("VK_LLM_BASE_URL")
	}
	model, _ := s.lookupEnv("VK_LLM_MODEL")
	if model == "" {
		model = "default"
	}

	return LLMConfig{
		Configured: len(keys) > 0,
		Endpoint:   strings.TrimSpace(endpoint),
		Model:      strings.TrimSpace(model),
		Keys:       keys,
	}
}

func (s *Server) inspectMail() MailConfig {
	var keys []string
	for _, entry := range s.allEnv() {
		k, v, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(k, "VK_MAIL_") && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	host, _ := s.lookupEnv("VK_MAIL_HOST")
	port, _ := s.lookupEnv("VK_MAIL_PORT")
	if port == "" {
		port = "587"
	}
	sender, _ := s.lookupEnv("VK_MAIL_FROM")

	return MailConfig{
		Configured: len(keys) > 0,
		Host:       strings.TrimSpace(host),
		Port:       strings.TrimSpace(port),
		Sender:     strings.TrimSpace(sender),
		Keys:       keys,
	}
}

func (s *Server) inspectAuth() AuthConfig {
	authURL, _ := s.lookupEnv("VK_AUTH_URL")
	authPath, _ := s.lookupEnv("VK_AUTH_PATH")
	authURL = strings.TrimSpace(authURL)
	authPath = strings.TrimSpace(authPath)
	return AuthConfig{
		SSOEnabled: authURL != "" && authPath != "",
		AuthURL:    authURL,
		AuthPath:   authPath,
	}
}

func (s *Server) inspectAppEnv() []EnvPresence {
	tracked := map[string]struct{}{
		"DATABASE_URL": {},
		"REDIS_URL":    {},
	}
	for _, entry := range s.allEnv() {
		k, _, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(k, "RUSTFS_") {
			tracked[k] = struct{}{}
		}
	}

	keys := make([]string, 0, len(tracked))
	for k := range tracked {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]EnvPresence, 0, len(keys))
	for _, k := range keys {
		val, isSet := s.lookupEnv(k)
		status := "UNSET"
		if isSet && strings.TrimSpace(val) != "" {
			status = "SET"
		}
		out = append(out, EnvPresence{
			Key:    k,
			Status: status,
		})
	}
	return out
}

func sampleMonitors() []MonitorItem {
	return []MonitorItem{
		{ID: "ist-edge-01", NameTR: "İstanbul Uç Düğümü 01", NameEN: "Istanbul Edge Node 01", Latency: "11.4 ms", Health: "NOMINAL", LoadPct: 34},
		{ID: "fra-core-02", NameTR: "Frankfurt Çekirdek 02", NameEN: "Frankfurt Core 02", Latency: "18.9 ms", Health: "NOMINAL", LoadPct: 48},
		{ID: "vault-kv-03", NameTR: "Kasa Anahtar Deposu", NameEN: "Vault Key Store", Latency: "6.2 ms", Health: "OPTIMAL", LoadPct: 22},
		{ID: "stream-bus-04", NameTR: "Olay Akış Veriyolu", NameEN: "Event Stream Bus", Latency: "14.1 ms", Health: "NOMINAL", LoadPct: 57},
	}
}

func sanitizeRedirect(raw string, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return fallback
	}
	return raw
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; font-src 'self'; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.logger.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func uiStrings(lang string) map[string]string {
	if lang == "en" {
		return map[string]string{
			"brand":                 "Vault Pulse",
			"brand_tag":             "EDGE TELEMETRY",
			"top_strip":             "STATELESS GO EDGE · ZERO EXTERNAL CDN · 20S DRAIN",
			"nav_overview":          "Overview",
			"nav_chat":              "Chat",
			"nav_mail":              "Mail",
			"nav_app":               "App Env",
			"nav_login":             "Login",
			"nav_logout":            "Logout",
			"sso_active":            "SSO ACTIVE",
			"sso_bypass":            "SSO BYPASS",
			"pulse_graphic_title":   "Live Pulse Waveform & Seal Telemetry",
			"console_title":         "Live Status Console",
			"monitors_title":        "Interactive Pulse Monitors",
			"filter_all":            "All Nodes",
			"filter_optimal":        "Optimal Only",
			"filter_elevated":       "Load >= 45%",
			"probe_btn":             "Run Pulse Probe",
			"chat_subtitle":         "Inspect or query LLM gateway state driven by VK_LLM_* environment variables.",
			"chat_not_configured":   "AI not configured",
			"chat_prompt_label":     "Prompt",
			"chat_send_btn":         "Dispatch Prompt",
			"prompt_required":       "Enter a prompt before dispatching.",
			"llm_ready_status":      "VK_LLM_* configuration detected.",
			"llm_ack_prefix":        "Gateway ready",
			"mail_subtitle":         "Outbound mail relay controlled by VK_MAIL_* environment variables.",
			"mail_not_configured":   "Mail relay not configured (VK_MAIL_* unset).",
			"mail_disabled_msg":     "Mail form is disabled because VK_MAIL_* is not configured.",
			"mail_to_label":         "Recipient",
			"mail_subject_label":    "Subject",
			"mail_body_label":       "Message",
			"mail_send_btn":         "Queue Message",
			"mail_fields_required":  "Recipient, subject, and message are required.",
			"mail_queued_msg":       "Message staged for relay",
			"app_subtitle":          "Environment presence matrix (SET / UNSET) for DATABASE_URL, REDIS_URL, and RUSTFS_*.",
			"app_secret_notice":     "Values are intentionally never displayed; only presence state is reported.",
			"invalid_form":          "Unable to parse submitted form payload.",
		}
	}
	return map[string]string{
		"brand":                 "Vault Pulse",
		"brand_tag":             "UÇ TELEMETRİ",
		"top_strip":             "DURUMSUZ GO UÇ · HARİCİ CDN YOK · 20SN TAHLİYE",
		"nav_overview":          "Genel Bakış",
		"nav_chat":              "Sohbet",
		"nav_mail":              "Posta",
		"nav_app":               "Ortam Değişkenleri",
		"nav_login":             "Giriş",
		"nav_logout":            "Çıkış",
		"sso_active":            "SSO AKTİF",
		"sso_bypass":            "SSO BYPASS",
		"pulse_graphic_title":   "Canlı Nabız Dalgası ve Mühür Telemetrisi",
		"console_title":         "Canlı Durum Konsolu",
		"monitors_title":        "Etkileşimli Nabız Monitörleri",
		"filter_all":            "Tüm Düğümler",
		"filter_optimal":        "Yalnızca Optimal",
		"filter_elevated":       "Yük >= %45",
		"probe_btn":             "Nabız Testi Çalıştır",
		"chat_subtitle":         "VK_LLM_* ortam değişkenleriyle yönetilen yapay zekâ geçidi durumu.",
		"chat_not_configured":   "AI not configured",
		"chat_prompt_label":     "İstek Metni",
		"chat_send_btn":         "İsteği Gönder",
		"prompt_required":       "Lütfen göndermeden önce bir istek metni girin.",
		"llm_ready_status":      "VK_LLM_* yapılandırması algılandı.",
		"llm_ack_prefix":        "Geçit hazır",
		"mail_subtitle":         "VK_MAIL_* ortam değişkenleriyle kontrol edilen giden posta aktarıcısı.",
		"mail_not_configured":   "Posta aktarıcısı yapılandırılmadı (VK_MAIL_* ayarlı değil).",
		"mail_disabled_msg":     "VK_MAIL_* yapılandırılmadığı için posta formu devre dışı bırakıldı.",
		"mail_to_label":         "Alıcı",
		"mail_subject_label":    "Konu",
		"mail_body_label":       "İleti",
		"mail_send_btn":         "İletiyi Kuyruğa Al",
		"mail_fields_required":  "Alıcı, konu ve ileti alanları zorunludur.",
		"mail_queued_msg":       "İleti aktarım için hazırlandı",
		"app_subtitle":          "DATABASE_URL, REDIS_URL ve RUSTFS_* için ortam varlık matrisi (SET / UNSET).",
		"app_secret_notice":     "Gizli değerler kesinlikle gösterilmez; yalnızca varlık durumu raporlanır.",
		"invalid_form":          "Gönderilen form verisi okunamadı.",
	}
}
