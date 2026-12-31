package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseBoxes(t *testing.T) {
	show := func(s string) string {
		all, err := ParseBoxes(s, "kahve.example")
		if err != nil {
			return AsError(err).Msg.EN
		}
		var out []string
		for _, b := range all {
			out = append(out, fmt.Sprintf("%s/%s/%d", b.Name, b.Password, b.Quota))
		}
		return strings.Join(out, " ")
	}
	for in, want := range map[string]string{
		"info@kahve.example,Parola-1,2048\nsatis,Parola-2\n\nali":       "info/Parola-1/2048 satis/Parola-2/0 ali//0",
		"\ufeffKota;E-posta;Şifre\r\n500 MB;Info@Kahve.example;a,b\r\n": "info/a,b/500",
		"adres\tparola\ninfo\tp q":                                      "info/p q/0",
		"\"info\",\"pa\"\"ss,1\"":                                       "info/pa\"ss,1/0",
		"info@else.example,x":                                           "Line 1: info@else.example is not an address of kahve.example.",
		"info,x\ninfo,y":                                                "Line 2: info is there twice.",
		"info,x,much":                                                   "Line 1: The size is a number of MB.",
		"a/../b,x":                                                      "Line 1: Use small letters, digits, dots and dashes, such as info.",
		"":                                                              "Write one mailbox on each line.",
	} {
		if got := show(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := show(strings.Repeat("x", 3) + strings.Repeat("\na,b", 2)); !strings.Contains(got, "twice") {
		t.Error(got)
	}
}

func TestMailWays(t *testing.T) {
	for _, w := range []MailWays{{Where: "moon"}, {Copy: "x"}, {Where: MailSpare, Main: "a b"}, {Out: MailOut{Host: "mail.example", User: "a"}}, {Out: MailOut{Host: "192.0.2.1", User: "a", Password: "b"}}, {Out: MailOut{Host: "mail.example", User: "a:b", Password: "b"}}, {Out: MailOut{Host: "mail.example", User: "a", Password: "b\nc"}}, {Out: MailOut{Host: "mail.example", Port: 70000}}, {Out: MailOut{Host: "[mail.example]:25 x"}}} {
		if err := w.Check("a.example"); err == nil {
			t.Errorf("%+v was taken", w)
		}
	}
	w := MailWays{Main: "x.example", Copy: " Arsiv@Kahve.example ", Out: MailOut{Host: " Mail.Example ", User: "a", Password: "b", Straight: true}}
	if err := w.Check("a.example"); err != nil || w.Main != "" || w.Copy != "arsiv@kahve.example" || w.Out != (MailOut{Host: "mail.example", Port: 587, User: "a", Password: "b"}) {
		t.Errorf("%+v, %v", w, err)
	}
}
