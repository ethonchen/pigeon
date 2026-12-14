package mailer

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/mars-base/pigeon/internal/store"
)

const (
	testIMAPUser = "sync@example.com"
	testIMAPPass = "pw"
)

type discardLogger struct{}

func (discardLogger) Printf(string, ...any) {}

// literal adapts a string to imap.LiteralReader, which the in-memory server
// needs for APPEND.
type literal struct{ *strings.Reader }

func newLiteral(s string) imap.LiteralReader { return literal{strings.NewReader(s)} }

func (l literal) Size() int64 { return int64(l.Len()) }

// startMemIMAP serves an in-memory IMAP server on a loopback port and returns
// the user to append to, plus the address to configure an account with.
func startMemIMAP(t *testing.T) (*imapmemserver.User, string) {
	t.Helper()
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser(testIMAPUser, testIMAPPass)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatalf("Create(INBOX): %v", err)
	}
	memServer.AddUser(user)

	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return memServer.NewSession(), nil, nil
		},
		InsecureAuth: true,
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		Logger:       discardLogger{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() {
		srv.Close()
		ln.Close()
	})
	return user, ln.Addr().String()
}

func appendTestMessages(t *testing.T, user *imapmemserver.User, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		raw := fmt.Sprintf("From: Sender %d <sender%d@example.com>\r\n"+
			"To: %s\r\n"+
			"Subject: message %d\r\n"+
			"Message-ID: <msg-%d@example.com>\r\n"+
			"Date: %s\r\n"+
			"MIME-Version: 1.0\r\n"+
			"Content-Type: text/plain; charset=utf-8\r\n"+
			"\r\n"+
			"body of message %d\r\n",
			i, i, testIMAPUser, i, i, time.Now().Format(time.RFC1123Z), i)
		if _, err := user.Append("INBOX", newLiteral(raw), &imap.AppendOptions{}); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
}

func newSyncService(t *testing.T, addr string) (*Service, int64) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("Atoi(%q): %v", portStr, err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	acctID, err := st.CreateAccount(&store.Account{
		Name: "sync", Email: testIMAPUser, Username: testIMAPUser,
		IMAPHost: host, IMAPPort: port, IMAPSecurity: "none",
		SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPSecurity: "tls", SentMailbox: "Sent",
	}, testIMAPPass)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	return New(st, slog.New(slog.NewTextHandler(io.Discard, nil))), acctID
}

// A long absence leaves far more new mail than one FETCH batch holds. The
// backlog must be walked oldest-first to the end: truncating it to the newest
// batch strands the middle of the gap for good, because MaxUID has already
// moved past it and no later sync can search for those UIDs again.
func TestSyncCatchesUpAcrossBatchesWithoutGaps(t *testing.T) {
	user, addr := startMemIMAP(t)
	svc, acctID := newSyncService(t, addr)

	appendTestMessages(t, user, 1, 10)
	res, err := svc.SyncAccount(acctID, "INBOX")
	if err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if res.NewMessages != 10 {
		t.Fatalf("first sync stored %d messages, want 10", res.NewMessages)
	}

	// Two full batches plus a remainder, so the backlog spans three fetches.
	const backlog = 2*maxIncremental + 37
	const total = 10 + backlog
	appendTestMessages(t, user, 11, total)

	res, err = svc.SyncAccount(acctID, "INBOX")
	if err != nil {
		t.Fatalf("catch-up sync: %v", err)
	}
	if res.NewMessages != backlog {
		t.Fatalf("catch-up sync stored %d messages, want %d", res.NewMessages, backlog)
	}

	mb, err := svc.Store.GetMailboxByPath(acctID, "INBOX")
	if err != nil {
		t.Fatalf("GetMailboxByPath: %v", err)
	}
	cached, err := svc.Store.MessageUIDsInRange(mb.ID, 1, total)
	if err != nil {
		t.Fatalf("MessageUIDsInRange: %v", err)
	}
	for uid := 1; uid <= total; uid++ {
		if _, ok := cached[uint32(uid)]; !ok {
			t.Fatalf("uid %d missing from the local cache", uid)
		}
	}

	// An "n:*" range always includes the last message even when n is past it,
	// so a search that should match nothing still returns the newest UID. A
	// sync with no new mail must not re-fetch it.
	res, err = svc.SyncAccount(acctID, "INBOX")
	if err != nil {
		t.Fatalf("idle sync: %v", err)
	}
	if res.NewMessages != 0 {
		t.Fatalf("idle sync re-fetched %d messages, want 0", res.NewMessages)
	}

	appendTestMessages(t, user, total+1, total+1)
	res, err = svc.SyncAccount(acctID, "INBOX")
	if err != nil {
		t.Fatalf("follow-up sync: %v", err)
	}
	if res.NewMessages != 1 {
		t.Fatalf("follow-up sync stored %d messages, want 1", res.NewMessages)
	}
}
