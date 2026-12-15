package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	gomail "github.com/wneessen/go-mail"

	"github.com/mars-base/pigeon/internal/proxy"
	"github.com/mars-base/pigeon/internal/store"
)

// Attachment carries one outbound file; Content is standard base64.
type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"contentType,omitempty"`
	Content     string `json:"content"`
}

type SendRequest struct {
	To          []string     `json:"to"`
	Cc          []string     `json:"cc"`
	Bcc         []string     `json:"bcc"`
	Subject     string       `json:"subject"`
	Text        string       `json:"text"`
	HTML        string       `json:"html,omitempty"`
	InReplyTo   string       `json:"inReplyTo,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

type SendResult struct {
	MessageID string `json:"messageId"`
	Appended  bool   `json:"appended"`
	Warning   string `json:"warning,omitempty"`
}

// Send delivers a message over SMTP and appends a copy to the Sent mailbox.
func (s *Service) Send(ctx context.Context, accountID int64, req SendRequest) (*SendResult, error) {
	acct, err := s.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	if acct.IMAPSecurity == Cloudflare || acct.IMAPSecurity == Google {
		return nil, errors.New("this account is receive-only")
	}
	if len(req.To)+len(req.Cc)+len(req.Bcc) == 0 {
		return nil, fmt.Errorf("%w: at least one recipient is required", ErrInvalidSendRequest)
	}
	password, err := s.Store.AccountPassword(accountID)
	if err != nil {
		return nil, err
	}

	msg, messageID, err := buildOutboundMessage(acct, req)
	if err != nil {
		return nil, err
	}

	opts := []gomail.Option{
		gomail.WithPort(acct.SMTPPort),
		gomail.WithTimeout(30 * time.Second),
		gomail.WithTLSPolicy(gomail.TLSMandatory),
		gomail.WithTLSConfig(tlsConfigForHost(acct.SMTPHost)),
	}
	switch acct.SMTPSecurity {
	case "tls":
		opts = append(opts, gomail.WithSSL())
	case "none":
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	}
	if acct.Username != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthPlain))
	} else {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthNoAuth))
	}
	dialer, err := proxy.Load(s.Store)
	if err != nil {
		return nil, fmt.Errorf("outbound proxy: %w", err)
	}
	if dialer != nil {
		opts = append(opts, gomail.WithDialContextFunc(smtpDialViaProxy(dialer, acct)))
	}
	client, err := gomail.NewClient(acct.SMTPHost, opts...)
	if err != nil {
		return nil, err
	}
	client.SetUsername(acct.Username)
	client.SetPassword(password)
	if err := client.DialAndSendWithContext(ctx, msg); err != nil {
		return nil, fmt.Errorf("smtp %s: %w", net.JoinHostPort(acct.SMTPHost, strconv.Itoa(acct.SMTPPort)), err)
	}

	res := &SendResult{MessageID: messageID}
	var raw bytes.Buffer
	if _, err := msg.WriteTo(&raw); err == nil {
		appended, warn := s.appendToSent(acct, raw.Bytes())
		res.Appended = appended
		if warn != "" {
			res.Warning = warn
		}
	}
	return res, nil
}

// ErrInvalidSendRequest marks failures caused by the request payload itself,
// so callers can answer 4xx instead of a delivery error.
var ErrInvalidSendRequest = errors.New("invalid send request")

// buildOutboundMessage assembles the message shared by sending and draft
// saving; the returned Message-ID has no angle brackets.
func buildOutboundMessage(acct *store.Account, req SendRequest) (*gomail.Msg, string, error) {
	msg := gomail.NewMsg()
	if acct.Name != "" {
		if err := msg.FromFormat(acct.Name, acct.Email); err != nil {
			return nil, "", fmt.Errorf("invalid sender address: %w", err)
		}
	} else if err := msg.From(acct.Email); err != nil {
		return nil, "", fmt.Errorf("invalid sender address: %w", err)
	}
	for _, rcpt := range req.To {
		if err := msg.AddTo(rcpt); err != nil {
			return nil, "", fmt.Errorf("invalid To address %q: %w", rcpt, err)
		}
	}
	for _, rcpt := range req.Cc {
		if err := msg.AddCc(rcpt); err != nil {
			return nil, "", fmt.Errorf("invalid Cc address %q: %w", rcpt, err)
		}
	}
	for _, rcpt := range req.Bcc {
		if err := msg.AddBcc(rcpt); err != nil {
			return nil, "", fmt.Errorf("invalid Bcc address %q: %w", rcpt, err)
		}
	}
	msg.Subject(req.Subject)
	msg.SetBodyString(gomail.TypeTextPlain, req.Text)
	if req.HTML != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, req.HTML)
	}
	if req.InReplyTo != "" {
		ref := "<" + strings.Trim(req.InReplyTo, "<>") + ">"
		msg.SetGenHeader(gomail.HeaderInReplyTo, ref)
		msg.SetGenHeader(gomail.HeaderReferences, ref)
	}
	if err := attachFiles(msg, req.Attachments); err != nil {
		return nil, "", err
	}
	messageID := randomID() + "@" + emailDomain(acct.Email)
	msg.SetGenHeader(gomail.HeaderMessageID, "<"+messageID+">")
	return msg, messageID, nil
}

// maxSendAttachmentBytes caps the decoded attachment payload per message.
// Mail providers reject messages at roughly 25 MB, and MCP send calls bypass
// the REST handler's request-body limit, so the check lives here.
const maxSendAttachmentBytes = 25 << 20

// attachFiles decodes the base64 payloads and adds them to the message.
func attachFiles(msg *gomail.Msg, atts []Attachment) error {
	var total int64
	for i, att := range atts {
		if strings.TrimSpace(att.Filename) == "" || strings.ContainsAny(att.Filename, "\r\n") {
			return fmt.Errorf("%w: attachment %d: invalid filename", ErrInvalidSendRequest, i+1)
		}
		// DecodedLen gives a cheap upper bound before decoding anything.
		if total+int64(base64.StdEncoding.DecodedLen(len(att.Content))) > maxSendAttachmentBytes {
			return fmt.Errorf("%w: attachments exceed the 25 MB total size limit", ErrInvalidSendRequest)
		}
		var opts []gomail.FileOption
		if att.ContentType != "" {
			mediaType, _, err := mime.ParseMediaType(att.ContentType)
			if err != nil {
				return fmt.Errorf("%w: attachment %q: invalid contentType: %v", ErrInvalidSendRequest, att.Filename, err)
			}
			opts = append(opts, gomail.WithFileContentType(gomail.ContentType(mediaType)))
		}
		data, err := base64.StdEncoding.DecodeString(att.Content)
		if err != nil {
			return fmt.Errorf("%w: attachment %q: content is not valid base64", ErrInvalidSendRequest, att.Filename)
		}
		total += int64(len(data))
		if err := msg.AttachReader(att.Filename, bytes.NewReader(data), opts...); err != nil {
			return fmt.Errorf("%w: attachment %q: %v", ErrInvalidSendRequest, att.Filename, err)
		}
	}
	return nil
}

func (s *Service) appendToSent(acct *store.Account, raw []byte) (bool, string) {
	c, err := s.connect(acct)
	if err != nil {
		return false, "sent copy not saved: " + err.Error()
	}
	defer c.Close()

	path := acct.SentMailbox
	if list, err := imapReply(c, imapReplyTimeout, func() ([]*imap.ListData, error) {
		return c.List("", "*", nil).Collect()
	}); err == nil {
		for _, ld := range list {
			if hasMailboxAttr(ld.Attrs, imap.MailboxAttrSent) {
				path = ld.Mailbox
				break
			}
		}
	}
	if path == "" {
		return false, "sent copy not saved: no Sent mailbox configured"
	}
	appendCmd := c.Append(path, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := appendCmd.Write(raw); err != nil {
		return false, "sent copy not saved: " + err.Error()
	}
	if err := imapReplyErr(c, imapAppendTimeout, appendCmd.Close); err != nil {
		return false, "sent copy not saved: " + err.Error()
	}
	return true, ""
}

func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

func emailDomain(email string) string {
	if i := strings.LastIndexByte(email, '@'); i >= 0 {
		return email[i+1:]
	}
	return "localhost"
}
