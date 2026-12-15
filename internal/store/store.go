// Package store persists accounts, mailboxes, messages and API tokens in SQLite.
// Account passwords are encrypted at rest with a key stored next to the
// database (AES-256-GCM).
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// ErrInvalidTokenName rejects names outside the allowed alphabet so tokens
// stay easy to type and refer to on the command line.
var ErrInvalidTokenName = errors.New("invalid token name: use 1-64 characters of letters, digits, '-' or '_'")

var tokenNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Address struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

func (a Address) String() string {
	if a.Name == "" {
		return a.Address
	}
	return fmt.Sprintf("%s <%s>", a.Name, a.Address)
}

// Contact is a recipient suggestion aggregated from the local mail history.
type Contact struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type Account struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Username     string `json:"username"`
	IMAPHost     string `json:"imapHost"`
	IMAPPort     int    `json:"imapPort"`
	IMAPSecurity string `json:"imapSecurity"`
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPSecurity string `json:"smtpSecurity"`
	SentMailbox  string `json:"sentMailbox"`
	CreatedAt    int64  `json:"createdAt"`
	Unread       int    `json:"unread"`
	Locked       bool   `json:"locked"`
	Signature    string `json:"signature"`
}

type Mailbox struct {
	ID          int64    `json:"id"`
	AccountID   int64    `json:"accountId"`
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Delimiter   string   `json:"delimiter"`
	Attrs       []string `json:"attrs"`
	UIDValidity int64    `json:"uidValidity"`
	UIDNext     int64    `json:"uidNext"`
	Total       int      `json:"total"`
	Unread      int      `json:"unread"`
	LastSyncAt  int64    `json:"lastSyncAt"`
}

type Message struct {
	ID             int64        `json:"id"`
	AccountID      int64        `json:"accountId"`
	MailboxID      int64        `json:"mailboxId"`
	Mailbox        string       `json:"mailbox"`
	UID            uint32       `json:"uid"`
	MessageID      string       `json:"messageId"`
	Subject        string       `json:"subject"`
	From           []Address    `json:"from"`
	To             []Address    `json:"to"`
	Cc             []Address    `json:"cc"`
	ReplyTo        []Address    `json:"replyTo,omitempty"`
	InReplyTo      string       `json:"inReplyTo,omitempty"`
	References     []string     `json:"references,omitempty"`
	ThreadKey      string       `json:"threadKey,omitempty"`
	Date           int64        `json:"date"`
	Snippet        string       `json:"snippet"`
	BodyText       string       `json:"bodyText,omitempty"`
	BodyHTML       string       `json:"bodyHtml,omitempty"`
	Flags          []string     `json:"flags"`
	Seen           bool         `json:"seen"`
	Flagged        bool         `json:"flagged"`
	Answered       bool         `json:"answered"`
	HasAttachments bool         `json:"hasAttachments"`
	Attachments    []Attachment `json:"attachments,omitempty"` // populated on message detail
	Size           int64        `json:"size"`
	BodyLoaded     bool         `json:"bodyLoaded"`
	BodyError      string       `json:"bodyError,omitempty"` // transient, set when a body fetch failed
}

// Attachment describes a stored file of a message; the bytes live in the
// attachments table and are served separately.
type Attachment struct {
	ID          int64  `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
}

// AttachmentData carries a decoded attachment for storage.
type AttachmentData struct {
	Filename    string
	ContentType string
	Data        []byte
}

type Token struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
	ExpiresAt  int64  `json:"expiresAt"` // Unix seconds; 0 means the token never expires
}

type ListOptions struct {
	Limit      int
	Offset     int
	Query      string
	UnseenOnly bool
	Since      int64 // Unix seconds; only messages with date >= Since when > 0
}

// SearchOptions describe a metadata-first message search. Query matches the
// subject and address fields; Body extends it to snippets and body text.
type SearchOptions struct {
	Query     string // substring over subject, sender and recipient fields
	From      string // substring filter on sender names and addresses
	Subject   string // substring filter on the subject
	Body      bool   // also match snippet and body text with Query
	Since     int64  // Unix seconds; date >= Since when > 0
	Until     int64  // Unix seconds; date <= Until when > 0
	AccountID int64  // 0 searches every account
	Limit     int
	Offset    int
}

type Store struct {
	db  *sql.DB
	key []byte
}

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	name          TEXT NOT NULL,
	email         TEXT NOT NULL,
	username      TEXT NOT NULL,
	password_enc  BLOB NOT NULL,
	imap_host     TEXT NOT NULL,
	imap_port     INTEGER NOT NULL DEFAULT 993,
	imap_security TEXT NOT NULL DEFAULT 'tls',
	smtp_host     TEXT NOT NULL,
	smtp_port     INTEGER NOT NULL DEFAULT 465,
	smtp_security TEXT NOT NULL DEFAULT 'tls',
	sent_mailbox  TEXT NOT NULL DEFAULT 'Sent',
	created_at    INTEGER NOT NULL,
	locked        INTEGER NOT NULL DEFAULT 0,
	signature     TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS mailboxes (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	account_id    INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	name          TEXT NOT NULL,
	path          TEXT NOT NULL,
	delimiter     TEXT NOT NULL DEFAULT '/',
	attrs         TEXT NOT NULL DEFAULT '[]',
	uid_validity  INTEGER NOT NULL DEFAULT 0,
	uid_next      INTEGER NOT NULL DEFAULT 0,
	total         INTEGER NOT NULL DEFAULT 0,
	unread        INTEGER NOT NULL DEFAULT 0,
	last_sync_at  INTEGER NOT NULL DEFAULT 0,
	UNIQUE(account_id, path)
);

CREATE TABLE IF NOT EXISTS messages (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	account_id      INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	mailbox_id      INTEGER NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
	uid             INTEGER NOT NULL,
	message_id      TEXT NOT NULL DEFAULT '',
	subject         TEXT NOT NULL DEFAULT '',
	from_json       TEXT NOT NULL DEFAULT '[]',
	to_json         TEXT NOT NULL DEFAULT '[]',
	cc_json         TEXT NOT NULL DEFAULT '[]',
	reply_to        TEXT NOT NULL DEFAULT '[]',
	in_reply_to     TEXT NOT NULL DEFAULT '',
	references_json TEXT NOT NULL DEFAULT '[]',
	thread_key      TEXT NOT NULL DEFAULT '',
	date            INTEGER NOT NULL DEFAULT 0,
	snippet         TEXT NOT NULL DEFAULT '',
	body_text       TEXT NOT NULL DEFAULT '',
	body_html       TEXT NOT NULL DEFAULT '',
	flags           TEXT NOT NULL DEFAULT '[]',
	seen            INTEGER NOT NULL DEFAULT 0,
	flagged         INTEGER NOT NULL DEFAULT 0,
	answered        INTEGER NOT NULL DEFAULT 0,
	has_attachments INTEGER NOT NULL DEFAULT 0,
	size            INTEGER NOT NULL DEFAULT 0,
	body_loaded     INTEGER NOT NULL DEFAULT 0,
	created_at      INTEGER NOT NULL DEFAULT 0,
	UNIQUE(mailbox_id, uid)
);
CREATE INDEX IF NOT EXISTS idx_messages_mailbox_date ON messages(mailbox_id, date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_account ON messages(account_id);
CREATE INDEX IF NOT EXISTS idx_messages_date ON messages(date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_flagged_date ON messages(date DESC, id DESC) WHERE flagged = 1;

CREATE TABLE IF NOT EXISTS attachments (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	message_id   INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
	filename     TEXT NOT NULL DEFAULT '',
	content_type TEXT NOT NULL DEFAULT '',
	size         INTEGER NOT NULL DEFAULT 0,
	data         BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_message ON attachments(message_id);

CREATE TABLE IF NOT EXISTS tokens (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	token_hash   TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER NOT NULL DEFAULT 0,
	expires_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings_secret (
	key   TEXT PRIMARY KEY,
	value BLOB NOT NULL
);
`

// DefaultSettings seed a fresh database and backfill keys missing from older
// ones. Values already stored by the user are never overwritten.
var DefaultSettings = map[string]string{
	"lang":                 "en",
	"refreshIntervalMs":    "60000",
	"imagesBanner":         "false",
	"groupBySender":        "false",
	"unifiedInbox":         "false",
	"threadView":           "false",
	"serverSyncIntervalMs": "0",
	"notifyNewMail":        "false",
	"proxyEnabled":         "false",
	"proxyType":            "socks5",
	"proxyHost":            "",
	"proxyPort":            "1080",
	"proxyUsername":        "",
}

// Files kept in the data directory. Backup tooling relies on these names.
const (
	DBFile        = "pigeon.db"
	SecretKeyFile = "secret.key"
)

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateKey(filepath.Join(dir, SecretKeyFile))
	if err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(filepath.Join(dir, DBFile)) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	for k, v := range DefaultSettings {
		if _, err := db.Exec(`INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, k, v); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{db: db, key: key}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Snapshot writes a transactionally consistent copy of the database to dest
// using SQLite's VACUUM INTO. dest must not exist.
func (s *Store) Snapshot(dest string) error {
	quoted := "'" + strings.ReplaceAll(filepath.ToSlash(dest), "'", "''") + "'"
	_, err := s.db.Exec("VACUUM INTO " + quoted)
	return err
}

// SecretKey returns a copy of the AES key used to encrypt account passwords.
func (s *Store) SecretKey() []byte {
	return slices.Clone(s.key)
}

func hasColumn(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func migrate(db *sql.DB) error {
	hasReplyTo, err := hasColumn(db, "messages", "reply_to")
	if err != nil {
		return err
	}
	if !hasReplyTo {
		if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN reply_to TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	hasExpiresAt, err := hasColumn(db, "tokens", "expires_at")
	if err != nil {
		return err
	}
	if !hasExpiresAt {
		if _, err := db.Exec(`ALTER TABLE tokens ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasLocked, err := hasColumn(db, "accounts", "locked")
	if err != nil {
		return err
	}
	if !hasLocked {
		if _, err := db.Exec(`ALTER TABLE accounts ADD COLUMN locked INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasSignature, err := hasColumn(db, "accounts", "signature")
	if err != nil {
		return err
	}
	if !hasSignature {
		if _, err := db.Exec(`ALTER TABLE accounts ADD COLUMN signature TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	for _, col := range []struct{ name, ddl string }{
		{"in_reply_to", `ALTER TABLE messages ADD COLUMN in_reply_to TEXT NOT NULL DEFAULT ''`},
		{"references_json", `ALTER TABLE messages ADD COLUMN references_json TEXT NOT NULL DEFAULT '[]'`},
		{"thread_key", `ALTER TABLE messages ADD COLUMN thread_key TEXT NOT NULL DEFAULT ''`},
	} {
		exists, err := hasColumn(db, "messages", col.name)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_thread ON messages(mailbox_id, thread_key, date DESC);
		CREATE INDEX IF NOT EXISTS idx_messages_account_msgid ON messages(account_id, message_id)`)
	return err
}

func loadOrCreateKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			return nil, fmt.Errorf("secret key %s has %d bytes, want 32", path, len(key))
		}
		return key, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Store) encrypt(plain string) ([]byte, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (s *Store) decrypt(data []byte) (string, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ---- accounts ----

func (s *Store) CreateAccount(a *Account, password string) (int64, error) {
	enc, err := s.encrypt(password)
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`
		INSERT INTO accounts (name, email, username, password_enc, imap_host, imap_port, imap_security,
			smtp_host, smtp_port, smtp_security, sent_mailbox, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Email, a.Username, enc, a.IMAPHost, a.IMAPPort, a.IMAPSecurity,
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SentMailbox, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	a.ID = id
	a.CreatedAt = now
	return id, nil
}

func (s *Store) UpdateAccount(a *Account, password *string) error {
	if password != nil {
		enc, err := s.encrypt(*password)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(`
			UPDATE accounts SET name=?, email=?, username=?, password_enc=?, imap_host=?, imap_port=?,
				imap_security=?, smtp_host=?, smtp_port=?, smtp_security=?, sent_mailbox=?
			WHERE id=?`,
			a.Name, a.Email, a.Username, enc, a.IMAPHost, a.IMAPPort, a.IMAPSecurity,
			a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SentMailbox, a.ID)
		return err
	}
	_, err := s.db.Exec(`
		UPDATE accounts SET name=?, email=?, username=?, imap_host=?, imap_port=?,
			imap_security=?, smtp_host=?, smtp_port=?, smtp_security=?, sent_mailbox=?
		WHERE id=?`,
		a.Name, a.Email, a.Username, a.IMAPHost, a.IMAPPort, a.IMAPSecurity,
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SentMailbox, a.ID)
	return err
}

func (s *Store) UpdateAccountName(id int64, name string) error {
	res, err := s.db.Exec(`UPDATE accounts SET name=? WHERE id=?`, name, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateAccountSignature(id int64, signature string) error {
	res, err := s.db.Exec(`UPDATE accounts SET signature=? WHERE id=?`, signature, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetAccountLocked(id int64, locked bool) error {
	res, err := s.db.Exec(`UPDATE accounts SET locked=? WHERE id=?`, locked, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateAccountPassword(id int64, password string) error {
	enc, err := s.encrypt(password)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE accounts SET password_enc=? WHERE id=?`, enc, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAccount(id int64) error {
	res, err := s.db.Exec(`DELETE FROM accounts WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const accountColumns = `a.id, a.name, a.email, a.username, a.imap_host, a.imap_port, a.imap_security,
	a.smtp_host, a.smtp_port, a.smtp_security, a.sent_mailbox, a.created_at, a.locked, a.signature,
	COALESCE((SELECT SUM(unread) FROM mailboxes WHERE account_id = a.id), 0)`

func scanAccount(sc interface{ Scan(...any) error }) (*Account, error) {
	var a Account
	err := sc.Scan(&a.ID, &a.Name, &a.Email, &a.Username, &a.IMAPHost, &a.IMAPPort, &a.IMAPSecurity,
		&a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity, &a.SentMailbox, &a.CreatedAt, &a.Locked, &a.Signature, &a.Unread)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT ` + accountColumns + ` FROM accounts a ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) GetAccount(id int64) (*Account, error) {
	a, err := scanAccount(s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts a WHERE a.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// AccountPassword returns the decrypted password of an account.
func (s *Store) AccountPassword(id int64) (string, error) {
	var enc []byte
	err := s.db.QueryRow(`SELECT password_enc FROM accounts WHERE id=?`, id).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return s.decrypt(enc)
}

// ---- mailboxes ----

// UpsertMailbox inserts or refreshes a mailbox and returns its ID.
func (s *Store) UpsertMailbox(m *Mailbox) (int64, error) {
	attrs, err := json.Marshal(nonNil(m.Attrs))
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`
		INSERT INTO mailboxes (account_id, name, path, delimiter, attrs)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, path) DO UPDATE SET
			name=excluded.name, delimiter=excluded.delimiter, attrs=excluded.attrs
		RETURNING id`,
		m.AccountID, m.Name, m.Path, m.Delimiter, string(attrs)).Scan(&id)
	if err != nil {
		return 0, err
	}
	m.ID = id
	return id, nil
}

func (s *Store) UpdateMailboxCounts(id int64, total, unread int) error {
	_, err := s.db.Exec(`UPDATE mailboxes SET total=?, unread=? WHERE id=?`, total, unread, id)
	return err
}

func (s *Store) UpdateMailboxSyncState(id int64, uidValidity, uidNext int64, syncedAt int64) error {
	_, err := s.db.Exec(`UPDATE mailboxes SET uid_validity=?, uid_next=?, last_sync_at=? WHERE id=?`,
		uidValidity, uidNext, syncedAt, id)
	return err
}

func (s *Store) ListMailboxes(accountID int64) ([]Mailbox, error) {
	rows, err := s.db.Query(`
		SELECT id, account_id, name, path, delimiter, attrs, uid_validity, uid_next, total, unread, last_sync_at
		FROM mailboxes WHERE account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mailbox{}
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortMailboxes(out)
	return out, nil
}

func (s *Store) GetMailbox(id int64) (*Mailbox, error) {
	m, err := scanMailbox(s.db.QueryRow(`
		SELECT id, account_id, name, path, delimiter, attrs, uid_validity, uid_next, total, unread, last_sync_at
		FROM mailboxes WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

func (s *Store) GetMailboxByPath(accountID int64, path string) (*Mailbox, error) {
	m, err := scanMailbox(s.db.QueryRow(`
		SELECT id, account_id, name, path, delimiter, attrs, uid_validity, uid_next, total, unread, last_sync_at
		FROM mailboxes WHERE account_id=? AND path=?`, accountID, path))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

func scanMailbox(sc interface{ Scan(...any) error }) (*Mailbox, error) {
	var m Mailbox
	var attrs string
	err := sc.Scan(&m.ID, &m.AccountID, &m.Name, &m.Path, &m.Delimiter, &attrs,
		&m.UIDValidity, &m.UIDNext, &m.Total, &m.Unread, &m.LastSyncAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(attrs), &m.Attrs)
	if m.Attrs == nil {
		m.Attrs = []string{}
	}
	return &m, nil
}

var mailboxAttrOrder = []string{"\\Inbox", "\\Flagged", "\\Sent", "\\Drafts", "\\Archive", "\\Junk", "\\Trash"}

func sortMailboxes(ms []Mailbox) {
	rank := func(m Mailbox) int {
		if strings.EqualFold(m.Path, "INBOX") {
			return 0
		}
		for i, attr := range mailboxAttrOrder {
			if hasAttr(m.Attrs, attr) {
				return i
			}
		}
		return len(mailboxAttrOrder)
	}
	sort.SliceStable(ms, func(i, j int) bool {
		ri, rj := rank(ms[i]), rank(ms[j])
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(ms[i].Name) < strings.ToLower(ms[j].Name)
	})
}

func hasAttr(attrs []string, name string) bool {
	for _, a := range attrs {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

func (s *Store) MaxUID(mailboxID int64) (uint32, error) {
	var uid int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(uid), 0) FROM messages WHERE mailbox_id=?`, mailboxID).Scan(&uid)
	return uint32(uid), err
}

// OldestMessageDate returns the date of the oldest cached message, or 0 when
// the mailbox has no cached messages.
func (s *Store) OldestMessageDate(mailboxID int64) (int64, error) {
	var date int64
	err := s.db.QueryRow(`SELECT COALESCE(MIN(date), 0) FROM messages WHERE mailbox_id=?`, mailboxID).Scan(&date)
	return date, err
}

// MessageUIDsInRange returns the set of cached UIDs of a mailbox in [low, high].
func (s *Store) MessageUIDsInRange(mailboxID int64, low, high uint32) (map[uint32]struct{}, error) {
	rows, err := s.db.Query(`SELECT uid FROM messages WHERE mailbox_id=? AND uid BETWEEN ? AND ?`, mailboxID, low, high)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uids := make(map[uint32]struct{})
	for rows.Next() {
		var uid uint32
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		uids[uid] = struct{}{}
	}
	return uids, rows.Err()
}

func (s *Store) ResetMailboxMessages(mailboxID int64) error {
	_, err := s.db.Exec(`DELETE FROM messages WHERE mailbox_id=?`, mailboxID)
	return err
}

// ---- messages ----

func nonNil[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func marshalList[T any](in []T) string {
	b, _ := json.Marshal(nonNil(in))
	return string(b)
}

// UpsertMessage stores a message. When the message's body was loaded, body,
// snippet and attachment fields are written; otherwise bodies already in the
// database are preserved.
func (s *Store) UpsertMessage(m *Message) error {
	_, err := s.UpsertMessageID(m)
	return err
}

// UpsertMessageID is UpsertMessage returning the row id so callers can store
// child rows such as attachments.
func (s *Store) UpsertMessageID(m *Message) (int64, error) {
	flags := marshalList(m.Flags)
	date := m.Date
	if date == 0 {
		date = time.Now().Unix()
	}
	var id int64
	err := s.db.QueryRow(`
		INSERT INTO messages (account_id, mailbox_id, uid, message_id, subject, from_json, to_json, cc_json, reply_to,
			in_reply_to, references_json, thread_key,
			date, snippet, body_text, body_html, flags, seen, flagged, answered, has_attachments, size,
			body_loaded, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mailbox_id, uid) DO UPDATE SET
			message_id=excluded.message_id, subject=excluded.subject, from_json=excluded.from_json,
			to_json=excluded.to_json, cc_json=excluded.cc_json, reply_to=excluded.reply_to, date=excluded.date, flags=excluded.flags,
			in_reply_to=excluded.in_reply_to,
			references_json=CASE WHEN excluded.references_json != '[]' THEN excluded.references_json ELSE messages.references_json END,
			thread_key=CASE WHEN messages.thread_key != '' THEN messages.thread_key ELSE excluded.thread_key END,
			seen=excluded.seen, flagged=excluded.flagged, answered=excluded.answered, size=excluded.size,
			snippet=CASE WHEN excluded.body_loaded THEN excluded.snippet ELSE messages.snippet END,
			body_text=CASE WHEN excluded.body_loaded THEN excluded.body_text ELSE messages.body_text END,
			body_html=CASE WHEN excluded.body_loaded THEN excluded.body_html ELSE messages.body_html END,
			has_attachments=CASE WHEN excluded.body_loaded THEN excluded.has_attachments ELSE messages.has_attachments END,
			body_loaded=CASE WHEN excluded.body_loaded THEN 1 ELSE messages.body_loaded END
		RETURNING id`,
		m.AccountID, m.MailboxID, m.UID, m.MessageID, m.Subject, marshalList(m.From), marshalList(m.To),
		marshalList(m.Cc), marshalList(m.ReplyTo), m.InReplyTo, marshalList(m.References), m.ThreadKey,
		date, m.Snippet, m.BodyText, m.BodyHTML, flags, boolInt(m.Seen), boolInt(m.Flagged),
		boolInt(m.Answered), boolInt(m.HasAttachments), m.Size, boolInt(m.BodyLoaded), time.Now().Unix()).Scan(&id)
	return id, err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const messageColumns = `m.id, m.account_id, m.mailbox_id, m.uid, m.message_id, m.subject,
	m.from_json, m.to_json, m.cc_json, m.reply_to, m.date, m.snippet, m.flags, m.seen, m.flagged, m.answered,
	m.has_attachments, m.size, m.body_loaded,
	m.in_reply_to, m.references_json, m.thread_key`

func scanMessage(sc interface{ Scan(...any) error }, withBody bool) (*Message, error) {
	var m Message
	var from, to, cc, replyTo, flags, references string
	dest := []any{&m.ID, &m.AccountID, &m.MailboxID, &m.UID, &m.MessageID, &m.Subject,
		&from, &to, &cc, &replyTo, &m.Date, &m.Snippet, &flags, &m.Seen, &m.Flagged, &m.Answered,
		&m.HasAttachments, &m.Size, &m.BodyLoaded,
		&m.InReplyTo, &references, &m.ThreadKey}
	var bodyText, bodyHTML, mailboxPath sql.NullString
	if withBody {
		dest = append(dest, &bodyText, &bodyHTML, &mailboxPath)
	}
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(from), &m.From)
	_ = json.Unmarshal([]byte(to), &m.To)
	_ = json.Unmarshal([]byte(cc), &m.Cc)
	_ = json.Unmarshal([]byte(replyTo), &m.ReplyTo)
	_ = json.Unmarshal([]byte(references), &m.References)
	_ = json.Unmarshal([]byte(flags), &m.Flags)
	m.From = nonNil(m.From)
	m.To = nonNil(m.To)
	m.Cc = nonNil(m.Cc)
	m.ReplyTo = nonNil(m.ReplyTo)
	m.References = nonNil(m.References)
	m.Flags = nonNil(m.Flags)
	if withBody {
		m.BodyText = bodyText.String
		m.BodyHTML = bodyHTML.String
		m.Mailbox = mailboxPath.String
	}
	return &m, nil
}

func (s *Store) GetMessage(id int64) (*Message, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+`, m.body_text, m.body_html, mb.path
		FROM messages m JOIN mailboxes mb ON mb.id = m.mailbox_id WHERE m.id=?`, id)
	m, err := scanMessage(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

// UpdateMessageBody stores a fetched body and returns the refreshed message.
func (s *Store) UpdateMessageBody(id int64, bodyText, bodyHTML, snippet string, hasAttachments bool, size int64) error {
	_, err := s.db.Exec(`
		UPDATE messages SET body_text=?, body_html=?, snippet=?, has_attachments=?, size=?, body_loaded=1
		WHERE id=?`,
		bodyText, bodyHTML, snippet, boolInt(hasAttachments), size, id)
	return err
}

// ---- attachments ----

// SaveMessageAttachments replaces the stored attachments of a message.
func (s *Store) SaveMessageAttachments(messageID int64, atts []AttachmentData) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM attachments WHERE message_id=?`, messageID); err != nil {
		return err
	}
	for _, att := range atts {
		if _, err := tx.Exec(`INSERT INTO attachments (message_id, filename, content_type, size, data)
			VALUES (?, ?, ?, ?, ?)`, messageID, att.Filename, att.ContentType, len(att.Data), att.Data); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListMessageAttachments returns attachment metadata without the payloads.
func (s *Store) ListMessageAttachments(messageID int64) ([]Attachment, error) {
	rows, err := s.db.Query(`SELECT id, filename, content_type, size FROM attachments
		WHERE message_id=? ORDER BY id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		var att Attachment
		if err := rows.Scan(&att.ID, &att.Filename, &att.ContentType, &att.Size); err != nil {
			return nil, err
		}
		out = append(out, att)
	}
	return out, rows.Err()
}

// CountMessageAttachments reports how many attachments a message has stored.
func (s *Store) CountMessageAttachments(messageID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM attachments WHERE message_id=?`, messageID).Scan(&n)
	return n, err
}

// GetAttachment returns the metadata and payload of one attachment.
func (s *Store) GetAttachment(id int64) (*Attachment, []byte, error) {
	var att Attachment
	var data []byte
	err := s.db.QueryRow(`SELECT id, filename, content_type, size, data FROM attachments WHERE id=?`, id).
		Scan(&att.ID, &att.Filename, &att.ContentType, &att.Size, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return &att, data, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func messageFilters(opts ListOptions, where []string, args []any) ([]string, []any) {
	if q := strings.TrimSpace(opts.Query); q != "" {
		pattern := "%" + escapeLike(q) + "%"
		where = append(where, `(m.subject LIKE ? ESCAPE '\' OR m.snippet LIKE ? ESCAPE '\' OR m.body_text LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern)
	}
	if opts.UnseenOnly {
		where = append(where, "m.seen = 0")
	}
	if opts.Since > 0 {
		where = append(where, "m.date >= ?")
		args = append(args, opts.Since)
	}
	return where, args
}

func (s *Store) ListMessages(mailboxID int64, opts ListOptions) ([]Message, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{"m.mailbox_id = ?"}
	args := []any{mailboxID}
	where, args = messageFilters(opts, where, args)
	query := `SELECT ` + messageColumns + ` FROM messages m WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY m.date DESC, m.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, opts.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// ListInboxMessages lists messages across every account's INBOX, newest
// first. The mailbox matching mirrors the web client's isInbox helper.
func (s *Store) ListInboxMessages(opts ListOptions) ([]Message, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{`(lower(mb.path) = 'inbox' OR lower(mb.name) = 'inbox' OR lower(mb.attrs) LIKE '%inbox%')`}
	where, args := messageFilters(opts, where, nil)
	query := `SELECT ` + messageColumns + ` FROM messages m JOIN mailboxes mb ON mb.id = m.mailbox_id WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY m.date DESC, m.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, opts.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// ListStarredMessages lists every flagged message across all accounts,
// newest first. Mirrors ListInboxMessages without the inbox constraint.
func (s *Store) ListStarredMessages(opts ListOptions) ([]Message, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	where := []string{"m.flagged = 1"}
	where, args := messageFilters(opts, where, nil)
	query := `SELECT ` + messageColumns + ` FROM messages m WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY m.date DESC, m.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, opts.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// Thread groups the cached messages of one conversation inside a mailbox,
// oldest first.
type Thread struct {
	ThreadKey  string    `json:"threadKey"`
	Subject    string    `json:"subject"` // subject of the newest message
	LatestDate int64     `json:"latestDate"`
	Count      int       `json:"count"`
	Unread     int       `json:"unread"`
	Messages   []Message `json:"messages"`
}

// messageThreadKeyExpr falls back to the row id for messages synced before
// thread keys existed, keeping each of them in its own thread.
const messageThreadKeyExpr = `CASE WHEN m.thread_key = '' THEN 'uid:' || m.id ELSE m.thread_key END`

// GetThreadKeyForMessageID resolves the thread key of an already-cached
// message by its RFC 5322 Message-ID. found is false when no cached message
// with a known thread key carries that id.
func (s *Store) GetThreadKeyForMessageID(accountID int64, msgID string) (key string, found bool, err error) {
	if msgID == "" {
		return "", false, nil
	}
	err = s.db.QueryRow(`SELECT thread_key FROM messages
		WHERE account_id=? AND message_id=? AND thread_key != '' ORDER BY id LIMIT 1`, accountID, msgID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// UpdateMessageThreadHeaders stores the threading headers of a message and
// its resolved thread key. An empty key keeps the existing one.
func (s *Store) UpdateMessageThreadHeaders(id int64, inReplyTo string, references []string, threadKey string) error {
	_, err := s.db.Exec(`UPDATE messages SET in_reply_to=?, references_json=?,
		thread_key=CASE WHEN ? != '' THEN ? ELSE thread_key END WHERE id=?`,
		inReplyTo, marshalList(references), threadKey, threadKey, id)
	return err
}

// QueryThreads lists the threads of a mailbox, newest thread first, with the
// messages of each thread returned oldest first.
func (s *Store) QueryThreads(mailboxID int64, opts ListOptions) ([]Thread, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	where := []string{"m.mailbox_id = ?"}
	args := []any{mailboxID}
	where, args = messageFilters(opts, where, args)
	base := `FROM messages m WHERE ` + strings.Join(where, " AND ")

	rows, err := s.db.Query(`SELECT `+messageThreadKeyExpr+` AS k, COUNT(*), MAX(m.date), SUM(CASE WHEN m.seen = 0 THEN 1 ELSE 0 END) `+
		base+` GROUP BY k ORDER BY MAX(m.date) DESC, MAX(m.id) DESC LIMIT ? OFFSET ?`,
		append(args, limit, opts.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	byKey := make(map[string]*Thread)
	for rows.Next() {
		var key string
		var count, unread int
		var latest int64
		if err := rows.Scan(&key, &count, &latest, &unread); err != nil {
			return nil, err
		}
		keys = append(keys, key)
		byKey[key] = &Thread{ThreadKey: key, LatestDate: latest, Count: count, Unread: unread, Messages: []Message{}}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Thread, 0, len(keys))
	if len(keys) == 0 {
		return out, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	msgArgs := append([]any{}, args...)
	for _, k := range keys {
		msgArgs = append(msgArgs, k)
	}
	msgRows, err := s.db.Query(`SELECT `+messageColumns+` `+base+` AND `+messageThreadKeyExpr+` IN (`+placeholders+`)
		ORDER BY m.date ASC, m.id ASC`, msgArgs...)
	if err != nil {
		return nil, err
	}
	defer msgRows.Close()
	for msgRows.Next() {
		m, err := scanMessage(msgRows, false)
		if err != nil {
			return nil, err
		}
		key := m.ThreadKey
		if key == "" {
			key = "uid:" + strconv.FormatInt(m.ID, 10)
		}
		if t, ok := byKey[key]; ok {
			t.Messages = append(t.Messages, *m)
			t.Subject = m.Subject
		}
	}
	if err := msgRows.Err(); err != nil {
		return nil, err
	}
	for _, key := range keys {
		out = append(out, *byKey[key])
	}
	return out, nil
}

// SearchMessages searches cached messages across every mailbox of an account,
// or all accounts when AccountID is 0. Query matches metadata (subject and
// address fields) by default; Body extends it to snippets and body text.
func (s *Store) SearchMessages(opts SearchOptions) ([]Message, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	var where []string
	var args []any
	if opts.AccountID != 0 {
		where = append(where, "m.account_id = ?")
		args = append(args, opts.AccountID)
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		pattern := "%" + escapeLike(q) + "%"
		cols := `m.subject LIKE ? ESCAPE '\' OR m.from_json LIKE ? ESCAPE '\' OR m.to_json LIKE ? ESCAPE '\' OR m.cc_json LIKE ? ESCAPE '\'`
		args = append(args, pattern, pattern, pattern, pattern)
		if opts.Body {
			cols += ` OR m.snippet LIKE ? ESCAPE '\' OR m.body_text LIKE ? ESCAPE '\'`
			args = append(args, pattern, pattern)
		}
		where = append(where, "("+cols+")")
	}
	if from := strings.TrimSpace(opts.From); from != "" {
		where = append(where, `m.from_json LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(from)+"%")
	}
	if subject := strings.TrimSpace(opts.Subject); subject != "" {
		where = append(where, `m.subject LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(subject)+"%")
	}
	if opts.Since > 0 {
		where = append(where, "m.date >= ?")
		args = append(args, opts.Since)
	}
	if opts.Until > 0 {
		where = append(where, "m.date <= ?")
		args = append(args, opts.Until)
	}
	query := `SELECT ` + messageColumns + `, m.body_text, m.body_html, mb.path
		FROM messages m JOIN mailboxes mb ON mb.id = m.mailbox_id`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY m.date DESC, m.id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// Contacts aggregates addresses from the headers of recent messages that
// mention q, ranked by prefix match, frequency and recency. It reads only the
// local cache and is meant for compose-time autocomplete.
func (s *Store) Contacts(q string, limit int) ([]Contact, error) {
	q = strings.TrimSpace(q)
	if limit <= 0 {
		limit = 8
	}
	if limit > 50 {
		limit = 50
	}
	out := []Contact{}
	if q == "" {
		return out, nil
	}
	lowerQ := strings.ToLower(q)
	pattern := "%" + escapeLike(lowerQ) + "%"
	rows, err := s.db.Query(`SELECT from_json, to_json, cc_json, date FROM messages
		WHERE lower(from_json) LIKE ? ESCAPE '\'
			OR lower(to_json) LIKE ? ESCAPE '\'
			OR lower(cc_json) LIKE ? ESCAPE '\'
		ORDER BY date DESC, id DESC LIMIT 3000`, pattern, pattern, pattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type candidate struct {
		addr   string
		name   string
		count  int
		latest int64
		prefix bool
	}
	byAddr := map[string]*candidate{}
	for rows.Next() {
		var fromJSON, toJSON, ccJSON string
		var date int64
		if err := rows.Scan(&fromJSON, &toJSON, &ccJSON, &date); err != nil {
			return nil, err
		}
		inMessage := map[string]bool{}
		for _, field := range []string{fromJSON, toJSON, ccJSON} {
			var addrs []Address
			if json.Unmarshal([]byte(field), &addrs) != nil {
				continue
			}
			for _, a := range addrs {
				addr := strings.TrimSpace(a.Address)
				if addr == "" || !strings.Contains(addr, "@") {
					continue
				}
				key := strings.ToLower(addr)
				if inMessage[key] {
					continue
				}
				inMessage[key] = true
				c := byAddr[key]
				if c == nil {
					c = &candidate{addr: addr, latest: date}
					byAddr[key] = c
				}
				c.count++
				if c.name == "" {
					c.name = strings.TrimSpace(a.Name)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	matches := make([]*candidate, 0, len(byAddr))
	for key, c := range byAddr {
		name := strings.ToLower(c.name)
		if !strings.Contains(name, lowerQ) && !strings.Contains(key, lowerQ) {
			continue
		}
		c.prefix = strings.HasPrefix(key, lowerQ) || strings.HasPrefix(name, lowerQ)
		matches = append(matches, c)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.prefix != b.prefix {
			return a.prefix
		}
		if a.count != b.count {
			return a.count > b.count
		}
		if a.latest != b.latest {
			return a.latest > b.latest
		}
		return a.addr < b.addr
	})
	for _, c := range matches {
		if len(out) >= limit {
			break
		}
		out = append(out, Contact{Name: c.name, Address: c.addr})
	}
	return out, nil
}

// SetFlags updates read/flagged state locally, adjusting the mailbox unread
// counter. The caller is responsible for syncing the change to the IMAP server.
func (s *Store) SetFlags(id int64, seen, flagged *bool) (*Message, error) {
	m, err := s.GetMessage(id)
	if err != nil {
		return nil, err
	}
	wasSeen := m.Seen
	if seen != nil {
		m.Seen = *seen
	}
	if flagged != nil {
		m.Flagged = *flagged
	}
	flags := []string{}
	for _, f := range m.Flags {
		if strings.EqualFold(f, `\Seen`) || strings.EqualFold(f, `\Flagged`) {
			continue
		}
		flags = append(flags, f)
	}
	if m.Seen {
		flags = append(flags, `\Seen`)
	}
	if m.Flagged {
		flags = append(flags, `\Flagged`)
	}
	_, err = s.db.Exec(`UPDATE messages SET flags=?, seen=?, flagged=? WHERE id=?`,
		marshalList(flags), boolInt(m.Seen), boolInt(m.Flagged), id)
	if err != nil {
		return nil, err
	}
	if seen != nil && wasSeen != m.Seen {
		delta := 1
		if m.Seen {
			delta = -1
		}
		_, _ = s.db.Exec(`
			UPDATE mailboxes SET unread = MAX(0, unread + ?) WHERE id = ?`, delta, m.MailboxID)
	}
	m.Flags = flags
	return m, nil
}

// DeleteMessage removes one cached message. Attachments cascade with the row
// and the mailbox counters are decremented to match.
func (s *Store) DeleteMessage(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mailboxID int64
	var seen int
	err = tx.QueryRow(`SELECT mailbox_id, seen FROM messages WHERE id=?`, id).Scan(&mailboxID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE mailboxes SET total = MAX(0, total - 1), unread = MAX(0, unread - ?) WHERE id = ?`,
		1-seen, mailboxID); err != nil {
		return err
	}
	return tx.Commit()
}

// MoveMessage retargets a cached message to another mailbox after the IMAP
// server copied it there and expunged the source copy. Counter deltas move
// with the message: total and unread shift from the source to the destination.
func (s *Store) MoveMessage(id, destMailboxID int64, destUID uint32) (*Message, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var srcMailboxID int64
	var seen int
	err = tx.QueryRow(`SELECT mailbox_id, seen FROM messages WHERE id=?`, id).Scan(&srcMailboxID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE messages SET mailbox_id=?, uid=? WHERE id=?`, destMailboxID, destUID, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE mailboxes SET total = MAX(0, total - 1), unread = MAX(0, unread - ?) WHERE id = ?`,
		1-seen, srcMailboxID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE mailboxes SET total = total + 1, unread = unread + ? WHERE id = ?`,
		1-seen, destMailboxID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetMessage(id)
}

// ---- tokens ----

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// CreateToken issues a token that expires at the given Unix time. Pass 0 to
// create a token that never expires.
func (s *Store) CreateToken(name string, expiresAt int64) (string, *Token, error) {
	if strings.TrimSpace(name) == "" {
		name = "api"
	}
	if !tokenNamePattern.MatchString(name) {
		return "", nil, ErrInvalidTokenName
	}
	token := "pigeon_" + randomHex(24)
	id := randomHex(8)
	now := time.Now().Unix()
	if expiresAt < 0 {
		expiresAt = 0
	}
	_, err := s.db.Exec(`INSERT INTO tokens (id, name, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		id, name, hashToken(token), now, expiresAt)
	if err != nil {
		return "", nil, err
	}
	return token, &Token{ID: id, Name: name, CreatedAt: now, ExpiresAt: expiresAt}, nil
}

// EnsureInitialToken creates a token named "initial" when none exist. It
// returns the plaintext token only when it created one.
func (s *Store) EnsureInitialToken() (string, bool, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tokens`).Scan(&n); err != nil {
		return "", false, err
	}
	if n > 0 {
		return "", false, nil
	}
	token, _, err := s.CreateToken("initial", 0)
	if err != nil {
		return "", false, err
	}
	return token, true, nil
}

func (s *Store) ListTokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, name, created_at, last_used_at, expires_at FROM tokens ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RevokeToken(id string) error {
	res, err := s.db.Exec(`DELETE FROM tokens WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeTokenByName deletes every token with the given name and reports how
// many were removed.
func (s *Store) RevokeTokenByName(name string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM tokens WHERE name=?`, name)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) ValidateToken(token string) bool {
	if token == "" {
		return false
	}
	var id string
	now := time.Now().Unix()
	err := s.db.QueryRow(`SELECT id FROM tokens WHERE token_hash=? AND (expires_at=0 OR expires_at>?)`,
		hashToken(token), now).Scan(&id)
	if err != nil {
		return false
	}
	_, _ = s.db.Exec(`UPDATE tokens SET last_used_at=? WHERE id=?`, now, id)
	return true
}

func (s *Store) Settings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) UpdateSettings(kv map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range kv {
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SecretSetting returns the decrypted value stored under key, or "" when the
// key is absent. Secrets live in settings_secret, never in the plaintext
// settings map handed out by Settings().
func (s *Store) SecretSetting(key string) (string, error) {
	var enc []byte
	err := s.db.QueryRow(`SELECT value FROM settings_secret WHERE key=?`, key).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.decrypt(enc)
}

func (s *Store) SetSecretSetting(key, plain string) error {
	enc, err := s.encrypt(plain)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings_secret (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, enc)
	return err
}

func (s *Store) DeleteSecretSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings_secret WHERE key=?`, key)
	return err
}

// UpdateSettingsAndSecret writes both tables in one transaction so callers
// keep the "no partial commit" guarantee. secret == nil leaves the secret
// untouched; an empty string deletes the row.
func (s *Store) UpdateSettingsAndSecret(kv map[string]string, secretKey string, secret *string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range kv {
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return err
		}
	}
	if secret != nil {
		if *secret == "" {
			if _, err := tx.Exec(`DELETE FROM settings_secret WHERE key=?`, secretKey); err != nil {
				return err
			}
		} else {
			enc, err := s.encrypt(*secret)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO settings_secret (key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, secretKey, enc); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// RefreshLocalCounts counts retained messages, including expired remote mail.
func (s *Store) RefreshLocalCounts(id int64) (total, unread int, err error) {
	err = s.db.QueryRow("SELECT count(*),count(*) FILTER (WHERE seen=0) FROM messages WHERE mailbox_id=?", id).Scan(&total, &unread)
	if err == nil {
		err = s.UpdateMailboxCounts(id, total, unread)
	}
	return
}
