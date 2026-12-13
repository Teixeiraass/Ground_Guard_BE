package mailer

import (
	"context"
	"crypto/tls"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/Teixeiraass/ground_guard_be/util"
)

// Mailer sends transactional emails (verification, password reset) over SMTP.
// When no SMTP host is configured, Send logs the email instead of sending it,
// so local/dev environments keep working without real credentials.
// smtpTimeout bounds one whole delivery attempt.
const smtpTimeout = 30 * time.Second

type Mailer struct {
	host     string
	port     string
	username string
	password string
	from     string
}

func NewMailer(config util.Config) *Mailer {
	return &Mailer{
		host:     config.SMTPHost,
		port:     config.SMTPPort,
		username: config.SMTPUsername,
		password: config.SMTPPassword,
		from:     config.SMTPFrom,
	}
}

func (m *Mailer) SendVerificationEmail(to, link string) error {
	body, err := renderEmail(withLink(verificationEmailData, link))
	if err != nil {
		return err
	}
	return m.send(to, "Confirme seu email - Ground Guard", body)
}

// SendAccountExistsEmail tells the owner of an address that someone tried to
// register with it. It is the only place that fact is ever disclosed.
func (m *Mailer) SendAccountExistsEmail(to string) error {
	body, err := renderEmail(accountExistsEmailData)
	if err != nil {
		return err
	}
	return m.send(to, "Você já tem uma conta - Ground Guard", body)
}

func (m *Mailer) SendPasswordResetEmail(to, link string) error {
	body, err := renderEmail(withLink(passwordResetEmailData, link))
	if err != nil {
		return err
	}
	return m.send(to, "Redefinir senha - Ground Guard", body)
}

// withLink copies the static copy for an email and adds the action link, so
// the shared maps are never mutated across concurrent sends.
func withLink(base map[string]string, link string) map[string]string {
	data := make(map[string]string, len(base)+1)
	for k, v := range base {
		data[k] = v
	}
	data["Link"] = link
	return data
}

// renderEmail fills the one shared layout with an email's copy.
func renderEmail(data map[string]string) (string, error) {
	tmpl, err := template.New("email").Parse(emailTemplate)
	if err != nil {
		return "", err
	}

	var body strings.Builder
	if err := tmpl.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}

func (m *Mailer) send(to, subject, htmlBody string) error {
	if m.host == "" {
		log.Printf("[mailer] SMTP não configurado, email não enviado. to=%s subject=%s", to, subject)
		return nil
	}

	msg := buildMimeMessage(m.from, to, subject, htmlBody)
	addr := net.JoinHostPort(m.host, m.port)
	auth := smtp.PlainAuth("", m.username, m.password, m.host)

	if m.port == "465" {
		return sendMailImplicitTLS(addr, m.host, auth, m.from, to, msg)
	}

	return smtp.SendMail(addr, auth, m.from, []string{to}, []byte(msg))
}

// sendMailImplicitTLS supports SMTP providers that require TLS from the first
// byte (port 465), which net/smtp.SendMail (STARTTLS-only) can't dial directly.
func sendMailImplicitTLS(addr, serverName string, auth smtp.Auth, from, to, msg string) error {
	// Bounded: a mail server that accepts the connection and then stalls
	// must not hold a goroutine forever.
	ctx, cancel := context.WithTimeout(context.Background(), smtpTimeout)
	defer cancel()

	dialer := &tls.Dialer{Config: &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}

	client, err := smtp.NewClient(conn, serverName)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Auth(auth); err != nil {
		return err
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}

	return client.Quit()
}

func buildMimeMessage(from, to, subject, htmlBody string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "From: %s\r\n", from)
	fmt.Fprintf(&sb, "To: %s\r\n", to)
	fmt.Fprintf(&sb, "Subject: %s\r\n", subject)
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	sb.WriteString("\r\n")
	sb.WriteString(htmlBody)
	return sb.String()
}
