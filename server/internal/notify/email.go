package notify

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// SMTPConfig is the server-wide outbound mail relay, shared by alert emails,
// password-reset links and invitations.
type SMTPConfig struct {
	Host string
	Port int
	User string
	Pass string
	From string // From address; defaults to User when empty
}

var smtpCfg SMTPConfig

// ConfigureSMTP sets the outbound mail relay. A zero Host disables email.
func ConfigureSMTP(c SMTPConfig) {
	if c.From == "" {
		c.From = c.User
	}
	smtpCfg = c
}

// SMTPEnabled reports whether an outbound mail relay is configured.
func SMTPEnabled() bool { return smtpCfg.Host != "" }

// emailConfig is the per-channel config JSON for type "email".
type emailConfig struct {
	Recipients []string `json:"recipients"`
}

func sendEmailChannel(ch Channel, m Message) error {
	var cfg emailConfig
	if len(ch.Config) > 0 {
		_ = json.Unmarshal(ch.Config, &cfg)
	}
	if len(cfg.Recipients) == 0 {
		return errors.New("email channel has no recipients")
	}
	subject := fmt.Sprintf("[%s] %s", strings.ToUpper(m.Severity), m.Title)
	body := m.Text
	if m.Device != "" {
		body = "设备：" + m.Device + "\n" + body
	}
	return SendMail(cfg.Recipients, subject, body)
}

// SendMail delivers a plain-text UTF-8 message to recipients via the configured relay.
// Supports both implicit TLS (port 465) and STARTTLS (typically 587).
func SendMail(to []string, subject, body string) error {
	if smtpCfg.Host == "" {
		return errors.New("SMTP not configured")
	}
	from := smtpCfg.From
	msg := buildMessage(from, to, subject, body)
	addr := net.JoinHostPort(smtpCfg.Host, fmt.Sprintf("%d", smtpCfg.Port))
	var auth smtp.Auth
	if smtpCfg.User != "" {
		auth = smtp.PlainAuth("", smtpCfg.User, smtpCfg.Pass, smtpCfg.Host)
	}
	if smtpCfg.Port == 465 {
		return sendImplicitTLS(addr, auth, from, to, msg)
	}
	return smtp.SendMail(addr, auth, from, to, msg)
}

func buildMessage(from string, to []string, subject, body string) []byte {
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	b.WriteString("Subject: " + mimeEncode(subject) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	return []byte(b.String())
}

// mimeEncode base64-encodes a header value so non-ASCII (Chinese) subjects survive.
func mimeEncode(s string) string {
	if isASCII(s) {
		return s
	}
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

// sendImplicitTLS handles port-465 servers that expect TLS from the first byte.
func sendImplicitTLS(addr string, auth smtp.Auth, from string, to []string, msg []byte) error {
	host, _, _ := net.SplitHostPort(addr)
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer func() { _ = cl.Quit() }()
	if auth != nil {
		if err := cl.Auth(auth); err != nil {
			return err
		}
	}
	if err := cl.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := cl.Rcpt(r); err != nil {
			return err
		}
	}
	wc, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(msg); err != nil {
		return err
	}
	return wc.Close()
}
