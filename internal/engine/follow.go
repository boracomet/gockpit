package engine

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Apache and LiteSpeed read .htaccess files themselves. For the sites of nginx, and for those that are only files, the
// engine does it: it looks at the file every few seconds and writes its rules anew when it has changed.

const (
	followEvery = 15 * time.Second
	maxHtaccess = 256 << 10
)

type follows struct {
	mu   sync.Mutex
	seen map[int64]string // how the file of a site looked when its rules were written
	said map[int64]string // why the last change is not in place
}

// set begins to follow a site or stops it. The next look writes the rules, if something is new.
func (f *follows) set(s *core.Site) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.seen, s.ID)
	delete(f.said, s.ID)
	if s.Rules.Follow && unread(seen(*s)) {
		if f.seen == nil {
			f.seen, f.said = map[int64]string{}, map[int64]string{}
		}
		f.seen[s.ID] = "new"
	}
}

func (f *follows) drop(id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.seen, id)
	delete(f.said, id)
}

func (f *follows) trouble(id int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.said[id]
}

func (f *follows) note(id int64, look, trouble string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seen[id]; !ok {
		return // not followed any more
	}
	f.seen[id] = look
	if delete(f.said, id); trouble != "" {
		f.said[id] = trouble
	}
}

func (f *follows) all() map[int64]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[int64]string, len(f.seen))
	for k, v := range f.seen {
		out[k] = v
	}
	return out
}

// unread tells whether the engine has to read the file, because no web server does.
func unread(s *core.Site) bool {
	return s.Kind == core.KindStatic || s.Kind == core.KindPHP && !s.Apache() && !s.LiteSpeed()
}

func htaccessOf(s *core.Site) string { return path.Join("sites", s.Dir, s.Public, ".htaccess") }

// readHtaccess reads the file of a site. A customer can put there what they like, so only a small, real file inside of
// their own folder counts.
func readHtaccess(s *core.Site) (text, look string) {
	b, err := openBox(s.Account)
	if err != nil {
		return "", ""
	}
	defer b.Close()
	f, st, err := b.open(htaccessOf(s))
	if err != nil {
		return "", ""
	}
	defer f.Close()
	look = fmt.Sprint(st.Size(), " ", st.ModTime().UnixNano())
	if st.Size() > maxHtaccess {
		return "", look
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxHtaccess))
	if err != nil {
		return "", look
	}
	return string(raw), look
}

// followed is a site as the web server has to see it: with the rules of its .htaccess file behind its own.
func followed(s *core.Site) (v *core.Site) {
	if !s.Rules.Follow || !unread(s) {
		return s
	}
	text, _ := readHtaccess(s)
	if text == "" {
		return s
	}
	defer func() {
		if p := recover(); p != nil { // whatever is in the file, the engine goes on
			slog.Error("a .htaccess file could not be read", "site", s.Domain, "err", p)
			v = s
		}
	}()
	v, err := s.With(core.ReadHtaccess(text, ""))
	if err != nil {
		slog.Warn("the rules of a .htaccess file are not used", "site", s.Domain, "err", err)
		return s
	}
	return v
}

// Follow looks at the files until ctx ends.
func (e *Engine) Follow(ctx context.Context) {
	t := time.NewTicker(followEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.lookAgain(ctx)
		}
	}
}

// lookAgain writes the rules of all files that have changed, and lets the web server read them once.
func (e *Engine) lookAgain(ctx context.Context) {
	again := false
	for id, was := range e.follows.all() {
		s, err := siteByID(id)
		if err != nil {
			e.follows.drop(id)
			continue
		}
		if _, look := readHtaccess(&s); look != was {
			changed, trouble := e.rewrite(ctx, id)
			again = again || changed
			e.follows.note(id, look, trouble)
		}
	}
	if again {
		e.mu.Lock()
		defer e.mu.Unlock()
		if err := e.reloadWeb(ctx); err != nil {
			slog.Error("web server not reloaded", "err", err)
		}
	}
}

func (e *Engine) rewrite(ctx context.Context, id int64) (changed bool, trouble string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := siteByID(id)
	if err != nil {
		return false, ""
	}
	st := &steps{changed: map[string]bool{}}
	if err = frontFiles(st, seen(s)); err == nil && len(st.changed) > 0 {
		err = testWeb(ctx)
	}
	if err != nil {
		st.back()
		slog.Warn("the rules of a .htaccess file are refused", "site", s.Domain, "err", err)
		return false, err.Error()
	}
	return len(st.changed) > 0, ""
}
