package core

import (
	"net/mail"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// The engine runs as root, so it checks everything again with the same functions as the panel.

var (
	reLabel   = regexp.MustCompile(`^[a-z0-9_]([a-z0-9-]{0,61}[a-z0-9])?$`)
	reAccount = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}$`)
	reDB      = regexp.MustCompile(`^[a-z][a-z0-9_]{1,47}$`)
	reLocal   = regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,62}[a-z0-9])?$`)
	reEnv     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	reVersion = regexp.MustCompile(`^[0-9]{1,2}(\.[0-9]{1,2}){0,2}$`)
	reLogin   = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	reSSHKey  = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/=]{40,}( [A-Za-z0-9 ._@+:/=-]{0,100})?$`)
)

// Domain cleans a domain name: "HTTPS://Örnek.com/" becomes "xn--rnek-4qa.com".
func Domain(field, s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s, _, _ = strings.Cut(s, "/")
	s = strings.TrimSuffix(s, ".")
	bad := Bad(field, T("Write a domain such as example.com.", "ornek.com gibi bir alan adı yazın."))
	a, err := idna.Lookup.ToASCII(s)
	if err != nil {
		return "", bad.With(err)
	}
	labels := strings.Split(a, ".")
	if len(a) > 253 || len(labels) < 2 {
		return "", bad
	}
	for _, l := range labels {
		if !reLabel.MatchString(l) || strings.Contains(l, "_") {
			return "", bad
		}
	}
	if _, err := strconv.Atoi(labels[len(labels)-1]); err == nil {
		return "", bad // an address such as 10.0.0.1
	}
	return a, nil
}

// ServerName is a Domain that may start with "*.".
func ServerName(field, s string) (string, error) {
	rest, wild := strings.CutPrefix(strings.TrimSpace(s), "*.")
	d, err := Domain(field, rest)
	if wild && err == nil {
		d = "*." + d
	}
	return d, err
}

func ShowDomain(d string) string {
	if u, err := idna.ToUnicode(d); err == nil {
		return u
	}
	return d
}

func AccountName(s string) error {
	if !reAccount.MatchString(s) {
		return Bad("username", T("Use 3 to 16 small letters and digits, starting with a letter.", "3-16 küçük harf ve rakam kullanın, harfle başlayın."))
	}
	return nil
}

func DBName(field, s string) error {
	if !reDB.MatchString(s) {
		return Bad(field, T("Use small letters, digits and _ only.", "Yalnızca küçük harf, rakam ve _ kullanın."))
	}
	return nil
}

func MailLocal(s string) error {
	if !reLocal.MatchString(s) || strings.Contains(s, "..") {
		return Bad("name", T("Use small letters, digits, dots and dashes, such as info.", "info gibi küçük harf, rakam, nokta ve tire kullanın."))
	}
	return nil
}

func Email(field, s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 || strings.ContainsAny(s, "\"\\ \t\r\n,;:|/`$(){}<>'") {
		return "", Bad(field, T("This is not a complete e-mail address.", "Bu tam bir e-posta adresi değil."))
	}
	return s, nil
}

func EnvName(s string) error {
	if !reEnv.MatchString(s) {
		return Bad("env", Tf("%q cannot be the name of a variable.", "%q bir değişken adı olamaz.", s))
	}
	return nil
}

func VersionNumber(s string) error {
	if !reVersion.MatchString(s) {
		return Bad("version", T("Choose a version from the list.", "Listeden bir sürüm seçin."))
	}
	return nil
}

func LoginName(field, s string) error {
	if !reLogin.MatchString(s) {
		return Bad(field, T("Use letters, digits, dots and dashes.", "Harf, rakam, nokta ve tire kullanın."))
	}
	return nil
}

func SSHKey(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > 2000 || !reSSHKey.MatchString(s) {
		return "", Bad("key", T("Paste the public key, one line that starts with ssh-ed25519 or ssh-rsa.", "ssh-ed25519 ya da ssh-rsa ile başlayan tek satırlık açık anahtarı yapıştırın."))
	}
	return s, nil
}

// Rel cleans a path below a folder. The result never starts with "/" or "..", "." is the folder itself.
func Rel(field, s string) (string, error) {
	if strings.ContainsAny(s, "\x00\n\r") || len(s) > 1000 {
		return "", Bad(field, T("This path has characters that cannot be used.", "Bu yolda kullanılamayan karakterler var."))
	}
	p := path.Clean("/" + strings.ReplaceAll(s, "\\", "/"))
	if p == "/" {
		return ".", nil
	}
	return p[1:], nil
}

// PlainPath is a Rel that is safe inside the settings files of other programs.
func PlainPath(field, s string) (string, error) {
	p, err := Rel(field, s)
	if err == nil && !regexp.MustCompile(`^[A-Za-z0-9._/-]+$`).MatchString(p) {
		err = Bad(field, T("Use letters, digits, dots, dashes and / in this path.", "Bu yolda harf, rakam, nokta, tire ve / kullanın."))
	}
	return p, err
}

// Line refuses control characters, which could start a new line in a settings file.
func Line(field, s string, most int) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > most || strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 }) {
		return "", Bad(field, T("This text is too long or has characters that cannot be used.", "Bu metin çok uzun ya da kullanılamayan karakterler içeriyor."))
	}
	return s, nil
}

// Target checks where a proxy or a redirect leads.
func Target(field, s string) (string, error) {
	s, err := Line(field, s, 1000)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.ContainsAny(s, " \"'`;{}$\\<>") {
		return "", Bad(field, T("Write a full address such as http://127.0.0.1:3000.", "http://127.0.0.1:3000 gibi tam bir adres yazın."))
	}
	return s, nil
}

// Net checks an address or a network and returns it in its short form.
func Net(field, s string) (string, error) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return a.Unmap().String(), nil
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked().String(), nil
	}
	return "", Bad(field, T("Write an IP address such as 203.0.113.7 or a network such as 203.0.113.0/24.", "203.0.113.7 gibi bir IP adresi ya da 203.0.113.0/24 gibi bir ağ yazın."))
}

// Lines splits a text area into its lines without the empty ones.
func Lines(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

var private = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("fec0::/10")}

// Public tells whether an address belongs to the internet, and not to a server itself or to the network around it.
func Public(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range private {
		if n.Contains(a) {
			return false
		}
	}
	return true
}
