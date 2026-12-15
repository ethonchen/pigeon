package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/mars-base/pigeon/internal/mailer"
	"github.com/mars-base/pigeon/internal/store"
	"golang.org/x/oauth2"
)

func googleState(verifier string) string {
	digest := sha256.Sum256([]byte("state:" + verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// Both legs require Pigeon's normal session. The verifier stays in an
// HttpOnly cookie while Google redirects the browser back to the app.
func (s *Server) handleGoogle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := mailer.GoogleConfig()
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	u, _ := url.Parse(cfg.RedirectURL)
	if !originAllowed(r) || !strings.EqualFold(r.Host, u.Host) {
		writeError(w, 403, "open Pigeon at the configured Google redirect address")
		return
	}
	var req struct{ Code, State, Email string }
	if !readJSON(w, r, &req) {
		return
	}
	cookie := &http.Cookie{Name: "pigeon_google_pkce", Path: "/api/google", Secure: u.Scheme == "https", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 600}
	if req.Code == "" {
		cookie.Value = oauth2.GenerateVerifier()
		http.SetCookie(w, cookie)
		link := cfg.AuthCodeURL(googleState(cookie.Value), oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"), oauth2.SetAuthURLParam("login_hint", req.Email), oauth2.S256ChallengeOption(cookie.Value))
		writeJSON(w, 200, map[string]string{"url": link})
		return
	}
	saved, err := r.Cookie(cookie.Name)
	if err != nil || saved.Value == "" || req.State != googleState(saved.Value) {
		writeError(w, 400, "Google authorization expired or state mismatch")
		return
	}
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	a := store.Account{Email: req.Email, Username: req.Email, IMAPHost: "imap.gmail.com", IMAPSecurity: mailer.Google, SMTPHost: "smtp.gmail.com"}
	normalizeAccount(&a)
	if err := validateAccount(&a); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	client, err := s.Mailer.ProviderClient()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	defer client.CloseIdleConnections()
	token, err := cfg.Exchange(context.WithValue(r.Context(), oauth2.HTTPClient, client), req.Code, oauth2.VerifierOption(saved.Value))
	if err != nil || token.RefreshToken == "" {
		writeError(w, 400, "Google offline authorization failed, retry with consent")
		return
	}
	if _, err := s.Store.CreateAccount(&a, token.RefreshToken); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, a)
}
