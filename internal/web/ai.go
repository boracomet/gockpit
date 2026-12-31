package web

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// aiKind is a program people talk to an AI with, and what it needs to find the panel.
type aiKind struct {
	Name  string                                `json:"name"`
	Title string                                `json:"title"`
	where core.Text                             // what to do with the text
	text  func(address, password string) string // the text to paste
}

func aiJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// aiKinds are written after the manuals of these programs of December 2026.
var aiKinds = []aiKind{
	{"claude", "Claude Code", core.T("Paste this into the terminal", "Bunu terminale yapıştırın"), func(a, p string) string {
		return "claude mcp add --transport http --scope user " + brand.Bin + " " + a + ` --header "Authorization: Bearer ` + p + `"`
	}},
	{"codex", "Codex", core.T("Add this to the file ~/.codex/config.toml", "Bunu ~/.codex/config.toml dosyasına ekleyin"), func(a, p string) string {
		return "[mcp_servers." + brand.Bin + "]\nurl = \"" + a + "\"\nhttp_headers = { \"Authorization\" = \"Bearer " + p + "\" }"
	}},
	{"gemini", "Gemini CLI", core.T("Paste this into the terminal", "Bunu terminale yapıştırın"), func(a, p string) string {
		return `gemini mcp add --scope user --transport http --header "Authorization: Bearer ` + p + `" ` + brand.Bin + " " + a
	}},
	{"cursor", "Cursor", core.T("Put this into the file ~/.cursor/mcp.json", "Bunu ~/.cursor/mcp.json dosyasına yazın"), func(a, p string) string {
		return aiJSON(map[string]any{"mcpServers": map[string]any{brand.Bin: map[string]any{"url": a, "headers": map[string]string{"Authorization": "Bearer " + p}}}})
	}},
	{"vscode", "VS Code", core.T("Run “MCP: Open User Configuration” and put this into the file", "“MCP: Open User Configuration” komutunu çalıştırın ve bunu dosyaya yazın"), func(a, p string) string {
		return aiJSON(map[string]any{"servers": map[string]any{brand.Bin: map[string]any{"type": "http", "url": a, "headers": map[string]string{"Authorization": "Bearer " + p}}}})
	}},
	{Name: "other"},
}

func (s *Server) ai() {
	s.get(anyone, "/ai", "ai", func(r *req) (any, error) {
		tokens, err := r.P.Tokens(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		out := gin.H{"programs": tokens, "address": "https://" + s.aiHost(r) + "/mcp", "trusted": s.trusted(s.aiHost(r)), "kinds": aiKinds, "mine": r.U.Via == "" && r.U.By == nil}
		api := "https://" + s.aiHost(r) + "/api"
		out["api"], out["sample"] = api, "curl -H 'Authorization: Bearer gp_…' -d '{}' "+api+"/list_sites"
		if r.U.Role == panel.Admin {
			host, _, err := net.SplitHostPort(s.address(r.Context))
			if err != nil {
				host = s.address(r.Context)
			}
			out["ssh"] = "claude mcp add --scope user " + brand.Bin + " -- ssh root@" + host + " " + brand.Bin + " mcp"
		}
		return out, nil
	})
	s.do(anyone, "/ai", func(r *req) (*Done, error) {
		var in struct {
			Program string `json:"program"`
			Name    string `json:"name"`
			May     string `json:"may"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		kind := aiKinds[len(aiKinds)-1]
		for _, k := range aiKinds {
			if k.Name == in.Program {
				kind = k
			}
		}
		if in.May != "change" && in.May != "look" && in.May != "" {
			return nil, core.Bad("may", core.T("Say what the program may do.", "Programın ne yapabileceğini seçin."))
		}
		if in.Name = strings.TrimSpace(in.Name); in.Name == "" {
			in.Name = kind.Title
		}
		if in.Name == "" {
			in.Name = core.T("AI program", "Yapay zekâ programı").In(r.U.Locale)
		}
		password, err := r.P.AddToken(r.Request.Context(), r.U, in.Name, in.May != "change")
		if err != nil {
			return nil, err
		}
		l, a := r.U.Locale, "https://"+s.aiHost(r)+"/mcp"
		d := said("This is shown only once. Whoever has it can use the panel as you: keep it like a password.", "Bu yalnızca bir kez gösterilir. Elinde olan, paneli sizin yerinize kullanabilir: parola gibi saklayın.").to("/ai")
		if kind.text != nil {
			return d.secret(kind.where.In(l), kind.text(a, password)), nil
		}
		return d.secret(core.T("Address (MCP, HTTP)", "Adres (MCP, HTTP)").In(l), a, core.T("App password", "Uygulama parolası").In(l), password, core.T("Header, if the program asks for one", "Program başlık (header) isterse").In(l), "Authorization: Bearer "+password), nil
	})
}

// aiHost is where programs find the panel. Resellers and their customers get the address of the reseller when it works: it
// is the one they know, and it has a certificate.
func (s *Server) aiHost(r *req) string {
	if r.U.Role == panel.Reseller {
		all, _ := r.P.Addresses(r.Request.Context(), r.U)
		for _, a := range all {
			if a.CertUntil > time.Now().Unix() {
				return net.JoinHostPort(a.Name, strconv.Itoa(s.Port))
			}
		}
	}
	return s.addressFor(r.Context, r.U)
}

// trusted says whether programs accept the certificate of the panel at this address. A person can look at the warning of
// the browser and go on; a program cannot.
func (s *Server) trusted(address string) bool {
	host := address
	if h, _, err := net.SplitHostPort(address); err == nil {
		host = h
	}
	c, err := s.certificate(&tls.ClientHelloInfo{ServerName: host})
	if err != nil {
		return false
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	return err == nil && x.Issuer.String() != x.Subject.String() && x.VerifyHostname(host) == nil
}
