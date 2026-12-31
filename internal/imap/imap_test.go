package imap

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

// play is a server that says what is written: lines with ">" are what it waits for, all others what it answers.
func play(t *testing.T, script string) *Client {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go func() {
		r := bufio.NewReader(b)
		for l := range strings.Lines(script) {
			l = strings.TrimSuffix(l, "\n")
			if want, ok := strings.CutPrefix(l, ">"); ok {
				got, err := r.ReadString('\n')
				if got = strings.TrimRight(got, "\r\n"); err != nil || got != want {
					t.Errorf("the client said %q, not %q (%v)", got, want, err)
					b.Close()
					return
				}
				continue
			}
			_, _ = io.WriteString(b, l+"\r\n")
		}
		b.Close()
	}()
	c, err := New(context.Background(), a, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCarry(t *testing.T) {
	c := play(t, `* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN (odd] hello
>a1 LOGIN {12}
+ go on
>ada@bir.test {9}
+ 
>pa "ss\ö
* CAPABILITY IMAP4rev1
a1 OK [CAPABILITY X] in
>a2 LIST "" "*" RETURN (SPECIAL-USE)
a2 BAD what?
>a3 LIST "" "*"
* LIST (\HasNoChildren) "." INBOX
* LIST (\HasNoChildren \Sent) "." "INBOX.G&APY-nderilmi&AV8-"
* LIST () NIL {4}
a "b
a3 OK done
>a4 EXAMINE "a \"b"
* FLAGS (\Seen)
* 2 EXISTS
* OK [UIDVALIDITY 1] (fine
a4 OK [READ-ONLY]
>a5 FETCH 1:2 (UID FLAGS INTERNALDATE RFC822.SIZE BODY.PEEK[HEADER.FIELDS (MESSAGE-ID)])
* 1 FETCH (UID 7 FLAGS (\Seen $x) INTERNALDATE " 1-Feb-2024 10:00:00 +0300" RFC822.SIZE 5 BODY[HEADER.FIELDS (MESSAGE-ID)] {24}
Message-ID: 
 <1@x>

 )
* 1 FETCH (FLAGS (\Seen))
* 2 FETCH (BODY[HEADER.FIELDS (MESSAGE-ID)] "" UID 9 FLAGS () INTERNALDATE "11-Feb-2024 10:00:00 +0300" RFC822.SIZE 0)
a5 OK
>a6 UID FETCH 7 (BODY.PEEK[])
* 3 EXISTS
* 1 FETCH (UID 7 BODY[] {5}
12)45 FLAGS (\Seen))
a6 OK
>a7 UID FETCH 9 (BODY.PEEK[])
a7 OK nothing
>a8 UID FETCH 10 (BODY.PEEK[])
* 2 FETCH (BODY[] "" UID 10)
a8 OK
`)
	if err := c.Login("ada@bir.test", `pa "ss\ö`); err == nil {
		t.Log("login ok")
	} else {
		t.Fatal(err)
	}
	all, err := c.Folders()
	if err != nil || len(all) != 3 || Plain(all[1].Name) != "INBOX.Gönderilmiş" || !all[1].Has(`\sent`) || all[2].Name != `a "b` {
		t.Fatalf("%+v, %v", all, err)
	}
	if n, err := c.Open(`a "b`, false); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	l, err := c.Letters(1, 2)
	if err != nil || len(l) != 2 || l[0].ID != "<1@x>" || l[0].UID != "7" || l[0].Size != 5 || len(l[0].Flags) != 2 || l[1].ID != "" || l[1].UID != "9" {
		t.Fatalf("%+v, %v", l, err)
	}
	got := ""
	take := func(size int64, r io.Reader) error {
		b, err := io.ReadAll(r)
		got = string(b)
		return err
	}
	if err := c.Letter("7", take); err != nil || got != "12)45" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := c.Letter("9", take); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
	if err := c.Letter("10", take); err != nil || got != "" {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestPut(t *testing.T) {
	c := play(t, `* OK
>a1 APPEND "Sent" (\Seen) "11-Feb-2024 10:00:00 +0300" {7}
+ OK
>hello
>
* 1 EXISTS
a1 OK
>a2 APPEND "Sent" () {7}
a2 NO [OVERQUOTA] full
`)
	l := Letter{Flags: []string{`\Seen`}, Date: "11-Feb-2024 10:00:00 +0300"}
	if err := c.Put("Sent", l, 7, strings.NewReader("hello\r\n")); err != nil {
		t.Fatal(err)
	}
	var no *Refused
	if err := c.Put("Sent", Letter{Date: `x" {1}`}, 7, strings.NewReader("hello\r\n")); !errors.As(err, &no) || !strings.Contains(no.Said, "OVERQUOTA") {
		t.Fatal(err)
	}
	if err := c.Make("a\r\nb"); err == nil {
		t.Error("a line break in a name went through")
	}
}

// Whatever a hostile server says, it ends with an error and does not fill the memory.
func TestStrange(t *testing.T) {
	for _, s := range []string{"* LIST " + strings.Repeat("(", 100), "* LIST () \"/\" {99999999999}", "* LIST () \"/\" {-1}", "nonsense", "* 1 FETCH (UID {3", "* BYE full", "a1 NO", "* LIST () \"/\" \"" + strings.Repeat("x", 2<<20)} {
		if _, err := play(t, "* OK\n>a1 LIST \"\" \"*\" RETURN (SPECIAL-USE)\n"+s).Folders(); err == nil {
			t.Errorf("%.40q was taken", s)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"INBOX": "INBOX", "&AMc-&APY-p": "Çöp", "a &- b": "a & b", "&broken": "&broken", "&?-": "&?-", "&2D3eAA-": "😀"} {
		if got := Plain(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
