package mailer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/mars-base/pigeon/internal/store"
)

func TestWorkerRecovery(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, nil)
	a := &store.Account{Email: "test@example.org", IMAPSecurity: Cloudflare}
	if _, err := st.CreateAccount(a, "secret"); err != nil {
		t.Fatal(err)
	}
	fail := true
	count := 13
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("x-custom-auth") != "site" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/api/settings" {
			fmt.Fprint(w, `{"address":"test@example.org"}`)
			return
		}
		if r.URL.Path != "/api/mails" {
			w.WriteHeader(404)
			return
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if fail && offset > 0 {
			w.WriteHeader(503)
			return
		}
		rows := []workerMail{}
		for i := count - offset; i > 0 && len(rows) < 10; i-- {
			rows = append(rows, workerMail{ID: uint32(i), Address: "test@example.org", Raw: "From: Sender <sender@example.org>\r\nSubject: =?UTF-8?B?5rWL6K+V?=\r\nContent-Type: text/plain\r\n\r\nHello"})
		}
		json.NewEncoder(w).Encode(map[string]any{"results": rows})
	}))
	defer server.Close()
	w := worker{server.Client(), server.URL, "secret", "site"}
	if _, err = s.importWorker(a, w); err == nil {
		t.Fatal("expected interruption")
	}
	fail = false
	res, err := s.importWorker(a, w)
	if err != nil || res.Total != 13 || res.NewMessages != 3 {
		t.Fatal(res, err)
	}
	box, err := st.GetMailboxByPath(a.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := st.ListMessages(box.ID, store.ListOptions{})
	if err != nil || len(msgs) != 13 || msgs[0].Subject != "测试" || msgs[0].Snippet != "Hello" {
		t.Fatal(err, msgs)
	}
	yes := true
	if _, err = s.SetFlags(msgs[0].ID, &yes, &yes); err != nil {
		t.Fatal(err)
	}
	count++
	res, err = s.importWorker(a, w)
	if err != nil || res.NewMessages != 1 || res.Unread != 13 || res.Total != 14 {
		t.Fatal(res, err)
	}
	res, err = s.importWorker(a, w)
	if err != nil || res.NewMessages != 0 {
		t.Fatal(res, err)
	}
	a.Email = "wrong@example.org"
	if _, err = s.importWorker(a, w); err == nil {
		t.Fatal("accepted mismatched address")
	}
}
func TestProviderCredentials(t *testing.T) {
	for _, u := range []string{"http://example.org", "https://user:pass@example.org", "https://example.org/?secret"} {
		if ValidateWorker(u) == nil {
			t.Fatal(u)
		}
	}
	mech, b, err := (xoauth2{"a@gmail.com", "access"}).Start()
	if err != nil || mech != "XOAUTH2" || string(b) != "user=a@gmail.com\x01auth=Bearer access\x01\x01" {
		t.Fatal("bad SASL response")
	}
}
