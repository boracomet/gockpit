// Package dns knows the records of a domain: which kinds there are, how they are written for a name server, how a zone
// file is read, and how other name servers are asked.
package dns

import (
	"encoding/hex"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"

	"github.com/boracomet/gockpit/internal/core"
)

// A Kind is one kind of record, with the words and the fields of its form.
type Kind struct {
	Name    string    `json:"name"`
	Title   core.Text `json:"title"`
	About   core.Text `json:"about"`
	Example string    `json:"example"` // a whole value, as one line
	Parts   []Part    `json:"parts"`
	Prio    bool      `json:"prio,omitempty"`
	Rare    bool      `json:"rare,omitempty"`
}

// A Part is one field. Kinds with several of them keep them in one value, with spaces between.
type Part struct {
	Key     string    `json:"key"`
	Label   core.Text `json:"label"`
	Hint    core.Text `json:"hint"`
	Place   string    `json:"place,omitempty"`
	Start   string    `json:"start,omitempty"`
	Number  bool      `json:"number,omitempty"`
	Long    bool      `json:"long,omitempty"`
	Options []Option  `json:"options,omitempty"`
}

type Option struct {
	Value string    `json:"value"`
	Title core.Text `json:"title"`
}

func one(label, hint core.Text, place string) []Part {
	return []Part{{Key: "value", Label: label, Hint: hint, Place: place}}
}

// Kinds are all kinds the panel knows, the usual ones first.
var Kinds = []Kind{
	{Name: "A", Title: core.T("Address (IPv4)", "Adres (IPv4)"), About: core.T("Leads the name to a server.", "Adı bir sunucuya götürür."), Example: "203.0.113.7",
		Parts: one(core.T("IP address of the server", "Sunucunun IP adresi"), core.Text{}, "203.0.113.7")},
	{Name: "AAAA", Title: core.T("Address (IPv6)", "Adres (IPv6)"), About: core.T("The same for the newer, longer addresses.", "Aynısı, yeni ve uzun adresler için."), Example: "2001:db8::7",
		Parts: one(core.T("IPv6 address of the server", "Sunucunun IPv6 adresi"), core.Text{}, "2001:db8::7")},
	{Name: "CNAME", Title: core.T("Another name", "Başka bir ad"), About: core.T("The name goes wherever the other name goes. Nothing else can stand beside it, and it is not possible for the domain itself.", "Ad, diğer ad nereye gidiyorsa oraya gider. Yanında başka kayıt olamaz ve alan adının kendisi için kullanılamaz."), Example: "shop.example.net",
		Parts: one(core.T("The other name", "Diğer ad"), core.Text{}, "shop.example.net")},
	{Name: "ALIAS", Title: core.T("Another name, also for the domain itself", "Başka bir ad, alan adının kendisi için de"), About: core.T("This server looks up the addresses of the other name every few minutes and answers with them.", "Bu sunucu diğer adın adreslerine birkaç dakikada bir bakar ve onlarla yanıt verir."), Example: "shop.example.net",
		Parts: one(core.T("The other name", "Diğer ad"), core.Text{}, "shop.example.net")},
	{Name: "MX", Title: core.T("Mail server", "E-posta sunucusu"), About: core.T("Says where mail for this name goes.", "Bu ada gelen e-postanın nereye gideceğini söyler."), Example: "mail.example.com", Prio: true,
		Parts: one(core.T("Name of the mail server", "E-posta sunucusunun adı"), core.T("A name, not an IP address.", "IP adresi değil, bir ad."), "mail.example.com")},
	{Name: "TXT", Title: core.T("Text", "Metin"), About: core.T("Proofs for other services, and rules for mail such as SPF, DKIM and DMARC. Long texts are fine.", "Başka hizmetler için doğrulamalar ve SPF, DKIM, DMARC gibi e-posta kuralları. Uzun metinler olur."), Example: "v=spf1 mx ~all",
		Parts: []Part{{Key: "value", Label: core.T("Text", "Metin"), Place: "v=spf1 mx ~all", Long: true}}},
	{Name: "SRV", Title: core.T("Place of a service", "Bir hizmetin yeri"), About: core.T("Tells programs such as phones and chats which server and port to use. The name begins with the service, for instance _sip._tcp.", "Telefon ve sohbet gibi programlara hangi sunucuyu ve portu kullanacaklarını söyler. Ad hizmetle başlar, örneğin _sip._tcp."), Example: "5 5060 sip.example.com", Prio: true, Parts: []Part{
		{Key: "target", Label: core.T("Server", "Sunucu"), Place: "sip.example.com"},
		{Key: "port", Label: core.T("Port", "Port"), Place: "5060", Number: true},
		{Key: "weight", Label: core.T("Weight", "Ağırlık"), Hint: core.T("With the same priority, a larger number gets more visitors.", "Aynı öncelikte büyük sayı daha çok ziyaretçi alır."), Start: "0", Number: true}}},
	{Name: "CAA", Title: core.T("Who may issue certificates", "Kim sertifika verebilir"), About: core.T("Only the companies named here may make certificates for this domain. This panel uses letsencrypt.org.", "Bu alan adı için yalnızca burada yazan şirketler sertifika verebilir. Bu panel letsencrypt.org kullanır."), Example: `0 issue "letsencrypt.org"`, Parts: []Part{
		{Key: "tag", Label: core.T("What for", "Ne için"), Options: []Option{{"issue", core.T("May issue certificates", "Sertifika verebilir")}, {"issuewild", core.T("May issue certificates for all subdomains (*)", "Bütün alt alan adları için (*) sertifika verebilir")}, {"iodef", core.T("Address for reports about abuse", "Kötüye kullanım bildirimleri için adres")}}},
		{Key: "authority", Label: core.T("Company or address", "Şirket ya da adres"), Hint: core.T("A single ; means nobody.", "Tek başına ; hiç kimse demektir."), Place: "letsencrypt.org", Start: "letsencrypt.org"}}},
	{Name: "NS", Title: core.T("Name server", "Ad sunucusu"), About: core.T("Says who answers for this name. With a subdomain as the name, somebody else looks after that part.", "Bu ad için kimin yanıt vereceğini söyler. Ad bir alt alan adıysa o bölüme başkası bakar."), Example: "ns1.example.net",
		Parts: one(core.T("Name of the name server", "Ad sunucusunun adı"), core.Text{}, "ns1.example.net")},
	{Name: "PTR", Title: core.T("Name of an address", "Bir adresin adı"), About: core.T("The way back from an IP address to a name. It only counts in the zone of the address, for instance 113.0.203.in-addr.arpa. Usually the company your server comes from sets it.", "IP adresinden ada geri giden yol. Yalnızca adresin kendi bölgesinde geçerlidir, örneğin 113.0.203.in-addr.arpa. Çoğu zaman sunucuyu aldığınız şirket ayarlar."), Example: "server.example.com", Rare: true,
		Parts: one(core.T("The name", "Ad"), core.Text{}, "server.example.com")},
	{Name: "TLSA", Title: core.T("Fingerprint of a certificate", "Bir sertifikanın parmak izi"), About: core.T("Other mail servers can check with it that they talk to the right one (DANE). It only counts with DNSSEC, and has to change with the key. The name begins with the port, for instance _25._tcp.mail.", "Başka e-posta sunucuları doğru sunucuyla konuştuklarını bununla denetler (DANE). Yalnızca DNSSEC ile geçerlidir ve anahtarla birlikte değişmesi gerekir. Ad portla başlar, örneğin _25._tcp.mail."), Example: "3 1 1 " + strings.Repeat("ab", 32), Rare: true, Parts: []Part{
		{Key: "usage", Label: core.T("What it belongs to", "Neye ait"), Options: []Option{{"3", core.T("The certificate of this server", "Bu sunucunun sertifikası")}, {"2", core.T("The company that issued it", "Sertifikayı veren şirket")}, {"1", core.T("This certificate, and browsers trust it too", "Bu sertifika, tarayıcılar da güvenir")}, {"0", core.T("The company, and browsers trust it too", "Şirket, tarayıcılar da güvenir")}}},
		{Key: "selector", Label: core.T("Taken from", "Neyden alındı"), Options: []Option{{"1", core.T("The public key", "Açık anahtar")}, {"0", core.T("The whole certificate", "Sertifikanın tamamı")}}},
		{Key: "matching", Label: core.T("How it was made", "Nasıl oluşturuldu"), Options: []Option{{"1", core.T("SHA-256", "SHA-256")}, {"2", core.T("SHA-512", "SHA-512")}, {"0", core.T("Not shortened", "Kısaltılmamış")}}},
		{Key: "data", Label: core.T("Fingerprint", "Parmak izi"), Place: "0c72ac70b745ac19998811b1…", Long: true}}},
	{Name: "SSHFP", Title: core.T("Fingerprint of an SSH server", "Bir SSH sunucusunun parmak izi"), About: core.T("SSH programs can check with it that they reached the right server. On the server, ssh-keygen -r NAME shows the values.", "SSH programları doğru sunucuya ulaştıklarını bununla denetler. Sunucuda ssh-keygen -r AD bu değerleri gösterir."), Example: "4 2 " + strings.Repeat("ab", 32), Rare: true, Parts: []Part{
		{Key: "algorithm", Label: core.T("Kind of key", "Anahtar türü"), Options: []Option{{"4", core.T("Ed25519", "Ed25519")}, {"3", core.T("ECDSA", "ECDSA")}, {"1", core.T("RSA", "RSA")}, {"6", core.T("Ed448", "Ed448")}, {"2", core.T("DSA", "DSA")}}},
		{Key: "how", Label: core.T("How it was made", "Nasıl oluşturuldu"), Options: []Option{{"2", core.T("SHA-256", "SHA-256")}, {"1", core.T("SHA-1", "SHA-1")}}},
		{Key: "data", Label: core.T("Fingerprint", "Parmak izi"), Long: true}}},
	{Name: "DS", Title: core.T("Signed subdomain", "İmzalı alt alan adı"), About: core.T("For a subdomain that somebody else looks after with DNSSEC. They tell you the values.", "Başkasının DNSSEC ile baktığı bir alt alan adı için. Değerleri onlar verir."), Example: "31337 13 2 " + strings.Repeat("ab", 32), Rare: true, Parts: []Part{
		{Key: "tag", Label: core.T("Number of the key", "Anahtar numarası"), Number: true},
		{Key: "algorithm", Label: core.T("Algorithm", "Algoritma"), Start: "13", Number: true},
		{Key: "how", Label: core.T("How it was made", "Nasıl oluşturuldu"), Options: []Option{{"2", core.T("SHA-256", "SHA-256")}, {"4", core.T("SHA-384", "SHA-384")}, {"1", core.T("SHA-1", "SHA-1")}}},
		{Key: "data", Label: core.T("Fingerprint", "Parmak izi"), Long: true}}},
}

// ByName returns a kind, nil when there is none of this name.
func ByName(name string) *Kind {
	if i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Name == name }); i >= 0 {
		return &Kinds[i]
	}
	return nil
}

// Join makes the value of a record from the fields of its form.
func Join(kind string, part func(key string) string) string {
	get := func(k string) string { return strings.TrimSpace(part(k)) }
	switch kind {
	case "SRV":
		return orZero(get("weight")) + " " + get("port") + " " + get("target")
	case "CAA":
		flag := "0 "
		if get("flag") == "128" { // whoever does not know the tag may not issue at all
			flag = "128 "
		}
		return flag + get("tag") + ` "` + strings.Trim(get("authority"), `"`) + `"`
	case "TLSA":
		return get("usage") + " " + get("selector") + " " + get("matching") + " " + get("data")
	case "SSHFP":
		return get("algorithm") + " " + get("how") + " " + get("data")
	case "DS":
		return get("tag") + " " + get("algorithm") + " " + get("how") + " " + get("data")
	}
	return get("value")
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// Split is the way back: the fields of the form for a record that is there.
func Split(r core.Record) map[string]string {
	f := strings.Fields(r.Value)
	at := func(i int) string {
		if i < len(f) {
			return f[i]
		}
		return ""
	}
	switch r.Type {
	case "SRV":
		return map[string]string{"weight": at(0), "port": at(1), "target": at(2)}
	case "CAA":
		_, rest, _ := strings.Cut(r.Value, " ")
		_, rest, _ = strings.Cut(rest, " ")
		return map[string]string{"flag": at(0), "tag": at(1), "authority": strings.Trim(rest, `"`)}
	case "TLSA":
		return map[string]string{"usage": at(0), "selector": at(1), "matching": at(2), "data": at(3)}
	case "SSHFP":
		return map[string]string{"algorithm": at(0), "how": at(1), "data": at(2)}
	case "DS":
		return map[string]string{"tag": at(0), "algorithm": at(1), "how": at(2), "data": at(3)}
	}
	return map[string]string{"value": r.Value}
}

var (
	reRecord = regexp.MustCompile(`^(@|\*|(\*\.)?[a-z0-9_]([a-z0-9_.-]{0,250}[a-z0-9_])?)$`)
	reHost   = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]{0,250}[a-z0-9])?\.?$`)
	reSRV    = regexp.MustCompile(`^[0-9]{1,5} [0-9]{1,5} ([a-z0-9_.-]{1,250}|\.)$`)
	reCAA    = regexp.MustCompile(`^(0|128) (issue|issuewild|iodef) "[A-Za-z0-9 .:;=@/_?&%+-]{0,200}"$`)
	reHex    = regexp.MustCompile(`^([0-9]{1,5} ){2,3}[0-9a-f]{2,1000}$`)
	reLabel  = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
)

func dot(s string) string { return strings.TrimSuffix(s, ".") + "." }

// Line writes a record the way BIND reads it. It is strict, because whatever it lets through goes into the
// configuration of a name server. What people type goes through Clean first.
func Line(r core.Record) (string, error) {
	name := strings.ToLower(strings.TrimSpace(r.Name))
	if name == "" {
		name = "@"
	}
	bad := core.Bad("value", core.Tf("The value of the %s record %s is not right.", "%[2]s adlı %[1]s kaydının değeri doğru değil.", r.Type, name))
	if !reRecord.MatchString(name) || strings.Contains(name, "..") {
		return "", core.Bad("name", core.Tf("%q cannot be the name of a record.", "%q bir kayıt adı olamaz.", r.Name))
	}
	if ByName(r.Type) == nil {
		return "", core.Bad("type", core.T("This kind of record is not supported.", "Bu kayıt türü desteklenmiyor."))
	}
	ttl := r.TTL
	if ttl == 0 {
		ttl = 3600
	}
	ttl = min(max(ttl, 60), 604800)
	v := strings.TrimSpace(r.Value)
	switch r.Type {
	case "A", "AAAA":
		ip, err := core.Net("value", v)
		if err != nil || strings.Contains(ip, "/") || (r.Type == "A") == strings.Contains(ip, ":") {
			return "", bad
		}
		v = ip
	case "CNAME", "NS", "PTR", "ALIAS":
		if v = strings.ToLower(v); v != "@" {
			if !reHost.MatchString(v) || strings.Contains(v, "..") {
				return "", bad
			}
			v = dot(v)
		}
	case "MX":
		if v = strings.ToLower(v); v != "." && (!reHost.MatchString(v) || strings.Contains(v, "..")) {
			return "", bad
		}
		v = strconv.Itoa(min(max(r.Prio, 0), 65535)) + " " + dot(v)
	case "SRV":
		if v = strings.ToLower(v); !reSRV.MatchString(v) || strings.Contains(v, "..") || strings.Contains(v, " .") && !strings.HasSuffix(v, " .") {
			return "", bad
		}
		v = strconv.Itoa(min(max(r.Prio, 0), 65535)) + " " + dot(v)
	case "CAA":
		if !reCAA.MatchString(v) {
			return "", bad
		}
	case "TLSA", "SSHFP", "DS":
		if v = strings.ToLower(v); !reHex.MatchString(v) {
			return "", bad
		}
	case "TXT":
		v = strings.Trim(v, `"`)
		if v == "" || len(v) > 4000 || strings.ContainsFunc(v, func(c rune) bool { return c < 32 || c == 127 || c == 0xfffd }) {
			return "", bad
		}
		var parts []string
		for len(v) > 0 {
			n := min(len(v), 250)
			parts = append(parts, `"`+quoted(v[:n])+`"`)
			v = v[n:]
		}
		v = strings.Join(parts, " ")
	}
	return fmt.Sprintf("%s %d IN %s %s", name, ttl, r.Type, v), nil
}

// quoted writes a piece of a text. Letters outside of ASCII are written as the numbers of their bytes.
func quoted(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c > 126:
			fmt.Fprintf(&b, `\%03d`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ascii turns letters such as ç into the form a name server knows, label by label, because * and _ have to stay.
func ascii(s string) string {
	if !strings.ContainsFunc(s, func(c rune) bool { return c > 126 }) {
		return s
	}
	all := strings.Split(s, ".")
	for i, l := range all {
		if a, err := idna.Lookup.ToASCII(l); err == nil {
			all[i] = a
		}
	}
	return strings.Join(all, ".")
}

// fits tells whether a whole name is short enough and made of proper parts.
func fits(name string) bool {
	if len(name) > 253 {
		return false
	}
	for i, l := range strings.Split(name, ".") {
		if !reLabel.MatchString(l) && (i != 0 || l != "*") {
			return false
		}
	}
	return true
}

// Clean takes a record as people write it and returns it as it is kept: names short, values whole. What it says when
// something is wrong tells what to do instead.
func Clean(zone string, r core.Record) (core.Record, error) {
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	k := ByName(r.Type)
	if k == nil {
		return r, core.Bad("type", core.T("This kind of record is not supported.", "Bu kayıt türü desteklenmiyor."))
	}
	if r.TTL != 0 {
		r.TTL = min(max(r.TTL, 60), 604800)
	}
	if err := cleanName(zone, &r); err != nil {
		return r, err
	}
	if err := cleanValue(zone, &r); err != nil {
		return r, err
	}
	if !k.Prio {
		r.Prio = 0
	}
	r.Prio = min(max(r.Prio, 0), 65535)
	_, err := Line(r)
	return r, err
}

func reverse(zone string) bool {
	return strings.HasSuffix("."+zone, ".in-addr.arpa") || strings.HasSuffix("."+zone, ".ip6.arpa")
}

// Reverse is the name of an address in the tree of addresses: 203.0.113.7 is 7.113.0.203.in-addr.arpa.
func Reverse(a netip.Addr) string {
	var b strings.Builder
	if a = a.Unmap(); a.Is4() {
		for _, x := range slices.Backward(a.AsSlice()) {
			b.WriteString(strconv.Itoa(int(x)) + ".")
		}
		return b.String() + "in-addr.arpa"
	}
	for _, x := range slices.Backward(a.AsSlice()) {
		fmt.Fprintf(&b, "%x.%x.", x&15, x>>4)
	}
	return b.String() + "ip6.arpa"
}

func cleanName(zone string, r *core.Record) error {
	n := strings.ToLower(ascii(strings.TrimSpace(r.Name)))
	if a, err := netip.ParseAddr(n); err == nil && reverse(zone) { // people know the address, not its name
		n = Reverse(a)
		if n != zone && !strings.HasSuffix(n, "."+zone) {
			return core.Bad("name", core.T("This address does not belong to this zone.", "Bu adres bu bölgeye ait değil."))
		}
	}
	n = strings.TrimSuffix(n, ".")
	switch {
	case n == "" || n == "@" || n == zone:
		n = "@"
	default:
		n = strings.TrimSuffix(n, "."+zone)
	}
	if n != "@" && !fits(n+"."+zone) || !reRecord.MatchString(n) {
		return core.Bad("name", core.Tf("%q cannot be the name of a record. Write only the part before the domain, such as www, or @ for the domain itself.", "%q bir kayıt adı olamaz. Yalnızca alan adından önceki bölümü yazın, www gibi, ya da alan adının kendisi için @.", r.Name))
	}
	switch r.Type {
	case "SRV":
		if !strings.HasPrefix(n, "_") {
			return core.Bad("name", core.T("The name begins with the service and how it is reached, for instance _sip._tcp.", "Ad, hizmetle ve nasıl ulaşıldığıyla başlar, örneğin _sip._tcp."))
		}
	case "TLSA":
		if !regexp.MustCompile(`^(_[0-9]{1,5}|\*)\._(tcp|udp|sctp)(\.|$)`).MatchString(n) {
			return core.Bad("name", core.T("The name begins with the port, for instance _443._tcp or _25._tcp.mail.", "Ad portla başlar, örneğin _443._tcp ya da _25._tcp.mail."))
		}
	case "DS":
		if n == "@" {
			return core.Bad("name", core.T("This one is for subdomains. The values for the domain itself go to the place where you bought it.", "Bu tür alt alan adları içindir. Alan adının kendi değerleri, onu aldığınız yere girilir."))
		}
	case "CNAME":
		if n == "@" {
			return core.Bad("type", core.T("The domain itself cannot have a CNAME. Choose ALIAS, it does the same here.", "Alan adının kendisine CNAME verilemez. ALIAS seçin, burada aynı işi yapar."))
		}
	}
	r.Name = n
	return nil
}

// host reads the name of another computer. A name without a dot belongs to the domain: mail is mail.example.com.
func host(zone, v string) (string, error) {
	v = strings.ToLower(ascii(strings.TrimSpace(v)))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://")
	v = strings.TrimSuffix(v, "/")
	if _, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil {
		return "", core.Bad("value", core.T("A name has to stand here, not an IP address. Make an A record for the address and enter its name here.", "Buraya IP adresi değil, bir ad yazılır. Adres için bir A kaydı ekleyin ve onun adını buraya yazın."))
	}
	switch {
	case v == "@":
		v = zone
	case v != "" && v != "." && !strings.Contains(v, "."):
		v += "." + zone
	}
	short := strings.TrimSuffix(v, ".")
	if !fits(short) || strings.HasPrefix(short, "*") {
		return "", core.Bad("value", core.T("Write a name such as server.example.com.", "sunucu.ornek.com gibi bir ad yazın."))
	}
	if strings.Contains(short, ".") {
		v = short
	}
	return v, nil
}

func number(s string, most int) (string, bool) {
	n, err := strconv.Atoi(s)
	return strconv.Itoa(n), err == nil && n >= 0 && n <= most
}

func cleanValue(zone string, r *core.Record) (err error) {
	v := strings.TrimSpace(r.Value)
	if v == "" {
		return core.Bad("value", core.T("The value is missing.", "Değer eksik."))
	}
	f := strings.Fields(v)
	switch r.Type {
	case "A", "AAAA":
		a, err := netip.ParseAddr(v)
		if err != nil || a.Zone() != "" {
			return core.Bad("value", core.T("Write an IP address such as 203.0.113.7. For the name of another server, choose CNAME.", "203.0.113.7 gibi bir IP adresi yazın. Başka bir sunucunun adı için CNAME seçin."))
		}
		if a = a.Unmap(); a.Is4() != (r.Type == "A") {
			if a.Is4() {
				return core.Bad("type", core.T("This is an IPv4 address. Choose A for it.", "Bu bir IPv4 adresi. Bunun için A seçin."))
			}
			return core.Bad("type", core.T("This is an IPv6 address. Choose AAAA for it.", "Bu bir IPv6 adresi. Bunun için AAAA seçin."))
		}
		r.Value = a.String()
	case "CNAME", "ALIAS", "NS", "PTR":
		if r.Value, err = host(zone, v); err != nil {
			return err
		}
		if self := strings.TrimSuffix(r.Name+"."+zone, "."); r.Type != "NS" && (r.Value == strings.TrimPrefix(self, "@.")) {
			return core.Bad("value", core.T("The name leads to itself.", "Ad kendisine gidiyor."))
		}
	case "MX":
		if len(f) == 2 { // as it stands in a zone file
			if n, ok := number(f[0], 65535); ok {
				r.Prio, _ = strconv.Atoi(n)
				v = f[1]
			}
		}
		if v == "." {
			r.Value, r.Prio = ".", 0 // no mail here, RFC 7505
			return nil
		}
		r.Value, err = host(zone, v)
		return err
	case "SRV":
		if len(f) == 4 {
			if n, ok := number(f[0], 65535); ok {
				r.Prio, _ = strconv.Atoi(n)
				f = f[1:]
			}
		}
		if len(f) != 3 {
			return core.Bad("value", core.T("Weight, port and server belong here, for instance 5 5060 sip.example.com.", "Buraya ağırlık, port ve sunucu yazılır, örneğin 5 5060 sip.ornek.com."))
		}
		w, ok := number(f[0], 65535)
		if !ok {
			return core.Bad("weight", core.T("The weight is a number from 0 to 65535.", "Ağırlık 0 ile 65535 arasında bir sayıdır."))
		}
		port, ok := number(f[1], 65535)
		if !ok {
			return core.Bad("port", core.T("The port is a number from 0 to 65535.", "Port 0 ile 65535 arasında bir sayıdır."))
		}
		to := "."
		if f[2] != "." {
			if to, err = host(zone, f[2]); err != nil {
				return core.Bad("target", core.AsError(err).Msg)
			}
		}
		r.Value = w + " " + port + " " + to
	case "CAA":
		if len(f) < 2 {
			return core.Bad("value", core.T(`Write it like this: 0 issue "letsencrypt.org"`, `Şöyle yazın: 0 issue "letsencrypt.org"`))
		}
		_, rest, _ := strings.Cut(v, f[1])
		r.Value = f[0] + " " + strings.ToLower(f[1]) + ` "` + strings.Trim(strings.TrimSpace(rest), `"`) + `"`
		if !reCAA.MatchString(r.Value) {
			return core.Bad("authority", core.T(`Name a company that issues certificates, such as letsencrypt.org, or an address such as mailto:info@example.com.`, `letsencrypt.org gibi sertifika veren bir şirket ya da mailto:info@ornek.com gibi bir adres yazın.`))
		}
	case "TLSA":
		return fingerprint(r, f, []int{3, 1, 2}, func(n []int) int { return map[int]int{1: 32, 2: 64}[n[2]] })
	case "SSHFP":
		return fingerprint(r, f, []int{6, 2}, func(n []int) int { return map[int]int{1: 20, 2: 32}[n[1]] })
	case "DS":
		return fingerprint(r, f, []int{65535, 255, 4}, func(n []int) int { return map[int]int{1: 20, 2: 32, 4: 48}[n[2]] })
	case "TXT":
		if r.Value, err = oneText(v); err != nil {
			return err
		}
	}
	return nil
}

// fingerprint reads some numbers and a value in hexadecimal digits, whose length has to fit to them.
func fingerprint(r *core.Record, f []string, most []int, length func([]int) int) error {
	bad := core.Bad("data", core.T("This is no fingerprint. It is made of 0 to 9 and a to f, and its length depends on how it was made.", "Bu bir parmak izi değil. 0-9 ve a-f karakterlerinden oluşur, uzunluğu nasıl oluşturulduğuna bağlıdır."))
	if len(f) <= len(most) {
		return bad
	}
	n := make([]int, len(most))
	out := ""
	for i, m := range most {
		s, ok := number(f[i], m)
		if !ok {
			return core.Bad("value", core.Tf("%s cannot stand here.", "%s buraya yazılamaz.", f[i]))
		}
		n[i], _ = strconv.Atoi(s)
		out += s + " "
	}
	data := strings.ToLower(strings.ReplaceAll(strings.Join(f[len(most):], ""), ":", ""))
	raw, err := hex.DecodeString(data)
	if want := length(n); err != nil || len(raw) == 0 || len(raw) > 500 || want != 0 && len(raw) != want {
		return bad
	}
	r.Value = out + data
	return nil
}

// oneText puts a text together that was pasted in pieces, as other panels and zone files show long ones.
func oneText(v string) (string, error) {
	if strings.HasPrefix(v, "(") && strings.HasSuffix(v, ")") && strings.Contains(v, `"`) {
		v = strings.TrimSpace(v[1 : len(v)-1])
	}
	if len(v) > 1 && v[0] == '"' && v[len(v)-1] == '"' {
		var b strings.Builder
		in := false
		for i := 0; i < len(v); i++ {
			switch c := v[i]; {
			case c == '"':
				in = !in
			case c == '\\' && in && i+1 < len(v):
				x, n := unescape(v[i:])
				b.WriteByte(x)
				i += n - 1
			case in:
				b.WriteByte(c)
			case c != ' ' && c != '\t' && c != '\r' && c != '\n':
				return "", core.Bad("value", core.T(`Something stands between the pieces in "quotes".`, `"Tırnak" içindeki parçaların arasında bir şey var.`))
			}
		}
		if v = b.String(); in {
			return "", core.Bad("value", core.T("A quotation mark is missing.", "Bir tırnak işareti eksik."))
		}
	} else if strings.ContainsAny(v, "\r\n") {
		// Long keys break into lines when they are copied.
		var b strings.Builder
		for l := range strings.Lines(v) {
			b.WriteString(strings.TrimSpace(l))
		}
		v = b.String()
	}
	v = strings.Trim(strings.TrimSpace(v), `"`)
	switch {
	case v == "":
		return "", core.Bad("value", core.T("The value is missing.", "Değer eksik."))
	case len(v) > 4000:
		return "", core.Bad("value", core.T("A text can have at most 4000 characters.", "Bir metin en fazla 4000 karakter olabilir."))
	case strings.ToValidUTF8(v, "\x00") != v || strings.ContainsFunc(v, func(c rune) bool { return c < 32 || c == 127 }):
		return "", core.Bad("value", core.T("There is a character in this text that cannot be seen. Type it instead of copying it.", "Bu metinde görünmeyen bir karakter var. Kopyalamak yerine elle yazın."))
	}
	return v, nil
}

// unescape reads \" or \034 at the beginning of s and tells how long it was.
func unescape(s string) (byte, int) {
	if len(s) >= 4 && s[1] >= '0' && s[1] <= '9' {
		if n, err := strconv.Atoi(s[1:4]); err == nil && n < 256 {
			return byte(n), 4
		}
	}
	return s[1], 2
}

const maxAlias = 20

// Fits looks at all records of a domain together. BIND would refuse most of this too, but says it in its own words.
func Fits(zone string, all []core.Record) error {
	names := map[string][]core.Record{}
	for _, r := range all {
		names[r.Name] = append(names[r.Name], r)
	}
	has := func(name string, kinds ...string) bool {
		return slices.ContainsFunc(names[name], func(r core.Record) bool { return slices.Contains(kinds, r.Type) })
	}
	if !has("@", "NS") {
		return core.Bad("type", core.T("A domain needs at least one name server for itself. Add the new one first.", "Bir alan adının kendisi için en az bir ad sunucusu gerekir. Önce yenisini ekleyin."))
	}
	aliases := 0
	for _, r := range all {
		switch r.Type {
		case "CNAME":
			if r.Name == "@" {
				return core.Bad("type", core.T("The domain itself cannot have a CNAME. Choose ALIAS, it does the same here.", "Alan adının kendisine CNAME verilemez. ALIAS seçin, burada aynı işi yapar."))
			}
			if len(names[r.Name]) > 1 {
				return core.Bad("name", core.Tf("%s has a CNAME, and nothing else can stand beside it. Delete the other records of this name first.", "%s için bir CNAME var ve yanında başka kayıt olamaz. Önce bu adın diğer kayıtlarını silin.", r.Name))
			}
		case "ALIAS":
			if aliases++; aliases > maxAlias { // the server looks each of them up every few minutes, for everybody
				return core.Bad("type", core.Tf("A domain can have %d ALIAS records. Use a CNAME for names other than the domain itself.", "Bir alan adında en çok %d ALIAS kaydı olabilir. Alan adının kendisi dışındaki adlar için CNAME kullanın.", maxAlias))
			}
			if has(r.Name, "A", "AAAA") || len(slices.DeleteFunc(slices.Clone(names[r.Name]), func(o core.Record) bool { return o.Type != "ALIAS" })) > 1 {
				return core.Bad("name", core.Tf("%s has an ALIAS, and it brings its own addresses. Delete the A, AAAA and other ALIAS records of this name first.", "%s için bir ALIAS var ve adreslerini kendisi getirir. Önce bu adın A, AAAA ve diğer ALIAS kayıtlarını silin.", r.Name))
			}
		case "NS":
			// A name server whose name lies in the domain itself can only be found when its address stands here too.
			to := strings.TrimSuffix(strings.ToLower(r.Value), ".")
			short, in := strings.CutSuffix(to, "."+zone)
			if to == zone || to == "@" {
				short, in = "@", true
			}
			if in && !has(short, "A", "AAAA") && !covered(names, short) {
				return core.Bad("value", core.Tf("%s has no address yet. Add an A record for it first.", "%s adının henüz adresi yok. Önce onun için bir A kaydı ekleyin.", r.Value))
			}
		}
	}
	return nil
}

// covered tells whether *.x stands for a name.
func covered(names map[string][]core.Record, name string) bool {
	for name != "" {
		_, rest, _ := strings.Cut(name, ".")
		star := strings.TrimSuffix("*."+rest, ".")
		if slices.ContainsFunc(names[star], func(r core.Record) bool { return r.Type == "A" || r.Type == "AAAA" }) {
			return true
		}
		name = rest
	}
	return false
}

// Same tells whether two records say the same, whatever number and time they have.
func Same(a, b core.Record) bool {
	x, err1 := Line(core.Record{Name: a.Name, Type: a.Type, Value: a.Value, Prio: a.Prio})
	y, err2 := Line(core.Record{Name: b.Name, Type: b.Type, Value: b.Value, Prio: b.Prio})
	return err1 == nil && err2 == nil && x == y
}
