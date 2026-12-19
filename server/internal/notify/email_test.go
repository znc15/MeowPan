package notify

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Loopback SMTP with a test-only trust root; the client must actually negotiate TLS.
func (f *fixture) smtpInbox() <-chan string {
	t := f.t
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	f.mail.roots = x509.NewCertPool()
	f.mail.roots.AddCert(cert.Certificate())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{Certificates: cert.TLS.Certificates}
	c := db.RegistrationConfig{RegistrationPolicy: db.RegistrationPolicy{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "sender@example.test"}}
	raw, _ := json.Marshal(c)
	f.exec("INSERT INTO system_settings(key,value_json,updated_at,updated_by) VALUES(?,?,?,?)", db.RegistrationKey, string(raw), domain.NowUTC(), "alice")
	messages := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			if e = receiveMail(conn, config, messages); e != nil {
				t.Error(e)
			}
			conn.Close()
		}
	}()
	t.Cleanup(func() { ln.Close(); <-done })
	return messages
}

func receiveMail(c net.Conn, config *tls.Config, inbox chan<- string) error {
	tp := textproto.NewConn(c)
	if err := tp.PrintfLine("220 localhost"); err != nil {
		return err
	}
	secure := false
	for {
		line, e := tp.ReadLine()
		if e != nil {
			return e
		}
		switch {
		case strings.HasPrefix(line, "EHLO "):
			tp.PrintfLine("250-localhost\r\n250 STARTTLS")
		case line == "STARTTLS" && !secure:
			tp.PrintfLine("220 Ready")
			tp = textproto.NewConn(tls.Server(c, config))
			secure = true
		case !secure:
			return fmt.Errorf("missing STARTTLS")
		case line == "MAIL FROM:<sender@example.test>", line == "RCPT TO:<alice@example.test>":
			tp.PrintfLine("250 OK")
		case line == "DATA":
			tp.PrintfLine("354 Continue")
			raw, e := tp.ReadDotBytes()
			if e != nil {
				return e
			}
			m, e := mail.ReadMessage(bufio.NewReader(strings.NewReader(string(raw))))
			if e != nil {
				return e
			}
			body, e := io.ReadAll(base64.NewDecoder(base64.StdEncoding, m.Body))
			if e != nil {
				return e
			}
			if m.Header.Get("Message-ID") == "" {
				return fmt.Errorf("missing message ID")
			}
			inbox <- string(body)
			tp.PrintfLine("250 accepted")
		case line == "QUIT":
			return tp.PrintfLine("221 bye")
		default:
			return fmt.Errorf("unexpected SMTP command")
		}
	}
}

func TestVerifiedEmailSubscription(t *testing.T) {
	f := setup(t)
	f.call(f.alice, "POST", "/email/code", "", 503)
	mailbox := f.smtpInbox()
	f.call(f.alice, "POST", "/email/code", "", 204)
	f.call(f.alice, "POST", "/email/code", "", 429)
	code := regexp.MustCompile("[0-9]{6}").FindString(<-mailbox)
	if code == "" {
		t.Fatal("no verification code")
	}
	body := `{"code":"` + code + `"}`
	f.call(f.bob, "PUT", "/email", body, 400)
	f.call(f.alice, "PUT", "/email", `{"code":"bad"}`, 400)
	f.call(f.alice, "PUT", "/email", body, 204)
	f.call(f.alice, "PUT", "/email", body, 400)
	if !strings.Contains(f.call(f.alice, "GET", "/subscriptions", "", 200), `"email_subscribed":true`) {
		t.Fatal("subscription not saved")
	}
	f.upload("invoice")
	f.dispatchOne()
	if msg := <-mailbox; !strings.Contains(msg, "invoice.txt") || !strings.Contains(msg, "文件上传完成") {
		t.Fatal("missing upload detail")
	}
	f.upload("unsent")
	f.call(f.alice, "DELETE", "/email", "", 204)
	f.upload("after-opt-out")
	f.assertCount("notify_deliveries", 0)
	f.assertCount("notify_events", 3)
}
