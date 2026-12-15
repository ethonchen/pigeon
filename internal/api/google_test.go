package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func TestGoogleAuthorization(t *testing.T) {
	_, h := newTestHandler(t)
	t.Setenv("PIGEON_GOOGLE_CLIENT_ID", "client")
	t.Setenv("PIGEON_GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("PIGEON_GOOGLE_REDIRECT_URI", "https://example.com/")
	rec := request(t, h, "POST", "/api/google", map[string]string{"email": "a@gmail.com"}, loopbackAddr, "")
	var link struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil || rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	u, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || q.Get("state") != googleState(cookies[0].Value) || q.Get("access_type") != "offline" || q.Get("code_challenge_method") != "S256" || q.Get("client_secret") != "" {
		t.Fatal("invalid OAuth request")
	}
	rec = do(t, h, "POST", "/api/google", map[string]string{"state": "wrong", "code": "bad"}, loopbackAddr, func(r *http.Request) { r.AddCookie(cookies[0]) })
	if rec.Code != 400 {
		t.Fatal(rec.Code)
	}
}
