// Package mailer synchronizes IMAP mailboxes into the local store and sends
// mail over SMTP. Bodies are fetched lazily when a message is opened.
package mailer

import (
	"bytes"
	"cmp"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	mailparse "github.com/emersion/go-message/mail"

	"github.com/mars-base/pigeon/internal/proxy"
	"github.com/mars-base/pigeon/internal/store"
	"github.com/mars-base/pigeon/internal/version"
)

const (
	initialFetchDays = 7   // first sync fetches mail received within this window
	olderWalkDays    = 7   // backfill steps back day by day, this many days per call
	maxIncremental   = 200 // UIDs per FETCH when catching up after a long absence
	bodyFetchLimit   = 200 // batches up to this size also fetch bodies
	maxTextBytes     = 256 << 10
	maxHTMLBytes     = 1 << 20
	maxSnippetRunes  = 180
	maxAttachBytes   = 25 << 20 // per-attachment cap for local storage
)

// imapReplyTimeout caps how long one IMAP command may go unanswered. The
// go-imap client clears its read deadline between responses, so a server that
// stops responding mid-session would block the command forever -- and since
// syncs share one mutex, every other account's sync with it.
const (
	imapReplyTimeout  = 60 * time.Second
	imapAppendTimeout = 3 * time.Minute
)

// ErrUIDValidityChanged reports that the server reset the mailbox UID space,
// so the local cache is stale and a regular sync is required first.
var ErrUIDValidityChanged = errors.New("mailbox uidvalidity changed; run a sync first")

// ErrNoTrash reports that the account has no mailbox flagged \Trash, so a
// regular delete cannot move the message anywhere; callers can retry with a
// permanent delete.
var ErrNoTrash = errors.New("account has no Trash mailbox; retry with permanent=true to delete permanently")

// ErrDeleteRemote reports that deleting on the IMAP server failed. The local
// cache is left untouched so a later sync reflects the real server state.
var ErrDeleteRemote = errors.New("imap delete failed")

// ErrAccountLocked reports that message deletion is disabled for a locked
// account, mirroring the protection around account deletion.
var ErrAccountLocked = errors.New("account is locked; unlock it first")

// ErrMoveCrossAccount reports an attempt to move a message into a mailbox of
// another account.
var ErrMoveCrossAccount = errors.New("destination mailbox belongs to another account")

// ErrMoveRemote reports that the move failed on the IMAP server. The local
// cache is left untouched.
var ErrMoveRemote = errors.New("imap move failed")

// ErrSyncBusy reports that TrySyncAccount found another mailer operation in
// progress, so the background sync skipped this turn.
var ErrSyncBusy = errors.New("mailer is busy with another sync")

type Service struct {
	Store *store.Store
	Log   *slog.Logger

	// syncMu serializes sync and backfill runs so a UIDVALIDITY reset never
	// races with rows written from the previous UID generation.
	syncMu sync.Mutex

	// purgeMu serializes PurgeAccount. It is deliberately separate from
	// syncMu: a purge can run for minutes, and holding syncMu that long would
	// stall every sync, backfill, delete and move the user triggers.
	purgeMu sync.Mutex
}

// WithSyncLock runs fn while holding syncMu, so callers outside this package can
// exclude a sync that is mid-write. Pigeon uses it to delete an account row
// only once no sync is between fetching from IMAP and committing to SQLite,
// which would otherwise fail on the foreign key.
func (s *Service) WithSyncLock(fn func() error) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return fn()
}

func New(st *store.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{Store: st, Log: log}
}

type SyncResult struct {
	Mailbox     string `json:"mailbox"`
	Mailboxes   int    `json:"mailboxes"`
	NewMessages int    `json:"newMessages"`
	Total       int    `json:"total"`
	Unread      int    `json:"unread"`
}

// imap.corp.netease.com and smtp.corp.netease.com serve a *.netease.com cert
// (single-level wildcard); verify the full CA chain against corp.netease.com.
var tlsServerNameOverrides = map[string]string{
	"imap.corp.netease.com": "corp.netease.com",
	"smtp.corp.netease.com": "corp.netease.com",
}

func tlsConfigForHost(host string) *tls.Config {
	serverName := host
	if override, ok := tlsServerNameOverrides[strings.ToLower(host)]; ok {
		serverName = override
	}
	return &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
}

// imapReply runs one IMAP command and gives up when the server stops
// answering, closing the connection so the blocked reader is released too.
func imapReply[T any](c *imapclient.Client, timeout time.Duration, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-time.After(timeout):
		c.Close()
		<-ch // closing the connection unblocks fn
		var zero T
		return zero, fmt.Errorf("imap: no response within %s", timeout)
	}
}

func imapReplyErr(c *imapclient.Client, timeout time.Duration, fn func() error) error {
	_, err := imapReply(c, timeout, func() (struct{}, error) {
		return struct{}{}, fn()
	})
	return err
}

func (s *Service) connect(acct *store.Account) (*imapclient.Client, error) {
	if acct.IMAPSecurity == Cloudflare {
		return nil, errors.New("Cloudflare Temp Email is receive-only")
	}
	password, err := s.Store.AccountPassword(acct.ID)
	if err != nil {
		return nil, err
	}
	if acct.IMAPSecurity == Google {
		if acct.IMAPHost != "imap.gmail.com" || acct.IMAPPort != 993 {
			return nil, errors.New("invalid Gmail endpoint")
		}
		password, err = s.googleToken(password)
		if err != nil {
			return nil, err
		}
	}
	addr := net.JoinHostPort(acct.IMAPHost, strconv.Itoa(acct.IMAPPort))
	opts := &imapclient.Options{
		TLSConfig: tlsConfigForHost(acct.IMAPHost),
	}
	dialer, err := proxy.Load(s.Store)
	if err != nil {
		return nil, fmt.Errorf("outbound proxy: %w", err)
	}
	var c *imapclient.Client
	if dialer == nil {
		switch acct.IMAPSecurity {
		case "starttls":
			c, err = imapclient.DialStartTLS(addr, opts)
		case "none":
			c, err = imapclient.DialInsecure(addr, opts)
		default:
			c, err = imapclient.DialTLS(addr, opts)
		}
	} else {
		c, err = dialIMAPViaProxy(dialer, addr, acct.IMAPSecurity, opts)
	}
	if err != nil {
		return nil, fmt.Errorf("imap connect %s: %w", addr, err)
	}
	// RFC 3501 requires the client to wait for the server greeting before
	// sending anything; QQ Mail silently drops commands that arrive earlier,
	// which used to hang the login forever.
	if err := c.WaitGreeting(); err != nil {
		c.Close()
		return nil, fmt.Errorf("imap greeting %s: %w", addr, err)
	}
	if err := imapReplyErr(c, imapReplyTimeout, func() error {
		if acct.IMAPSecurity == Google {
			return c.Authenticate(xoauth2{acct.Username, password})
		}
		return c.Login(acct.Username, password).Wait()
	}); err != nil {
		c.Close()
		return nil, fmt.Errorf("imap login as %s: %w", acct.Username, err)
	}
	// NetEase (163/126/yeah.net) answers SELECT with "Unsafe Login" unless the
	// client identifies itself via the IMAP ID command (RFC 2971) after login.
	if _, err := imapReply(c, imapReplyTimeout, func() (*imap.IDData, error) {
		return c.ID(&imap.IDData{Name: "Pigeon", Version: version.Version, Vendor: "Pigeon"}).Wait()
	}); err != nil {
		s.Log.Debug("imap id not accepted", "account", acct.Email, "error", err)
	}
	return c, nil
}

// SyncAccount refreshes the mailbox list and fetches new messages for one
// mailbox (INBOX when mailboxPath is empty).
func (s *Service) SyncAccount(accountID int64, mailboxPath string) (*SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.syncAccountLocked(accountID, mailboxPath)
}

// TrySyncAccount is SyncAccount for callers that must not queue behind user
// operations: when the mailer is busy it returns ErrSyncBusy immediately.
func (s *Service) TrySyncAccount(accountID int64, mailboxPath string) (*SyncResult, error) {
	if !s.syncMu.TryLock() {
		return nil, ErrSyncBusy
	}
	defer s.syncMu.Unlock()
	return s.syncAccountLocked(accountID, mailboxPath)
}

func (s *Service) syncAccountLocked(accountID int64, mailboxPath string) (*SyncResult, error) {
	acct, err := s.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	if acct.IMAPSecurity == Cloudflare {
		return s.syncWorker(acct)
	}
	c, err := s.connect(acct)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	s.Log.Debug("imap connected", "account", acct.Email)

	list, err := imapReply(c, imapReplyTimeout, func() ([]*imap.ListData, error) {
		return c.List("", "*", nil).Collect()
	})
	if err != nil {
		return nil, fmt.Errorf("imap list: %w", err)
	}
	res := &SyncResult{}
	var target *store.Mailbox
	want := mailboxPath
	if want == "" {
		want = "INBOX"
	}
	for _, ld := range list {
		if hasMailboxAttr(ld.Attrs, imap.MailboxAttrNoSelect) || hasMailboxAttr(ld.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		mb := &store.Mailbox{
			AccountID: accountID,
			Name:      displayName(ld.Mailbox, ld.Delim),
			Path:      ld.Mailbox,
			Delimiter: string(ld.Delim),
			Attrs:     mailboxAttrs(ld.Attrs),
		}
		id, err := s.Store.UpsertMailbox(mb)
		if err != nil {
			s.Log.Warn("upsert mailbox", "path", ld.Mailbox, "error", err)
			continue
		}
		res.Mailboxes++
		mb.ID = id
		if status, err := imapReply(c, imapReplyTimeout, func() (*imap.StatusData, error) {
			return c.Status(ld.Mailbox, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
		}); err == nil {
			total, unread := 0, 0
			if status.NumMessages != nil {
				total = int(*status.NumMessages)
			}
			if status.NumUnseen != nil {
				unread = int(*status.NumUnseen)
			}
			_ = s.Store.UpdateMailboxCounts(id, total, unread)
		}
		if hasMailboxAttr(ld.Attrs, imap.MailboxAttrSent) && acct.SentMailbox != ld.Mailbox {
			acct.SentMailbox = ld.Mailbox
			_ = s.Store.UpdateAccount(acct, nil)
		}
		if target == nil && (strings.EqualFold(ld.Mailbox, want) || strings.EqualFold(mb.Name, want)) {
			target = mb
		}
	}
	if target == nil {
		return nil, fmt.Errorf("mailbox %q not found", want)
	}
	res.Mailbox = target.Path

	sel, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(target.Path, &imap.SelectOptions{ReadOnly: true}).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("imap select %s: %w", target.Path, err)
	}
	stored, err := s.Store.GetMailbox(target.ID)
	if err != nil {
		return nil, err
	}

	if stored.UIDValidity != 0 && sel.UIDValidity != 0 && int64(sel.UIDValidity) != stored.UIDValidity {
		s.Log.Info("uidvalidity changed, resetting local cache", "mailbox", target.Path)
		if err := s.Store.ResetMailboxMessages(target.ID); err != nil {
			return nil, err
		}
	}
	lastUID, err := s.Store.MaxUID(target.ID)
	if err != nil {
		return nil, err
	}

	newCount := 0
	if sel.NumMessages > 0 {
		newCount, err = s.fetchNew(c, acct, target, lastUID)
		if err != nil {
			return nil, err
		}
	}

	total, unread := 0, 0
	if status, err := imapReply(c, imapReplyTimeout, func() (*imap.StatusData, error) {
		return c.Status(target.Path, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
	}); err == nil {
		if status.NumMessages != nil {
			total = int(*status.NumMessages)
		}
		if status.NumUnseen != nil {
			unread = int(*status.NumUnseen)
		}
		_ = s.Store.UpdateMailboxCounts(target.ID, total, unread)
	}
	syncedAt := time.Now().Unix()
	if err := s.Store.UpdateMailboxSyncState(target.ID, int64(sel.UIDValidity), int64(sel.UIDNext), syncedAt); err != nil {
		return nil, err
	}
	res.NewMessages = newCount
	res.Total = total
	res.Unread = unread
	return res, nil
}

// fetchNew stores every message newer than lastUID. A long absence can leave
// far more than one batch of new mail, so the UIDs are fetched oldest-first in
// batches of maxIncremental until the gap is closed — never truncated, which
// would strand the middle of the gap forever (MaxUID would already have moved
// past it, so no later sync could ever search for those UIDs again).
func (s *Service) fetchNew(c *imapclient.Client, acct *store.Account, mb *store.Mailbox, lastUID uint32) (int, error) {
	uids, err := s.searchNew(c, lastUID)
	if err != nil {
		return 0, err
	}
	if len(uids) == 0 {
		return 0, nil
	}
	if len(uids) > maxIncremental {
		s.Log.Info("catching up on a large backlog",
			"mailbox", mb.Path, "new", len(uids), "batches", (len(uids)+maxIncremental-1)/maxIncremental)
	}

	count := 0
	for batch := range slices.Chunk(uids, maxIncremental) {
		n, err := s.fetchBatch(c, acct, mb, batch)
		if err != nil {
			// Older batches are already committed, so the next sync resumes
			// from the highest stored UID rather than replaying the backlog.
			return count, err
		}
		count += n
	}
	return count, nil
}

// searchNew lists the UIDs a sync should fetch, in ascending order. With no
// local cache it falls back to a date window; otherwise it takes everything
// above lastUID. Per RFC 3501 an "n:*" range always includes the last message
// even when n is beyond it, so the newest known UID can come back from a
// search that should have matched nothing — those are filtered out here.
func (s *Service) searchNew(c *imapclient.Client, lastUID uint32) ([]imap.UID, error) {
	criteria := &imap.SearchCriteria{Since: time.Now().AddDate(0, 0, -initialFetchDays)}
	if lastUID > 0 {
		criteria = &imap.SearchCriteria{UID: []imap.UIDSet{{imap.UIDRange{Start: imap.UID(lastUID + 1), Stop: 0}}}}
	}
	found, err := imapReply(c, imapReplyTimeout, func() (*imap.SearchData, error) {
		return c.UIDSearch(criteria, nil).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	uids := found.AllUIDs()
	slices.Sort(uids)
	if lastUID == 0 {
		return uids, nil
	}
	out := uids[:0]
	for _, u := range uids {
		if uint32(u) > lastUID {
			out = append(out, u)
		}
	}
	return out, nil
}

// fetchBatch fetches one batch of UIDs and stores it. Bodies come along only
// while the batch is small; a backlog is stored envelope-only and its bodies
// load when a message is opened.
func (s *Service) fetchBatch(c *imapclient.Client, acct *store.Account, mb *store.Mailbox, uids []imap.UID) (int, error) {
	var set imap.UIDSet
	set.AddNum(uids...)
	section := &imap.FetchItemBodySection{Peek: true}
	opts := &imap.FetchOptions{
		UID:          true,
		Envelope:     true,
		Flags:        true,
		InternalDate: true,
		RFC822Size:   true,
	}
	includeBody := len(uids) <= bodyFetchLimit
	if includeBody {
		opts.BodySection = []*imap.FetchItemBodySection{section}
	}
	bufs, err := imapReply(c, imapReplyTimeout, func() ([]*imapclient.FetchMessageBuffer, error) {
		return c.Fetch(set, opts).Collect()
	})
	if err != nil {
		return 0, fmt.Errorf("imap fetch: %w", err)
	}

	count := 0
	// Parents usually arrive before their replies; resolving in UID order lets
	// a reply inherit the thread key of a parent from the same batch.
	slices.SortFunc(bufs, func(a, b *imapclient.FetchMessageBuffer) int { return cmp.Compare(a.UID, b.UID) })
	for _, buf := range bufs {
		var raw []byte
		if includeBody {
			raw = buf.FindBodySection(section)
		}
		msg, atts := messageFromFetch(acct, mb.ID, buf, raw)
		if key, err := s.resolveThreadKey(acct.ID, msg); err != nil {
			s.Log.Warn("resolve thread key", "uid", msg.UID, "error", err)
		} else {
			msg.ThreadKey = key
		}
		id, err := s.Store.UpsertMessageID(msg)
		if err != nil {
			s.Log.Warn("store message", "uid", msg.UID, "error", err)
			continue
		}
		if len(atts) > 0 {
			if err := s.Store.SaveMessageAttachments(id, atts); err != nil {
				s.Log.Warn("store attachments", "uid", msg.UID, "error", err)
			}
		}
		count++
	}
	return count, nil
}

// FetchOlderResult describes one backfill batch.
type FetchOlderResult struct {
	Mailbox     string `json:"mailbox"`
	NewMessages int    `json:"newMessages"`
	HasOlder    bool   `json:"hasOlder"`
	Total       int    `json:"total"`
	Unread      int    `json:"unread"`
}

// FetchOlder backfills the cache with mail older than the oldest cached
// message. Each call walks back day by day from that anchor, collecting the
// newest uncached envelopes up to limit per call. A silent week does not end
// the mailbox: one search below the walked span then resumes the backfill
// wherever older mail still exists, and only when that also comes back empty
// is the beginning of the mailbox considered reached. Bodies are fetched
// lazily when a message is opened.
func (s *Service) FetchOlder(mailboxID int64, limit int) (*FetchOlderResult, error) {
	if limit <= 0 || limit > maxIncremental {
		limit = maxIncremental
	}
	mb, err := s.Store.GetMailbox(mailboxID)
	if err != nil {
		return nil, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	acct, err := s.Store.GetAccount(mb.AccountID)
	if err != nil {
		return nil, err
	}
	if acct.IMAPSecurity == Cloudflare {
		return &FetchOlderResult{Mailbox: mb.Path, Total: mb.Total, Unread: mb.Unread}, nil
	}
	c, err := s.connect(acct)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	sel, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(mb.Path, &imap.SelectOptions{ReadOnly: true}).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("imap select %s: %w", mb.Path, err)
	}
	if mb.UIDValidity != 0 && sel.UIDValidity != 0 && int64(sel.UIDValidity) != mb.UIDValidity {
		return nil, ErrUIDValidityChanged
	}

	anchor, err := s.Store.OldestMessageDate(mb.ID)
	if err != nil {
		return nil, err
	}
	if anchor == 0 {
		anchor = time.Now().Unix()
	}
	res := &FetchOlderResult{Mailbox: mb.Path}
	// The anchor's own day comes first: an earlier batch may have been cut
	// off by limit partway through it.
	dayEnd := startOfDay(time.Unix(anchor, 0)).AddDate(0, 0, 1)
	var batch []imap.UID
	for range olderWalkDays {
		dayStart := dayEnd.AddDate(0, 0, -1)
		if batch, err = s.collectDay(c, mb.ID, dayStart, dayEnd, batch, limit); err != nil {
			return nil, err
		}
		if len(batch) >= limit {
			break
		}
		dayEnd = dayStart
	}
	if len(batch) == 0 {
		// A silent week is no proof of the mailbox start, and older mail may
		// still exist. Probe everything before the walked span in one search
		// instead of stepping through a possibly unbounded gap day by day.
		found, err := imapReply(c, imapReplyTimeout, func() (*imap.SearchData, error) {
			return c.UIDSearch(&imap.SearchCriteria{Before: dayEnd}, nil).Wait()
		})
		if err != nil {
			return nil, fmt.Errorf("imap search: %w", err)
		}
		if batch, err = s.newestUncached(mb.ID, found.AllUIDs(), limit); err != nil {
			return nil, err
		}
	}
	res.HasOlder = len(batch) > 0
	if len(batch) > 0 {
		slices.Sort(batch)
		var set imap.UIDSet
		set.AddNum(batch...)
		bufs, err := imapReply(c, imapReplyTimeout, func() ([]*imapclient.FetchMessageBuffer, error) {
			return c.Fetch(set, &imap.FetchOptions{
				UID:          true,
				Envelope:     true,
				Flags:        true,
				InternalDate: true,
				RFC822Size:   true,
			}).Collect()
		})
		if err != nil {
			return nil, fmt.Errorf("imap fetch: %w", err)
		}
		for _, buf := range bufs {
			msg, _ := messageFromFetch(acct, mb.ID, buf, nil)
			if key, err := s.resolveThreadKey(acct.ID, msg); err != nil {
				s.Log.Warn("resolve thread key", "uid", msg.UID, "error", err)
			} else {
				msg.ThreadKey = key
			}
			if err := s.Store.UpsertMessage(msg); err != nil {
				s.Log.Warn("store message", "uid", msg.UID, "error", err)
				continue
			}
			res.NewMessages++
		}
	}

	if status, err := imapReply(c, imapReplyTimeout, func() (*imap.StatusData, error) {
		return c.Status(mb.Path, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
	}); err == nil {
		if status.NumMessages != nil {
			res.Total = int(*status.NumMessages)
		}
		if status.NumUnseen != nil {
			res.Unread = int(*status.NumUnseen)
		}
		_ = s.Store.UpdateMailboxCounts(mb.ID, res.Total, res.Unread)
	}
	return res, nil
}

// collectDay searches one day window and appends the newest uncached UIDs that
// still fit within limit.
func (s *Service) collectDay(c *imapclient.Client, mailboxID int64, dayStart, dayEnd time.Time, batch []imap.UID, limit int) ([]imap.UID, error) {
	found, err := imapReply(c, imapReplyTimeout, func() (*imap.SearchData, error) {
		return c.UIDSearch(&imap.SearchCriteria{Since: dayStart, Before: dayEnd}, nil).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	uids, err := s.newestUncached(mailboxID, found.AllUIDs(), limit-len(batch))
	if err != nil {
		return nil, err
	}
	return append(batch, uids...), nil
}

// newestUncached drops already-cached UIDs and keeps the newest limit of the
// rest, so a day cut off by limit resumes where it stopped on the next call.
func (s *Service) newestUncached(mailboxID int64, uids []imap.UID, limit int) ([]imap.UID, error) {
	if len(uids) == 0 || limit <= 0 {
		return nil, nil
	}
	low, high := uint32(uids[0]), uint32(uids[0])
	for _, u := range uids[1:] {
		low = min(low, uint32(u))
		high = max(high, uint32(u))
	}
	cached, err := s.Store.MessageUIDsInRange(mailboxID, low, high)
	if err != nil {
		return nil, err
	}
	return newestUncachedUIDs(uids, cached, limit), nil
}

// newestUncachedUIDs filters out cached UIDs, sorts the rest by UID and keeps
// the newest limit entries.
func newestUncachedUIDs(uids []imap.UID, cached map[uint32]struct{}, limit int) []imap.UID {
	if limit <= 0 {
		return nil
	}
	out := make([]imap.UID, 0, len(uids))
	for _, u := range uids {
		if _, ok := cached[uint32(u)]; !ok {
			out = append(out, u)
		}
	}
	slices.Sort(out)
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// startOfDay returns midnight of t's calendar day in t's location.
func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func messageFromFetch(acct *store.Account, mailboxID int64, buf *imapclient.FetchMessageBuffer, raw []byte) (*store.Message, []store.AttachmentData) {
	m := &store.Message{
		AccountID: acct.ID,
		MailboxID: mailboxID,
		UID:       uint32(buf.UID),
		Size:      buf.RFC822Size,
	}
	if env := buf.Envelope; env != nil {
		m.Subject = env.Subject
		m.MessageID = env.MessageID
		m.From = convertAddresses(env.From)
		m.To = convertAddresses(env.To)
		m.Cc = convertAddresses(env.Cc)
		m.ReplyTo = convertAddresses(env.ReplyTo)
		if len(env.InReplyTo) > 0 {
			m.InReplyTo = env.InReplyTo[0]
		}
		if !env.Date.IsZero() {
			m.Date = env.Date.Unix()
		}
	}
	if m.Date == 0 && !buf.InternalDate.IsZero() {
		m.Date = buf.InternalDate.Unix()
	}
	m.Flags = flagStrings(buf.Flags)
	m.Seen = hasFlag(buf.Flags, imap.FlagSeen)
	m.Flagged = hasFlag(buf.Flags, imap.FlagFlagged)
	m.Answered = hasFlag(buf.Flags, imap.FlagAnswered)
	var atts []store.AttachmentData
	if raw != nil {
		body := parseRaw(raw)
		m.BodyText = body.Text
		m.BodyHTML = body.HTML
		m.Snippet = body.Snippet
		m.HasAttachments = body.HasAttachments
		m.BodyLoaded = true
		atts = body.Attachments
		if m.Size == 0 {
			m.Size = int64(len(raw))
		}
		// The raw headers carry References, which envelopes omit.
		if inReplyTo, refs := rawThreadHeaders(raw); len(refs) > 0 || inReplyTo != "" {
			m.InReplyTo, m.References = inReplyTo, refs
		}
	}
	return m, atts
}

var messageIDRe = regexp.MustCompile(`<[^<>\s]+>`)

// parseMessageIDs extracts RFC 5322 message identifiers, with or without
// angle brackets, and returns them bare.
func parseMessageIDs(header string) []string {
	ids := messageIDRe.FindAllString(header, -1)
	if len(ids) == 0 {
		ids = strings.Fields(header)
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.Trim(id, "<>"); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// rawThreadHeaders reads the threading headers from a raw RFC822 message.
func rawThreadHeaders(raw []byte) (string, []string) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return "", nil
	}
	var inReplyTo string
	if ids := parseMessageIDs(msg.Header.Get("In-Reply-To")); len(ids) > 0 {
		inReplyTo = ids[0]
	}
	return inReplyTo, parseMessageIDs(msg.Header.Get("References"))
}

var threadSubjectPrefixRe = regexp.MustCompile(`(?i)^\s*(?:(?:re|fwd?|aw|sv)\s*:\s*|(?:回复|转发)\s*[:：]\s*)+`)

// normalizeSubject strips reply/forward prefixes and folds case and spacing
// so a subject-only thread key is stable.
func normalizeSubject(subject string) string {
	s := threadSubjectPrefixRe.ReplaceAllString(subject, "")
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// resolveThreadKey derives the conversation key of a message. Cached
// ancestors win so a whole thread shares one key; otherwise the root
// reference (or In-Reply-To, or the message's own id) is used directly, which
// still converges when the parent is synced later. Only messages without any
// threading identifiers fall back to a normalized-subject key.
func (s *Service) resolveThreadKey(acctID int64, m *store.Message) (string, error) {
	for i := len(m.References) - 1; i >= 0; i-- {
		key, found, err := s.Store.GetThreadKeyForMessageID(acctID, m.References[i])
		if err != nil {
			return "", err
		}
		if found {
			return key, nil
		}
	}
	if m.InReplyTo != "" {
		key, found, err := s.Store.GetThreadKeyForMessageID(acctID, m.InReplyTo)
		if err != nil {
			return "", err
		}
		if found {
			return key, nil
		}
	}
	if len(m.References) > 0 && m.References[0] != "" {
		return m.References[0], nil
	}
	if m.InReplyTo != "" {
		return m.InReplyTo, nil
	}
	if m.MessageID != "" {
		return m.MessageID, nil
	}
	if subj := normalizeSubject(m.Subject); subj != "" {
		return "subj:" + subj, nil
	}
	return "", nil
}

// fetchRaw downloads the full raw MIME message from the server.
func (s *Service) fetchRaw(msg *store.Message) ([]byte, error) {
	acct, err := s.Store.GetAccount(msg.AccountID)
	if err != nil {
		return nil, err
	}
	if acct.IMAPSecurity == Cloudflare {
		w, e := s.workerFor(acct)
		if e != nil {
			return nil, e
		}
		defer w.client.CloseIdleConnections()
		var row workerMail
		if e = w.get(fmt.Sprintf("mail/%d", msg.UID), &row); e != nil {
			return nil, e
		}
		if row.ID != msg.UID || !strings.EqualFold(row.Address, acct.Email) {
			return nil, errors.New("Cloudflare message unavailable")
		}
		return []byte(row.Raw), nil
	}
	c, err := s.connect(acct)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	sel, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(msg.Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("imap select %s: %w", msg.Mailbox, err)
	}
	if mb, err := s.Store.GetMailbox(msg.MailboxID); err == nil && mb.UIDValidity != 0 && sel.UIDValidity != 0 && int64(sel.UIDValidity) != mb.UIDValidity {
		return nil, ErrUIDValidityChanged
	}
	section := &imap.FetchItemBodySection{Peek: true}
	bufs, err := imapReply(c, imapReplyTimeout, func() ([]*imapclient.FetchMessageBuffer, error) {
		return c.Fetch(imap.UIDSetNum(imap.UID(msg.UID)), &imap.FetchOptions{
			UID:         true,
			BodySection: []*imap.FetchItemBodySection{section},
		}).Collect()
	})
	if err != nil {
		return nil, fmt.Errorf("imap fetch body: %w", err)
	}
	if len(bufs) == 0 {
		return nil, errors.New("message no longer exists on the server")
	}
	raw := bufs[0].FindBodySection(section)
	if raw == nil {
		return nil, errors.New("server returned no body")
	}
	return raw, nil
}

// EnsureBody fetches and stores a message body that was skipped during sync.
func (s *Service) EnsureBody(msg *store.Message) error {
	if msg.BodyLoaded {
		return nil
	}
	raw, err := s.fetchRaw(msg)
	if err != nil {
		return err
	}
	body := parseRaw(raw)
	if err := s.Store.UpdateMessageBody(msg.ID, body.Text, body.HTML, body.Snippet, body.HasAttachments, int64(len(raw))); err != nil {
		return err
	}
	// Backfill threading headers parsed from the full source; the envelope
	// alone does not carry References.
	inReplyTo, refs := rawThreadHeaders(raw)
	msg.InReplyTo, msg.References = inReplyTo, refs
	key := ""
	if k, err := s.resolveThreadKey(msg.AccountID, msg); err != nil {
		s.Log.Warn("resolve thread key", "message", msg.ID, "error", err)
	} else {
		key = k
	}
	if err := s.Store.UpdateMessageThreadHeaders(msg.ID, inReplyTo, refs, key); err != nil {
		s.Log.Warn("store thread headers", "message", msg.ID, "error", err)
	}
	if len(body.Attachments) > 0 {
		return s.Store.SaveMessageAttachments(msg.ID, body.Attachments)
	}
	return nil
}

// FetchRaw returns the raw RFC822 source of a cached message without storing
// it locally. It backs "forward as attachment" so the client gets an .eml
// file byte-identical to the server copy.
func (s *Service) FetchRaw(messageID int64) ([]byte, error) {
	msg, err := s.Store.GetMessage(messageID)
	if err != nil {
		return nil, err
	}
	return s.fetchRaw(msg)
}

// EnsureAttachments backfills attachment blobs for messages cached before
// local attachment storage existed. It refetches the raw message once and
// stores whatever attachments it contains.
func (s *Service) EnsureAttachments(msg *store.Message) error {
	if !msg.HasAttachments {
		return nil
	}
	n, err := s.Store.CountMessageAttachments(msg.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	raw, err := s.fetchRaw(msg)
	if err != nil {
		return err
	}
	body := parseRaw(raw)
	if len(body.Attachments) == 0 {
		return nil
	}
	return s.Store.SaveMessageAttachments(msg.ID, body.Attachments)
}

// SetFlags records \Seen and \Flagged changes in the local database and makes
// a best-effort attempt to persist them on the IMAP server. The local update
// always happens, so starring works even when the provider does not support
// \Flagged or the mailbox is read-only. A nil pointer leaves that flag
// untouched.
func (s *Service) SetFlags(messageID int64, seen, flagged *bool) (*store.Message, error) {
	msg, err := s.Store.GetMessage(messageID)
	if err != nil {
		return nil, err
	}
	if err := s.applyRemoteFlags(msg, seen, flagged); err != nil {
		s.Log.Warn("imap set flags, kept locally only", "message", messageID, "error", err)
	}
	return s.Store.SetFlags(messageID, seen, flagged)
}

// applyRemoteFlags mirrors flag changes to the IMAP server. Any failure —
// unsupported flags, read-only mailbox, unreachable server — is reported to
// the caller, which treats it as non-fatal.
func (s *Service) applyRemoteFlags(msg *store.Message, seen, flagged *bool) error {
	acct, err := s.Store.GetAccount(msg.AccountID)
	if err != nil {
		return err
	}
	if acct.IMAPSecurity == Cloudflare {
		return nil
	}
	c, err := s.connect(acct)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(msg.Mailbox, nil).Wait()
	}); err != nil {
		return fmt.Errorf("imap select %s: %w", msg.Mailbox, err)
	}
	set := imap.UIDSetNum(imap.UID(msg.UID))
	apply := func(on bool, flag imap.Flag) error {
		op := imap.StoreFlagsAdd
		if !on {
			op = imap.StoreFlagsDel
		}
		storeFlags := &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{flag}}
		return imapReplyErr(c, imapReplyTimeout, func() error {
			return c.Store(set, storeFlags, nil).Close()
		})
	}
	if seen != nil {
		if err := apply(*seen, imap.FlagSeen); err != nil {
			return fmt.Errorf("imap store flag: %w", err)
		}
	}
	if flagged != nil {
		if err := apply(*flagged, imap.FlagFlagged); err != nil {
			return fmt.Errorf("imap store flag: %w", err)
		}
	}
	return nil
}

// DeleteMessage removes a message from the IMAP server and then from the
// local cache. By default the message is copied to the account's \Trash
// mailbox and expunged from its current mailbox; a message already living in
// \Trash, or a permanent delete, is expunged directly. The local row is only
// dropped after the server accepted the change, so a failed IMAP step leaves
// the cache untouched. If the copy succeeded but the expunge failed, the
// message remains in both mailboxes on the server and the call reports an
// error.
func (s *Service) DeleteMessage(messageID int64, permanent bool) error {
	msg, err := s.Store.GetMessage(messageID)
	if err != nil {
		return err
	}
	acct, err := s.Store.GetAccount(msg.AccountID)
	if err != nil {
		return err
	}
	if acct.Locked {
		return ErrAccountLocked
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	c, err := s.connect(acct)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDeleteRemote, err)
	}
	defer c.Close()

	mb, err := s.Store.GetMailbox(msg.MailboxID)
	if err != nil {
		return err
	}
	sel, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(msg.Mailbox, nil).Wait()
	})
	if err != nil {
		return fmt.Errorf("%w: imap select %s: %v", ErrDeleteRemote, msg.Mailbox, err)
	}
	if mb.UIDValidity != 0 && sel.UIDValidity != 0 && int64(sel.UIDValidity) != mb.UIDValidity {
		return ErrUIDValidityChanged
	}

	inTrash := hasStringAttr(mb.Attrs, string(imap.MailboxAttrTrash))
	if permanent || inTrash {
		if err := expungeUID(c, imap.UID(msg.UID)); err != nil {
			return fmt.Errorf("%w: %v", ErrDeleteRemote, err)
		}
		return s.Store.DeleteMessage(msg.ID)
	}

	trash, err := s.findTrashPath(c, acct.ID)
	if err != nil {
		return fmt.Errorf("%w: imap list: %v", ErrDeleteRemote, err)
	}
	if trash == "" {
		return ErrNoTrash
	}
	// Check before COPY: with a plain EXPUNGE this refusal must not leave a
	// duplicate behind in Trash.
	if err := ensureExpungeSafe(c, imap.UID(msg.UID)); err != nil {
		return fmt.Errorf("%w: %v", ErrDeleteRemote, err)
	}
	if trash != msg.Mailbox {
		if err := imapReplyErr(c, imapReplyTimeout, func() error {
			_, err := c.Copy(imap.UIDSetNum(imap.UID(msg.UID)), trash).Wait()
			return err
		}); err != nil {
			return fmt.Errorf("%w: imap copy to %s: %v", ErrDeleteRemote, trash, err)
		}
	}
	if err := expungeUID(c, imap.UID(msg.UID)); err != nil {
		return fmt.Errorf("%w: %v", ErrDeleteRemote, err)
	}
	return s.Store.DeleteMessage(msg.ID)
}

// findTrashPath resolves the mailbox flagged \Trash. Cached attrs are checked
// first; the server may have gained the mailbox since the last sync, so a
// live LIST serves as the fallback (mirrors appendToSent).
func (s *Service) findTrashPath(c *imapclient.Client, accountID int64) (string, error) {
	boxes, err := s.Store.ListMailboxes(accountID)
	if err == nil {
		for _, mb := range boxes {
			if hasStringAttr(mb.Attrs, string(imap.MailboxAttrTrash)) {
				return mb.Path, nil
			}
		}
	}
	list, err := imapReply(c, imapReplyTimeout, func() ([]*imap.ListData, error) {
		return c.List("", "*", nil).Collect()
	})
	if err != nil {
		return "", err
	}
	for _, ld := range list {
		if hasMailboxAttr(ld.Attrs, imap.MailboxAttrTrash) {
			return ld.Mailbox, nil
		}
	}
	return "", nil
}

// MoveMessage moves a cached message into another mailbox of the same
// account. IMAP has no standard move, so this is COPY followed by an expunge
// of the source copy, reusing the delete safety checks. With UIDPLUS the new
// UID is captured and the cache row is retargeted in place; without it the
// row is dropped and the destination mailbox's next sync rebuilds it.
func (s *Service) MoveMessage(messageID, destMailboxID int64) (*store.Message, error) {
	msg, err := s.Store.GetMessage(messageID)
	if err != nil {
		return nil, err
	}
	if msg.MailboxID == destMailboxID {
		return msg, nil
	}
	dest, err := s.Store.GetMailbox(destMailboxID)
	if err != nil {
		return nil, err
	}
	if dest.AccountID != msg.AccountID {
		return nil, ErrMoveCrossAccount
	}
	acct, err := s.Store.GetAccount(msg.AccountID)
	if err != nil {
		return nil, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	c, err := s.connect(acct)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMoveRemote, err)
	}
	defer c.Close()

	mb, err := s.Store.GetMailbox(msg.MailboxID)
	if err != nil {
		return nil, err
	}
	sel, err := imapReply(c, imapReplyTimeout, func() (*imap.SelectData, error) {
		return c.Select(msg.Mailbox, nil).Wait()
	})
	if err != nil {
		return nil, fmt.Errorf("%w: imap select %s: %v", ErrMoveRemote, msg.Mailbox, err)
	}
	if mb.UIDValidity != 0 && sel.UIDValidity != 0 && int64(sel.UIDValidity) != mb.UIDValidity {
		return nil, ErrUIDValidityChanged
	}
	if err := ensureExpungeSafe(c, imap.UID(msg.UID)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMoveRemote, err)
	}
	var copyData *imap.CopyData
	if err := imapReplyErr(c, imapReplyTimeout, func() error {
		var err error
		copyData, err = c.Copy(imap.UIDSetNum(imap.UID(msg.UID)), dest.Path).Wait()
		return err
	}); err != nil {
		return nil, fmt.Errorf("%w: imap copy to %s: %v", ErrMoveRemote, dest.Path, err)
	}
	if err := expungeUID(c, imap.UID(msg.UID)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMoveRemote, err)
	}
	if copyData != nil {
		if uids, ok := copyData.DestUIDs.Nums(); ok && len(uids) > 0 {
			return s.Store.MoveMessage(msg.ID, destMailboxID, uint32(uids[0]))
		}
	}
	if err := s.Store.DeleteMessage(msg.ID); err != nil {
		return nil, err
	}
	return nil, nil
}

// ensureExpungeSafe refuses a plain EXPUNGE (no UIDPLUS) when another message
// is already flagged \Deleted, because it would be removed too. Callers run
// this before COPY so a refusal leaves the server untouched.
func ensureExpungeSafe(c *imapclient.Client, uid imap.UID) error {
	if c.Caps().Has(imap.CapUIDPlus) {
		return nil
	}
	deleted, err := imapReply(c, imapReplyTimeout, func() ([]imap.UID, error) {
		data, err := c.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
		if err != nil {
			return nil, err
		}
		return data.AllUIDs(), nil
	})
	if err != nil {
		return fmt.Errorf("imap search deleted: %w", err)
	}
	for _, other := range deleted {
		if other != uid {
			return fmt.Errorf("refusing expunge: message uid %d would also be deleted", other)
		}
	}
	return nil
}

// expungeUID permanently removes one message from the selected mailbox. With
// UIDPLUS (IMAP4rev2 implies it) UID EXPUNGE is used so only this message is
// removed. Otherwise a plain EXPUNGE deletes every \Deleted message in the
// mailbox, so it first refuses when another message is already flagged; the
// check runs before any STORE, keeping the server untouched on refusal.
func expungeUID(c *imapclient.Client, uid imap.UID) error {
	safe := c.Caps().Has(imap.CapUIDPlus)
	if err := ensureExpungeSafe(c, uid); err != nil {
		return err
	}
	set := imap.UIDSetNum(uid)
	if err := imapReplyErr(c, imapReplyTimeout, func() error {
		flags := &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}
		return c.Store(set, flags, nil).Close()
	}); err != nil {
		return fmt.Errorf("imap store deleted flag: %w", err)
	}
	if safe {
		if err := imapReplyErr(c, imapReplyTimeout, func() error {
			return c.UIDExpunge(set).Close()
		}); err != nil {
			return fmt.Errorf("imap uid expunge: %w", err)
		}
		return nil
	}
	if err := imapReplyErr(c, imapReplyTimeout, func() error {
		return c.Expunge().Close()
	}); err != nil {
		return fmt.Errorf("imap expunge: %w", err)
	}
	return nil
}

type parsedBody struct {
	Text           string
	HTML           string
	Snippet        string
	HasAttachments bool
	Attachments    []store.AttachmentData
}

func parseRaw(raw []byte) parsedBody {
	var body parsedBody
	mr, err := mailparse.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return body
	}
	defer mr.Close()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		switch h := part.Header.(type) {
		case *mailparse.InlineHeader:
			contentType, _, _ := h.ContentType()
			switch contentType {
			case "text/plain":
				if body.Text == "" {
					body.Text = readText(part.Body, maxTextBytes)
				}
			case "text/html":
				if body.HTML == "" {
					body.HTML = readText(part.Body, maxHTMLBytes)
				}
			}
		case *mailparse.AttachmentHeader:
			body.HasAttachments = true
			if att, ok := readAttachment(h, part.Body); ok {
				body.Attachments = append(body.Attachments, att)
			}
		}
	}

	text := body.Text
	if text == "" && body.HTML != "" {
		text = htmlToText(body.HTML)
		body.Text = text
	}
	body.Snippet = snippet(text)
	return body
}

// readAttachment extracts one attachment part. Oversized files are skipped so
// a single huge payload cannot inflate the local database.
func readAttachment(h *mailparse.AttachmentHeader, r io.Reader) (store.AttachmentData, bool) {
	filename, err := h.Filename()
	if err != nil || filename == "" {
		filename = "attachment"
	}
	contentType, _, _ := h.ContentType()
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	data, err := io.ReadAll(io.LimitReader(r, maxAttachBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAttachBytes {
		return store.AttachmentData{}, false
	}
	return store.AttachmentData{Filename: filename, ContentType: contentType, Data: data}, true
}

func readText(r io.Reader, max int) string {
	b, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = b[:max]
		for len(b) > 0 && !utf8.Valid(b) {
			b = b[:len(b)-1]
		}
	}
	return string(b)
}

var (
	scriptRe = regexp.MustCompile(`(?is)<(script|style|head)[^>]*>.*?</(script|style|head)>`)
	tagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
)

func htmlToText(s string) string {
	s = scriptRe.ReplaceAllString(s, " ")
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func snippet(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > maxSnippetRunes {
		runes = runes[:maxSnippetRunes]
	}
	return string(runes)
}

func convertAddresses(addrs []imap.Address) []store.Address {
	out := make([]store.Address, 0, len(addrs))
	for _, a := range addrs {
		addr := a.Mailbox
		if a.Host != "" {
			addr += "@" + a.Host
		}
		out = append(out, store.Address{Name: unquoteDisplayName(a.Name), Address: addr})
	}
	return out
}

// unquoteDisplayName strips the RFC 5322 quoted-string wrapping that servers
// keep in the IMAP ENVELOPE display name, e.g. `"Kitty"` becomes `Kitty`.
// Multi-word phrases such as `"Kitty" "Admin"` are left untouched.
func unquoteDisplayName(name string) string {
	if len(name) < 2 || name[0] != '"' || name[len(name)-1] != '"' {
		return name
	}
	var b strings.Builder
	escaped := false
	for _, r := range name[1 : len(name)-1] {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			return name
		default:
			b.WriteRune(r)
		}
	}
	if escaped {
		return name
	}
	return b.String()
}

func flagStrings(flags []imap.Flag) []string {
	out := make([]string, 0, len(flags))
	for _, f := range flags {
		out = append(out, string(f))
	}
	return out
}

func hasFlag(flags []imap.Flag, want imap.Flag) bool {
	for _, f := range flags {
		if strings.EqualFold(string(f), string(want)) {
			return true
		}
	}
	return false
}

func hasMailboxAttr(attrs []imap.MailboxAttr, want imap.MailboxAttr) bool {
	for _, a := range attrs {
		if strings.EqualFold(string(a), string(want)) {
			return true
		}
	}
	return false
}

func hasStringAttr(attrs []string, want string) bool {
	for _, a := range attrs {
		if strings.EqualFold(a, want) {
			return true
		}
	}
	return false
}

func mailboxAttrs(attrs []imap.MailboxAttr) []string {
	out := make([]string, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, string(a))
	}
	return out
}

func displayName(path string, delim rune) string {
	if delim != 0 {
		if i := strings.LastIndex(string(path), string(delim)); i >= 0 {
			return path[i+len(string(delim)):]
		}
	}
	return path
}
