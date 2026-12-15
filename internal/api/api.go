// Package api exposes Pigeon's REST API, the MCP endpoint and the embedded
// web UI.
package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mars-base/pigeon/internal/detect"
	"github.com/mars-base/pigeon/internal/i18n"
	"github.com/mars-base/pigeon/internal/mailer"
	"github.com/mars-base/pigeon/internal/mcpsrv"
	"github.com/mars-base/pigeon/internal/proxy"
	"github.com/mars-base/pigeon/internal/store"
)

const (
	sessionCookieName = "pigeon_token"
	sessionMaxAge     = 30 * 24 * 60 * 60 // seconds
)

type Server struct {
	Store   *store.Store
	Mailer  *mailer.Service
	Log     *slog.Logger
	Version string
	Web     fs.FS
	dev     *devReloader
	purge   *purgeManager

	updateMu         sync.Mutex
	updateAt         time.Time
	updateTag        string
	updateURL        string
	updateRefreshing bool
}

func New(st *store.Store, m *mailer.Service, log *slog.Logger, version string, web fs.FS) *Server {
	return &Server{Store: st, Mailer: m, Log: log, Version: version, Web: web, purge: &purgeManager{}}
}

// EnableDevReload serves the web UI with caching disabled and reloads
// connected browsers whenever a file in the web directory changes.
func (s *Server) EnableDevReload() *Server {
	s.dev = newDevReloader()
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.auth(s.handleMeta))
	mux.HandleFunc("GET /api/update", s.auth(s.handleCheckUpdate))

	mux.HandleFunc("POST /api/session", s.handleCreateSession)
	mux.HandleFunc("DELETE /api/session", s.handleDeleteSession)

	mux.HandleFunc("GET /api/settings", s.auth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.auth(s.handleUpdateSettings))

	mux.HandleFunc("POST /api/google", s.auth(s.handleGoogle))
	mux.HandleFunc("GET /api/accounts", s.auth(s.handleListAccounts))
	mux.HandleFunc("POST /api/accounts", s.auth(s.handleCreateAccount))
	mux.HandleFunc("PUT /api/accounts/{id}", s.auth(s.handleUpdateAccount))
	mux.HandleFunc("PATCH /api/accounts/{id}", s.auth(s.handlePatchAccount))
	mux.HandleFunc("DELETE /api/accounts/{id}", s.auth(s.handleDeleteAccount))
	mux.HandleFunc("POST /api/accounts/{id}/purge", s.auth(s.handleStartPurge))
	mux.HandleFunc("GET /api/accounts/{id}/purge", s.auth(s.handleGetPurge))
	mux.HandleFunc("DELETE /api/accounts/{id}/purge", s.auth(s.handleCancelPurge))
	mux.HandleFunc("POST /api/accounts/{id}/sync", s.auth(s.handleSync))
	mux.HandleFunc("GET /api/accounts/{id}/mailboxes", s.auth(s.handleListMailboxes))
	mux.HandleFunc("POST /api/accounts/{id}/send", s.auth(s.handleSend))
	mux.HandleFunc("POST /api/accounts/{id}/draft", s.auth(s.handleSaveDraft))

	mux.HandleFunc("GET /api/mailboxes/{id}/messages", s.auth(s.handleListMessages))
	mux.HandleFunc("GET /api/mailboxes/{id}/threads", s.auth(s.handleListThreads))
	mux.HandleFunc("POST /api/mailboxes/{id}/fetch-older", s.auth(s.handleFetchOlder))
	mux.HandleFunc("GET /api/inbox/messages", s.auth(s.handleListInboxMessages))
	mux.HandleFunc("GET /api/starred/messages", s.auth(s.handleListStarredMessages))
	mux.HandleFunc("GET /api/messages/{id}", s.auth(s.handleGetMessage))
	mux.HandleFunc("GET /api/messages/{id}/raw", s.auth(s.handleGetRawMessage))
	mux.HandleFunc("POST /api/messages/{id}/flags", s.auth(s.handleSetFlags))
	mux.HandleFunc("DELETE /api/messages/{id}", s.auth(s.handleDeleteMessage))
	mux.HandleFunc("POST /api/messages/{id}/move", s.auth(s.handleMoveMessage))
	mux.HandleFunc("GET /api/attachments/{id}", s.auth(s.handleGetAttachment))
	mux.HandleFunc("GET /api/search", s.auth(s.handleSearch))
	mux.HandleFunc("GET /api/contacts", s.auth(s.handleContacts))

	mux.HandleFunc("GET /api/tokens", s.auth(s.handleListTokens))
	mux.HandleFunc("POST /api/tokens", s.auth(s.handleCreateToken))
	mux.HandleFunc("DELETE /api/tokens/{id}", s.auth(s.handleDeleteToken))

	mux.HandleFunc("GET /api/detect", s.auth(s.handleDetect))

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpsrv.New(s.Store, s.Mailer, s.Version)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: s.Log})
	mux.Handle("GET /mcp", s.authHandler(mcpHandler))
	mux.Handle("POST /mcp", s.authHandler(mcpHandler))
	mux.Handle("DELETE /mcp", s.authHandler(mcpHandler))

	if s.dev != nil {
		go s.dev.watch(s.Web)
		mux.HandleFunc("GET /__reload", s.dev.handleSSE)
		mux.HandleFunc("GET /__reload.js", s.dev.handleScript)
		mux.Handle("GET /", s.dev.static(s.Web))
	} else {
		mux.Handle("GET /", etagAssets(s.Web, http.FileServerFS(s.Web)))
	}

	return s.cors(s.logRequests(mux))
}

// ---- middleware ----

// etagAssets adds a content-hash ETag and forces revalidation on embedded UI
// files. Embedded files carry no modification time, so without this browsers
// may keep serving a stale app.js from a previous binary.
func etagAssets(webFS fs.FS, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if data, err := fs.ReadFile(webFS, name); err == nil {
			sum := sha256.Sum256(data)
			etag := `"` + hex.EncodeToString(sum[:8]) + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(r *http.Request) bool {
	ip := net.ParseIP(remoteHost(r))
	return ip != nil && ip.IsLoopback()
}

// auth requires a valid bearer token or signed-in browser session. Loopback
// requests without credentials pass; credentials presented on any request,
// loopback included, must validate so expired tokens never work.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		var cookie *http.Cookie
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			cookie = c
		}
		if token == "" && cookie == nil {
			if isLoopback(r) {
				next(w, r)
				return
			}
			writeError(w, http.StatusUnauthorized, "unauthorized: sign in on the web UI or pass a valid API token as a bearer token")
			return
		}
		if token != "" && s.Store.ValidateToken(token) {
			next(w, r)
			return
		}
		if cookie != nil && s.Store.ValidateToken(cookie.Value) {
			if !originAllowed(r) {
				writeError(w, http.StatusForbidden, "forbidden: cross-origin request with cookie authentication")
				return
			}
			next(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized: invalid or expired token")
	}
}

func (s *Server) authHandler(next http.Handler) http.HandlerFunc {
	return s.auth(next.ServeHTTP)
}

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if v, ok := strings.CutPrefix(auth, "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func requestIsSecure(r *http.Request) bool {
	return r.TLS != nil ||
		strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   requestIsSecure(r),
	}
}

// originAllowed guards cookie-authenticated unsafe requests against CSRF.
// Browsers send Origin on cross-origin writes, so a mismatch with the request
// Host is rejected; requests without Origin (curl, MCP clients) pass.
func originAllowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		s.Log.Info("http", "method", r.Method, "remote", remoteHost(r), "path", r.URL.Path, "status", sw.status,
			"dur", time.Since(start).Round(time.Millisecond))
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readJSONLimit(w, r, v, 1<<20)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// ---- meta ----

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.Version})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":   s.Version,
		"loopback":  isLoopback(r),
		"connected": true,
		"langs":     i18n.Supported,
	})
}

// ---- sessions ----

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" || !s.Store.ValidateToken(token) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	http.SetCookie(w, sessionCookie(r, token, sessionMaxAge))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, sessionCookie(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

// ---- settings ----

// Allowed auto-sync intervals: off, 30 s, 1, 2, 5 and 15 minutes.
var refreshIntervals = map[int64]bool{0: true, 30000: true, 60000: true, 120000: true, 300000: true, 900000: true}

// Allowed server-side sync intervals (used while no browser is watching): off,
// 5, 15, 30 and 60 minutes.
var serverSyncIntervals = map[int64]bool{0: true, 300000: true, 900000: true, 1800000: true, 3600000: true}

type settingsPayload struct {
	Lang                 string `json:"lang"`
	RefreshIntervalMs    int64  `json:"refreshIntervalMs"`
	ImagesBanner         bool   `json:"imagesBanner"`
	GroupBySender        bool   `json:"groupBySender"`
	UnifiedInbox         bool   `json:"unifiedInbox"`
	ThreadView           bool   `json:"threadView"`
	ServerSyncIntervalMs int64  `json:"serverSyncIntervalMs"`
	NotifyNewMail        bool   `json:"notifyNewMail"`
	ProxyEnabled         bool   `json:"proxyEnabled"`
	ProxyType            string `json:"proxyType"`
	ProxyHost            string `json:"proxyHost"`
	ProxyPort            int64  `json:"proxyPort"`
	ProxyUsername        string `json:"proxyUsername"`
	// ProxyPasswordSet reports whether a password is stored. The password
	// itself is never returned.
	ProxyPasswordSet bool `json:"proxyPasswordSet"`
}

// settingsPayloadFrom follows the existing "invalid values fall back to the
// default" style. proxyPasswordSet is passed in because the password lives in
// the encrypted secret table, not in m.
func settingsPayloadFrom(m map[string]string, proxyPasswordSet bool) settingsPayload {
	out := settingsPayload{
		Lang:              i18n.Default,
		RefreshIntervalMs: 60000,
		ProxyType:         "socks5",
		ProxyPort:         1080,
		ProxyPasswordSet:  proxyPasswordSet,
	}
	if i18n.Valid(m["lang"]) {
		out.Lang = m["lang"]
	}
	if n, err := strconv.ParseInt(m["refreshIntervalMs"], 10, 64); err == nil && refreshIntervals[n] {
		out.RefreshIntervalMs = n
	}
	out.ImagesBanner = m["imagesBanner"] == "true"
	out.GroupBySender = m["groupBySender"] == "true"
	out.UnifiedInbox = m["unifiedInbox"] == "true"
	out.ThreadView = m["threadView"] == "true"
	if n, err := strconv.ParseInt(m["serverSyncIntervalMs"], 10, 64); err == nil && serverSyncIntervals[n] {
		out.ServerSyncIntervalMs = n
	}
	out.NotifyNewMail = m["notifyNewMail"] == "true"
	out.ProxyEnabled = m[proxy.KeyEnabled] == "true"
	if t := m[proxy.KeyType]; t == "socks5" || t == "http" {
		out.ProxyType = t
	}
	out.ProxyHost = m[proxy.KeyHost]
	out.ProxyUsername = m[proxy.KeyUsername]
	if n, err := strconv.ParseInt(m[proxy.KeyPort], 10, 64); err == nil && n > 0 && n <= 65535 {
		out.ProxyPort = n
	}
	return out
}

func (s *Server) readSettings() (settingsPayload, error) {
	m, err := s.Store.Settings()
	if err != nil {
		return settingsPayload{}, err
	}
	pw, err := s.Store.SecretSetting(proxy.SecretKey)
	if err != nil {
		return settingsPayload{}, err
	}
	return settingsPayloadFrom(m, pw != ""), nil
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.readSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Lang                 *string `json:"lang"`
		RefreshIntervalMs    *int64  `json:"refreshIntervalMs"`
		ImagesBanner         *bool   `json:"imagesBanner"`
		GroupBySender        *bool   `json:"groupBySender"`
		UnifiedInbox         *bool   `json:"unifiedInbox"`
		ThreadView           *bool   `json:"threadView"`
		ServerSyncIntervalMs *int64  `json:"serverSyncIntervalMs"`
		NotifyNewMail        *bool   `json:"notifyNewMail"`
		ProxyEnabled         *bool   `json:"proxyEnabled"`
		ProxyType            *string `json:"proxyType"`
		ProxyHost            *string `json:"proxyHost"`
		ProxyPort            *int64  `json:"proxyPort"`
		ProxyUsername        *string `json:"proxyUsername"`
		// ProxyPassword: nil keeps the stored password, "" clears it.
		ProxyPassword *string `json:"proxyPassword"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	// The proxy can redirect every mail credential through a server of the
	// caller's choosing, so only the loopback host may change it.
	touchesProxy := req.ProxyEnabled != nil || req.ProxyType != nil || req.ProxyHost != nil ||
		req.ProxyPort != nil || req.ProxyUsername != nil || req.ProxyPassword != nil
	if touchesProxy && !isLoopback(r) {
		writeError(w, http.StatusForbidden, "changing the proxy is only allowed from loopback (127.0.0.1)")
		return
	}

	patch := make(map[string]string, 8)
	if req.Lang != nil {
		if !i18n.Valid(*req.Lang) {
			writeError(w, http.StatusBadRequest, "lang must be one of: "+i18n.CodesCSV())
			return
		}
		patch["lang"] = *req.Lang
	}
	if req.RefreshIntervalMs != nil {
		if !refreshIntervals[*req.RefreshIntervalMs] {
			writeError(w, http.StatusBadRequest, "unsupported refreshIntervalMs: use 0 (off), 30000, 60000, 120000, 300000 or 900000")
			return
		}
		patch["refreshIntervalMs"] = strconv.FormatInt(*req.RefreshIntervalMs, 10)
	}
	if req.ImagesBanner != nil {
		patch["imagesBanner"] = strconv.FormatBool(*req.ImagesBanner)
	}
	if req.GroupBySender != nil {
		patch["groupBySender"] = strconv.FormatBool(*req.GroupBySender)
	}
	if req.UnifiedInbox != nil {
		patch["unifiedInbox"] = strconv.FormatBool(*req.UnifiedInbox)
	}
	if req.ThreadView != nil {
		patch["threadView"] = strconv.FormatBool(*req.ThreadView)
	}
	if req.ServerSyncIntervalMs != nil {
		if !serverSyncIntervals[*req.ServerSyncIntervalMs] {
			writeError(w, http.StatusBadRequest, "unsupported serverSyncIntervalMs: use 0 (off), 300000, 900000, 1800000 or 3600000")
			return
		}
		patch["serverSyncIntervalMs"] = strconv.FormatInt(*req.ServerSyncIntervalMs, 10)
	}
	if req.NotifyNewMail != nil {
		patch["notifyNewMail"] = strconv.FormatBool(*req.NotifyNewMail)
	}
	if req.ProxyEnabled != nil {
		patch[proxy.KeyEnabled] = strconv.FormatBool(*req.ProxyEnabled)
	}
	if req.ProxyType != nil {
		patch[proxy.KeyType] = *req.ProxyType
	}
	if req.ProxyHost != nil {
		patch[proxy.KeyHost] = strings.TrimSpace(*req.ProxyHost)
	}
	if req.ProxyPort != nil {
		if *req.ProxyPort < 1 || *req.ProxyPort > 65535 {
			writeError(w, http.StatusBadRequest, "proxyPort must be between 1 and 65535")
			return
		}
		patch[proxy.KeyPort] = strconv.FormatInt(*req.ProxyPort, 10)
	}
	if req.ProxyUsername != nil {
		patch[proxy.KeyUsername] = *req.ProxyUsername
	}

	if touchesProxy {
		// Validate the settings as they would be after the patch, using the
		// same pure function the mailer uses, so an inconsistent combination
		// (enabled with an empty host, say) is rejected instead of stored.
		current, err := s.Store.Settings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		effective := make(map[string]string, len(current)+len(patch))
		maps.Copy(effective, current)
		maps.Copy(effective, patch)
		password, err := s.Store.SecretSetting(proxy.SecretKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if req.ProxyPassword != nil {
			password = *req.ProxyPassword
		}
		if _, err := proxy.FromSettings(effective, password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if len(patch) > 0 || req.ProxyPassword != nil {
		if err := s.Store.UpdateSettingsAndSecret(patch, proxy.SecretKey, req.ProxyPassword); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	out, err := s.readSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- accounts ----

type accountRequest struct {
	store.Account
	Password string `json:"password"`
}

func normalizeAccount(a *store.Account) {
	if a.Name == "" {
		a.Name = a.Email
		if i := strings.LastIndex(a.Email, "@"); i > 0 {
			a.Name = a.Email[:i]
		}
	}
	if a.Username == "" {
		a.Username = a.Email
	}
	if a.IMAPPort == 0 {
		a.IMAPPort = 993
	}
	if a.IMAPSecurity == "" {
		a.IMAPSecurity = "tls"
	}
	if a.SMTPPort == 0 {
		a.SMTPPort = 465
	}
	if a.SMTPSecurity == "" {
		a.SMTPSecurity = "tls"
	}
	if a.SentMailbox == "" {
		a.SentMailbox = "Sent"
	}
}

func validateAccount(a *store.Account) error {
	if _, err := mail.ParseAddress(a.Email); err != nil {
		return fmt.Errorf("invalid email address %q", a.Email)
	}
	if a.IMAPSecurity == mailer.Cloudflare {
		return mailer.ValidateWorker(a.IMAPHost)
	}
	if a.IMAPSecurity == mailer.Google {
		if a.IMAPHost != "imap.gmail.com" || a.IMAPPort != 993 || a.Username != a.Email {
			return errors.New("invalid Gmail settings")
		}
		return nil
	}
	if a.IMAPHost == "" || a.SMTPHost == "" {
		return errors.New("imapHost and smtpHost are required")
	}
	if a.IMAPPort < 1 || a.IMAPPort > 65535 || a.SMTPPort < 1 || a.SMTPPort > 65535 {
		return errors.New("ports must be between 1 and 65535")
	}
	for _, sec := range []string{a.IMAPSecurity, a.SMTPSecurity} {
		switch sec {
		case "tls", "starttls", "none":
		default:
			return fmt.Errorf("invalid security mode %q (want tls, starttls or none)", sec)
		}
	}
	return nil
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.Store.ListAccounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var req accountRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.IMAPSecurity == mailer.Google {
		writeError(w, 400, "use Google sign-in")
		return
	}
	normalizeAccount(&req.Account)
	if err := validateAccount(&req.Account); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "password is required")
		return
	}
	if _, err := s.Store.CreateAccount(&req.Account, req.Password); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, req.Account)
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var req accountRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.Account.ID = id
	normalizeAccount(&req.Account)
	if err := validateAccount(&req.Account); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	old, err := s.Store.GetAccount(id)
	if err != nil {
		writeError(w, 404, "account not found")
		return
	}
	if old.IMAPSecurity == mailer.Google || req.IMAPSecurity == mailer.Google || ((old.IMAPSecurity == mailer.Cloudflare || req.IMAPSecurity == mailer.Cloudflare) && (req.IMAPSecurity != old.IMAPSecurity || old.IMAPHost != req.IMAPHost || old.Email != req.Email)) {
		writeError(w, 400, "cannot change provider or credential destination")
		return
	}
	var password *string
	if req.Password != "" {
		password = &req.Password
	}
	if err := s.Store.UpdateAccount(&req.Account, password); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	saved, err := s.Store.GetAccount(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// handlePatchAccount changes the display name, the stored password, and/or the
// lock flag, so callers do not need to resend the full account payload.
func (s *Server) handlePatchAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var req struct {
		Name      *string `json:"name"`
		Password  *string `json:"password"`
		Locked    *bool   `json:"locked"`
		Signature *string `json:"signature"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Password == nil && req.Locked == nil && req.Signature == nil {
		writeError(w, http.StatusBadRequest, "name, password, locked or signature is required")
		return
	}
	// The lock flag guards local deletion; only the loopback host may change it.
	if req.Locked != nil && !isLoopback(r) {
		writeError(w, http.StatusForbidden, "changing the lock is only allowed from loopback (127.0.0.1)")
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		if err := s.Store.UpdateAccountName(id, name); err != nil {
			s.writeAccountUpdateError(w, err)
			return
		}
	}
	if req.Password != nil {
		if *req.Password == "" {
			writeError(w, http.StatusBadRequest, "password is required")
			return
		}
		if err := s.Store.UpdateAccountPassword(id, *req.Password); err != nil {
			s.writeAccountUpdateError(w, err)
			return
		}
	}
	if req.Locked != nil {
		if err := s.Store.SetAccountLocked(id, *req.Locked); err != nil {
			s.writeAccountUpdateError(w, err)
			return
		}
	}
	if req.Signature != nil {
		if err := s.Store.UpdateAccountSignature(id, *req.Signature); err != nil {
			s.writeAccountUpdateError(w, err)
			return
		}
	}
	saved, err := s.Store.GetAccount(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) writeAccountUpdateError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	acct, err := s.Store.GetAccount(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if acct.Locked {
		writeError(w, http.StatusConflict, "account is locked; unlock it first")
		return
	}
	if err := s.Store.DeleteAccount(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var req struct {
		Mailbox string `json:"mailbox"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	res, err := s.Mailer.SyncAccount(id, req.Mailbox)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFetchOlder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid mailbox id")
		return
	}
	var req struct {
		Limit int `json:"limit"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	res, err := s.Mailer.FetchOlder(id, req.Limit)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "mailbox not found")
		case errors.Is(err, mailer.ErrUIDValidityChanged):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListMailboxes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	mailboxes, err := s.Store.ListMailboxes(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mailboxes)
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var req mailer.SendRequest
	if !readJSONLimit(w, r, &req, 36<<20) {
		return
	}
	res, err := s.Mailer.Send(r.Context(), id, req)
	if err != nil {
		if errors.Is(err, mailer.ErrInvalidSendRequest) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	var req mailer.SendRequest
	if !readJSONLimit(w, r, &req, 36<<20) {
		return
	}
	res, err := s.Mailer.SaveDraft(r.Context(), id, req)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, res)
	case errors.Is(err, mailer.ErrInvalidSendRequest):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, mailer.ErrNoDrafts):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "no_drafts"})
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "account not found")
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

// ---- messages ----

func listOptionsFrom(r *http.Request) store.ListOptions {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	return store.ListOptions{
		Limit:      limit,
		Offset:     offset,
		Query:      q.Get("q"),
		UnseenOnly: q.Get("unseen") == "1" || q.Get("unseen") == "true",
		Since:      since,
	}
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid mailbox id")
		return
	}
	messages, err := s.Store.ListMessages(id, listOptionsFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid mailbox id")
		return
	}
	threads, err := s.Store.QueryThreads(id, listOptionsFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, threads)
}

func (s *Server) handleListInboxMessages(w http.ResponseWriter, r *http.Request) {
	messages, err := s.Store.ListInboxMessages(listOptionsFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

func (s *Server) handleListStarredMessages(w http.ResponseWriter, r *http.Request) {
	messages, err := s.Store.ListStarredMessages(listOptionsFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid message id")
		return
	}
	msg, err := s.Store.GetMessage(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "message not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !msg.BodyLoaded {
		if err := s.Mailer.EnsureBody(msg); err != nil {
			s.Log.Warn("fetch message body", "id", id, "error", err)
			msg.BodyError = err.Error()
		} else if refreshed, err := s.Store.GetMessage(id); err == nil {
			msg = refreshed
		}
	}
	if msg.HasAttachments {
		if err := s.Mailer.EnsureAttachments(msg); err != nil {
			s.Log.Warn("fetch message attachments", "id", id, "error", err)
		}
		if atts, err := s.Store.ListMessageAttachments(id); err == nil {
			msg.Attachments = atts
		} else {
			s.Log.Warn("list message attachments", "id", id, "error", err)
		}
	}
	writeJSON(w, http.StatusOK, msg)
}

// handleGetRawMessage streams the original RFC822 source as an .eml
// download for "forward as attachment". Unlike the detail endpoint it does
// not cache anything locally.
func (s *Server) handleGetRawMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid message id")
		return
	}
	msg, err := s.Store.GetMessage(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "message not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	raw, err := s.Mailer.FetchRaw(id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "message not found")
		case errors.Is(err, mailer.ErrUIDValidityChanged):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "uid_validity_changed"})
		default:
			s.Log.Warn("fetch raw message", "id", id, "error", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "raw_fetch_failed"})
		}
		return
	}
	filename := rawFilename(msg)
	w.Header().Set("Content-Type", "message/rfc822")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filename, time.Time{}, bytes.NewReader(raw))
}

// rawFilename derives a filesystem-safe .eml name from the subject, keeping
// letters (including CJK), digits and a few harmless separators.
func rawFilename(msg *store.Message) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(msg.Subject) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == ' ' || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		}
	}
	name := strings.TrimSpace(b.String())
	name = strings.Trim(name, "._-")
	if limit := []rune(name); len(limit) > 80 {
		name = strings.TrimSpace(string(limit[:80]))
	}
	if name == "" {
		name = "message-" + strconv.FormatInt(msg.ID, 10)
	}
	return name + ".eml"
}

// handleGetAttachment streams one stored attachment; the detail endpoint
// carries only metadata, so large files load on demand.
func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid attachment id")
		return
	}
	att, data, err := s.Store.GetAttachment(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "attachment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if att.ContentType != "" {
		w.Header().Set("Content-Type", att.ContentType)
	}
	if att.Filename != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": att.Filename}))
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, att.Filename, time.Time{}, bytes.NewReader(data))
}

func (s *Server) handleSetFlags(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid message id")
		return
	}
	var req struct {
		Seen    *bool `json:"seen"`
		Flagged *bool `json:"flagged"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Seen == nil && req.Flagged == nil {
		writeError(w, http.StatusBadRequest, "nothing to update: pass seen and/or flagged")
		return
	}
	msg, err := s.Mailer.SetFlags(id, req.Seen, req.Flagged)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "message not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid message id")
		return
	}
	perm := r.URL.Query().Get("permanent")
	permanent := perm == "1" || perm == "true"
	err := s.Mailer.DeleteMessage(id, permanent)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "message not found")
	case errors.Is(err, mailer.ErrAccountLocked):
		writeError(w, http.StatusLocked, err.Error())
	case errors.Is(err, mailer.ErrNoTrash):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "no_trash"})
	case errors.Is(err, mailer.ErrUIDValidityChanged):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, mailer.ErrDeleteRemote):
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// handleMoveMessage moves a message into another mailbox of its account.
// Locked accounts may still move messages; only deletion is blocked.
func (s *Server) handleMoveMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid message id")
		return
	}
	var req struct {
		MailboxID int64 `json:"mailboxId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.MailboxID <= 0 {
		writeError(w, http.StatusBadRequest, "mailboxId is required")
		return
	}
	msg, err := s.Mailer.MoveMessage(id, req.MailboxID)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "message or mailbox not found")
	case errors.Is(err, mailer.ErrMoveCrossAccount):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, mailer.ErrUIDValidityChanged):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, mailer.ErrMoveRemote):
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	opts, errMsg := searchOptionsFrom(r)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	messages, err := s.Store.SearchMessages(opts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	contacts, err := s.Store.Contacts(q, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, contacts)
}

func searchOptionsFrom(r *http.Request) (store.SearchOptions, string) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	until, _ := strconv.ParseInt(q.Get("until"), 10, 64)
	accountID, _ := strconv.ParseInt(q.Get("account"), 10, 64)
	opts := store.SearchOptions{
		Query:     q.Get("q"),
		From:      q.Get("from"),
		Subject:   q.Get("subject"),
		Body:      q.Get("body") == "1" || q.Get("body") == "true",
		Since:     since,
		Until:     until,
		AccountID: accountID,
		Limit:     limit,
		Offset:    offset,
	}
	if strings.TrimSpace(opts.Query) == "" && strings.TrimSpace(opts.From) == "" &&
		strings.TrimSpace(opts.Subject) == "" && since <= 0 && until <= 0 {
		return opts, "q, from, subject, since or until is required"
	}
	if since > 0 && until > 0 && since > until {
		return opts, "since must not be after until"
	}
	return opts, ""
}

// ---- tokens ----

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.Store.ListTokens()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		ExpireDays int    `json:"expireDays"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ExpireDays < 0 {
		writeError(w, http.StatusBadRequest, "expireDays must be >= 0")
		return
	}
	var expiresAt int64
	if req.ExpireDays > 0 {
		expiresAt = time.Now().AddDate(0, 0, req.ExpireDays).Unix()
	}
	token, tok, err := s.Store.CreateToken(req.Name, expiresAt)
	if err != nil {
		if errors.Is(err, store.ErrInvalidTokenName) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": token, "id": tok.ID, "name": tok.Name, "expiresAt": tok.ExpiresAt,
	})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.RevokeToken(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- provider detection ----

func (s *Server) handleDetect(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	if email == "" {
		writeError(w, http.StatusBadRequest, "email is required")
		return
	}
	res, err := detect.Detect(r.Context(), email, s.outboundDialFunc())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// outboundDialFunc returns a dialer that routes provider hostname probes
// through the configured outbound proxy, or nil to connect directly.
func (s *Server) outboundDialFunc() detect.DialFunc {
	d, err := proxy.Load(s.Store)
	if err != nil || d == nil {
		return nil
	}
	return d.DialContext
}
