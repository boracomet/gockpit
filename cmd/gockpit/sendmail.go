package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/smtp"
	"os"
	"os/user"
	"strings"
	"time"
)

// sendmail stands in for the program of the same name inside a site. It passes the message to the mail server of this
// machine over SMTP, because the real one needs rights a site does not have.
func sendmail(args []string) error {
	from, fromHeader, site := "", false, ""
	var to []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-t":
			fromHeader = true
		case a == "-f" || a == "-r":
			if i++; i < len(args) {
				from = args[i]
			}
		case strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "-r"):
			from = a[2:]
		case strings.HasPrefix(a, "--site="): // the site that runs the program, see internal/engine/limit.go
			site = "site-" + strings.TrimPrefix(a, "--site=") + "."
		case strings.HasPrefix(a, "-"): // -i, -oi and others change nothing here
		default:
			to = append(to, a)
		}
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 50<<20))
	if err != nil {
		return err
	}
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	m, err := mail.ReadMessage(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return err
	}
	if fromHeader {
		for _, h := range []string{"To", "Cc", "Bcc"} {
			if list, err := m.Header.AddressList(h); err == nil {
				for _, a := range list {
					to = append(to, a.Address)
				}
			}
		}
	}
	host, _ := os.Hostname()
	if from == "" {
		if a, err := mail.ParseAddress(m.Header.Get("From")); err == nil {
			from = a.Address
		} else if u, err := user.Current(); err == nil {
			from = u.Username + "@" + host
		}
	}
	if len(to) == 0 {
		return errors.New("no recipient")
	}
	head, body, _ := bytes.Cut(raw, []byte("\n\n"))
	var out bytes.Buffer
	skip := false
	for l := range strings.Lines(string(head)) {
		if l[0] != ' ' && l[0] != '\t' {
			skip = strings.HasPrefix(strings.ToLower(l), "bcc:")
		}
		if !skip {
			out.WriteString(strings.TrimRight(l, "\n") + "\r\n")
		}
	}
	if m.Header.Get("From") == "" {
		fmt.Fprintf(&out, "From: <%s>\r\n", from)
	}
	if m.Header.Get("Date") == "" {
		fmt.Fprintf(&out, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	}
	out.WriteString("\r\n")
	out.Write(bytes.ReplaceAll(body, []byte("\n"), []byte("\r\n")))
	c, err := smtp.Dial("127.0.0.1:25")
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Hello(site + host); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
