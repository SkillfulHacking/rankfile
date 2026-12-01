package server

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

type MailConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	From     string // "Rankfile <chess@example.net>"
	TLSMode  string // "starttls" (default), "tls" (implicit, port 465) or "none" (LAN relays only)
}

func (m MailConfig) Enabled() bool { return m.Host != "" && m.From != "" }

// send delivers a plain-text email. Header injection is prevented by rejecting CR/LF in header values.
func (m MailConfig) send(to, subject, body string) error {
	for _, v := range []string{to, subject, m.From} {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("mail: invalid header value")
		}
	}
	port := m.Port
	if port == 0 {
		port = 587
		if m.TLSMode == "tls" {
			port = 465
		}
	}
	addr := net.JoinHostPort(m.Host, fmt.Sprint(port))
	msg := "From: " + m.From + "\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n")
	from := m.From
	if i := strings.LastIndex(from, "<"); i >= 0 {
		from = strings.Trim(from[i:], "<> ")
	}
	tlsCfg := &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}
	var c *smtp.Client
	var err error
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if m.TLSMode == "tls" {
		conn, derr := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if derr != nil {
			return derr
		}
		c, err = smtp.NewClient(conn, m.Host)
	} else {
		conn, derr := dialer.Dial("tcp", addr)
		if derr != nil {
			return derr
		}
		c, err = smtp.NewClient(conn, m.Host)
		if err == nil && m.TLSMode != "none" {
			err = c.StartTLS(tlsCfg)
		}
	}
	if err != nil {
		return err
	}
	defer c.Close()
	if m.User != "" {
		if err := c.Auth(smtp.PlainAuth("", m.User, m.Password, m.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write([]byte(msg)); err != nil {
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// deliverLink emails a link, or logs it when no mail server is configured (mesh / LAN relays).
// Returns "email" or "log".
func (s *Server) deliverLink(to, subject, intro, link string) string {
	if s.cfg.MagicLinkTo != nil {
		s.cfg.MagicLinkTo(to, link)
		return "email"
	}
	if !s.cfg.Mail.Enabled() {
		s.log.Info("link (no mail server configured)", "to", to, "link", link)
		return "log"
	}
	body := intro + "\n\n" + link + "\n\nThe link works once and expires soon. If you didn't ask for this, ignore this email.\n"
	go func() {
		if err := s.cfg.Mail.send(to, subject, body); err != nil {
			s.log.Error("mail send failed", "to", to, "err", err)
		}
	}()
	return "email"
}
