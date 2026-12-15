package mailer

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"

	"golang.org/x/oauth2"
)

const Google = "gmail-oauth"

func GoogleConfig() (*oauth2.Config, error) {
	cfg := &oauth2.Config{
		ClientID:     os.Getenv("PIGEON_GOOGLE_CLIENT_ID"),
		ClientSecret: os.Getenv("PIGEON_GOOGLE_CLIENT_SECRET"),
		RedirectURL:  os.Getenv("PIGEON_GOOGLE_REDIRECT_URI"),
		Endpoint:     oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token", AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       []string{"https://mail.google.com/"},
	}
	u, e := url.Parse(cfg.RedirectURL)
	if cfg.ClientID == "" || cfg.ClientSecret == "" || e != nil || u.Hostname() == "" || u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
		return nil, errors.New("configure PIGEON_GOOGLE_CLIENT_ID, PIGEON_GOOGLE_CLIENT_SECRET and PIGEON_GOOGLE_REDIRECT_URI (Pigeon HTTPS URL ending in / or http://localhost:PORT/)")
	}
	return cfg, nil
}

func (s *Service) googleToken(refresh string) (string, error) {
	cfg, err := GoogleConfig()
	if err != nil {
		return "", err
	}
	client, err := s.ProviderClient()
	if err != nil {
		return "", err
	}
	defer client.CloseIdleConnections()
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)
	token, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
	if err != nil || !token.Valid() {
		return "", errors.New("Google token refresh failed, check connectivity and authorization")
	}
	return token.AccessToken, nil
}

type xoauth2 struct{ user, access string }

func (x xoauth2) Start() (string, []byte, error) {
	if strings.ContainsAny(x.user, "\x01\r\n") {
		return "", nil, errors.New("invalid Google username")
	}
	return "XOAUTH2", []byte("user=" + x.user + "\x01auth=Bearer " + x.access + "\x01\x01"), nil
}
func (x xoauth2) Next([]byte) ([]byte, error) { return []byte{}, nil }
