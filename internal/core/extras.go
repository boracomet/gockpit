package core

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The rarely used settings of a site.

func logins(all []Login) error {
	for _, l := range all {
		if err := LoginName("lock", l.Name); err != nil {
			return err
		}
		if !strings.HasPrefix(l.Hash, "$") || strings.ContainsAny(l.Hash, ":\n\r ") {
			return Bad("lock", T("This password cannot be used.", "Bu parola kullanılamaz."))
		}
	}
	return nil
}

var rePlainPath = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9._~/-]*$`)

// FolderPath checks an address below the site such as /admin and returns it without a / at the end.
func FolderPath(field, s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	if len(s) > 200 || !rePlainPath.MatchString(s) || path.Clean(s) != s {
		return "", Bad(field, T("Write a folder such as /admin, with plain letters, digits and - _ . only.", "/yonetim gibi bir klasör yazın; yalnızca düz harfler, rakamlar ve - _ . kullanın."))
	}
	return s, nil
}

// ErrorCodes are the errors a site can have pages of its own for.
var ErrorCodes = []string{"403", "404", "429", "500", "502", "503", "504"}

func (s *Site) extras() (err error) {
	if len(s.Folders) > 50 {
		return Bad("folders", T("A site can have at most 50 folders with a password.", "Bir sitede en fazla 50 klasöre parola konabilir."))
	}
	seen := []string{}
	for i, f := range s.Folders {
		if f.Path, err = FolderPath("path", f.Path); err != nil {
			return err
		}
		if slices.Contains(seen, f.Path) || len(f.Logins) == 0 {
			return Bad("folders", T("Every folder stands here once and has somebody who may enter.", "Her klasör burada bir kez durur ve girebilecek en az bir kişi olur."))
		}
		if err := logins(f.Logins); err != nil {
			return err
		}
		seen = append(seen, f.Path)
		s.Folders[i] = f
	}
	switch s.Main {
	case "":
	case "www", "bare":
		if s.Other() == "" {
			return Bad("main", T("For this the site needs both names, with and without www.", "Bunun için sitenin hem www'li hem www'siz adı olmalı."))
		}
	default:
		s.Main = ""
	}
	if !s.Hotlink && len(s.Friends) == 0 {
		s.Friends = nil
	}
	if len(s.Friends) > 100 {
		return Bad("friends", T("These are too many names.", "Bu kadar çok ad olamaz."))
	}
	for i, n := range s.Friends {
		if s.Friends[i], err = ServerName("friends", n); err != nil {
			return err
		}
	}
	maps.DeleteFunc(s.Pages, func(_, p string) bool { return strings.TrimSpace(p) == "" })
	for code, p := range s.Pages {
		if !slices.Contains(ErrorCodes, code) {
			return Bad("pages", Tf("%q is not one of %s.", "%q bunlardan biri değil: %s.", code, strings.Join(ErrorCodes, ", ")))
		}
		if p = strings.TrimSpace(p); len(p) > 200 || !rePlainPath.MatchString(p) || path.Clean(p) != p {
			return Bad("pages", Tf("Write the page as /404.html and not %q.", "Sayfayı %q değil, /404.html gibi yazın.", p))
		}
		s.Pages[code] = p
	}
	return nil
}

// Other is the name that sends its visitors on to the main form of the domain, "" when there is none.
func (s Site) Other() string {
	bare, isWWW := strings.CutPrefix(s.Domain, "www.")
	www := "www." + bare
	if !slices.Contains(s.Aliases, map[bool]string{true: bare, false: www}[isWWW]) {
		return ""
	}
	if s.Main == "www" {
		return bare
	}
	return www
}

var (
	reIni       = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+){0,3}$`)
	rePlainIni  = regexp.MustCompile(`^[A-Za-z0-9_.&|~^ +-]*$`)
	reExtension = regexp.MustCompile(`^[a-z0-9_]{2,40}$`)
)

// These would let a site out of what its package allows, or are set by the panel already.
var closedIni = []string{"extension", "zend_extension", "extension_dir", "enable_dl", "disable_functions", "disable_classes", "open_basedir", "sendmail_path", "mail.log", "error_log", "expose_php",
	"memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars", "display_errors", "log_errors", "user_ini.filename", "user_ini.cache_ttl", "doc_root", "user_dir"}

func (p *PHP) extras() error {
	maps.DeleteFunc(p.Ini, func(_, v string) bool { return strings.TrimSpace(v) == "" })
	if len(p.Ini) > 200 || len(p.Without) > 100 {
		return Bad("ini", T("These are too many settings.", "Bu kadar çok ayar olamaz."))
	}
	for k, v := range p.Ini {
		if !reIni.MatchString(k) {
			return Bad("ini", Tf("%q is not a setting of PHP.", "%q bir PHP ayarı değil.", k))
		}
		if slices.Contains(closedIni, k) || strings.HasPrefix(k, "ffi.") {
			return Bad("ini", Tf("%s cannot be set here. It has a field of its own or belongs to the server.", "%s burada ayarlanamaz. Kendi alanı vardır ya da sunucuya aittir.", k))
		}
		// A \ at the end would take the closing quote with it, and the lines after it.
		if len(v) > 1000 || strings.ContainsAny(v, "\x00\r\n\"$") || strings.HasSuffix(strings.TrimSpace(v), `\`) {
			return Bad("ini", Tf("The value of %s cannot have \", $, more than one line or a \\ at the end.", "%s değerinde \", $, birden çok satır ya da sonda \\ olamaz.", k))
		}
	}
	for i, e := range p.Without {
		e = strings.ToLower(strings.TrimSpace(e))
		if !reExtension.MatchString(e) {
			return Bad("without", Tf("%q is not an extension of PHP.", "%q bir PHP eklentisi değil.", e))
		}
		p.Without[i] = e
	}
	return nil
}

// IniLine writes a setting for a php.ini. Words and constants stand as they are, everything else in quotes.
func IniLine(k, v string) string {
	if v = strings.TrimSpace(v); rePlainIni.MatchString(v) {
		return k + " = " + v + "\n"
	}
	return k + ` = "` + v + `"` + "\n"
}
