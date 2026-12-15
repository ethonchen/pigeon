package mailer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/mail"
	"github.com/mars-base/pigeon/internal/proxy"
	"github.com/mars-base/pigeon/internal/store"
)

const Cloudflare = "cloudflare"

func ValidateWorker(base string) error {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return errors.New("Cloudflare requires an HTTPS Worker URL without credentials or query")
	}
	return nil
}

func (s *Service) ProviderClient() (*http.Client, error) {
	d, err := proxy.Load(s.Store)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{}
	if d != nil {
		tr.DialContext = d.DialContext
	}
	return &http.Client{Transport: tr, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

type worker struct {
	client            *http.Client
	base, token, site string
}

func (s *Service) workerFor(a *store.Account) (worker, error) {
	if err := ValidateWorker(a.IMAPHost); err != nil {
		return worker{}, err
	}
	secret, err := s.Store.AccountPassword(a.ID)
	if err != nil {
		return worker{}, err
	}
	token, site, _ := strings.Cut(secret, "\n")
	c, err := s.ProviderClient()
	return worker{c, strings.TrimRight(a.IMAPHost, "/"), token, site}, err
}
func (w worker) get(path string, v any) error {
	req, err := http.NewRequest("GET", w.base+"/api/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	if w.site != "" {
		req.Header.Set("x-custom-auth", w.site)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Cloudflare HTTP %d (check Worker URL, JWT and site password)", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v)
}

type workerMail struct {
	ID                   uint32
	Address, Raw, Source string
	Created              string `json:"created_at"`
	Unread               *int   `json:"is_unread"`
}

func (s *Service) cacheWorkerMail(a *store.Account, box int64, row workerMail) error {
	if row.Raw == "" || !strings.EqualFold(row.Address, a.Email) {
		return errors.New("invalid Cloudflare message or mailbox mismatch")
	}
	raw := []byte(row.Raw)
	received, _ := time.Parse("2006-01-02 15:04:05", row.Created)
	m, atts := messageFromFetch(a, box, &imapclient.FetchMessageBuffer{UID: imap.UID(row.ID), InternalDate: received}, raw)
	if r, err := mail.CreateReader(bytes.NewReader(raw)); err == nil {
		defer r.Close()
		h := r.Header
		m.Subject, _ = h.Subject()
		m.MessageID, _ = h.MessageID()
		if m.Date == 0 {
			if date, e := h.Date(); e == nil {
				m.Date = date.Unix()
			}
		}
		for key, dst := range map[string]*[]store.Address{"From": &m.From, "To": &m.To, "Cc": &m.Cc, "Reply-To": &m.ReplyTo} {
			list, _ := h.AddressList(key)
			for _, addr := range list {
				*dst = append(*dst, store.Address{Name: addr.Name, Address: addr.Address})
			}
		}
	}
	if len(m.From) == 0 {
		m.From = []store.Address{{Address: row.Source}}
	}
	if m.BodyText == "" && m.BodyHTML == "" && !m.HasAttachments {
		m.BodyText = row.Raw
	}
	m.Seen = row.Unread != nil && *row.Unread == 0
	if m.Seen {
		m.Flags = []string{`\Seen`}
	}
	var err error
	m.ThreadKey, err = s.resolveThreadKey(a.ID, m)
	if err != nil {
		return err
	}
	id, err := s.Store.UpsertMessageID(m)
	if err != nil {
		return err
	}
	if len(atts) > 0 {
		return s.Store.SaveMessageAttachments(id, atts)
	}
	return nil
}

func (s *Service) syncWorker(a *store.Account) (*SyncResult, error) {
	w, err := s.workerFor(a)
	if err != nil {
		return nil, err
	}
	defer w.client.CloseIdleConnections()
	return s.importWorker(a, w)
}

func (s *Service) importWorker(a *store.Account, w worker) (*SyncResult, error) {
	var settings struct{ Address string }
	if err := w.get("settings", &settings); err != nil {
		return nil, err
	}
	if !strings.EqualFold(settings.Address, a.Email) {
		return nil, errors.New("Cloudflare JWT belongs to another address")
	}
	id, err := s.Store.UpsertMailbox(&store.Mailbox{AccountID: a.ID, Name: "INBOX", Path: "INBOX", Delimiter: "/"})
	if err != nil {
		return nil, err
	}
	box, err := s.Store.GetMailbox(id)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{Mailbox: "INBOX", Mailboxes: 1}
	// Commit the high-water mark only after the entire descending scan succeeds.
	next := box.UIDNext
	const size = 10
	var previous uint32
pages:
	for off := 0; ; off += size {
		var page struct{ Results []workerMail }
		if err := w.get(fmt.Sprintf("mails?limit=%d&offset=%d", size, off), &page); err != nil {
			return nil, err
		}
		if page.Results == nil {
			return nil, errors.New("invalid Cloudflare mail list")
		}
		for _, row := range page.Results {
			if row.ID == 0 {
				return nil, errors.New("invalid Cloudflare message id")
			}
			if int64(row.ID) < box.UIDNext {
				break pages
			}
			if previous != 0 && row.ID >= previous {
				return nil, errors.New("Cloudflare inbox changed during pagination, retry sync")
			}
			previous = row.ID
			next = max(next, int64(row.ID)+1)
			cached, err := s.Store.MessageUIDsInRange(id, row.ID, row.ID)
			if err != nil {
				return nil, err
			}
			if len(cached) > 0 {
				continue
			}
			if err := s.cacheWorkerMail(a, id, row); err != nil {
				return nil, err
			}
			res.NewMessages++
		}
		if len(page.Results) < size {
			break
		}
	}
	res.Total, res.Unread, err = s.Store.RefreshLocalCounts(id)
	if err != nil {
		return nil, err
	}
	return res, s.Store.UpdateMailboxSyncState(id, 1, next, time.Now().Unix())
}
