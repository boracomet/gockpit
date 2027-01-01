package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFindWord(t *testing.T) {
	all := "A\tEins\nAb\tZwei\nB\\nC\tDrei\\nVier\nZ %d\t%d Ende\n"
	for en, want := range map[string]string{"A": "Eins", "Ab": "Zwei", "B\nC": "Drei\nVier", "Z %d": "%d Ende", "": "", "AA": "", "a": "", "ZZ": ""} {
		if got, ok := find(all, en); got != want || ok != (want != "") {
			t.Errorf("%q is %q", en, got)
		}
	}
	if _, ok := find("", "A"); ok {
		t.Error("an empty file says something")
	}
}

// Every line has to be in its place, or it is never found, and its places for values have to fit.
func TestWordFiles(t *testing.T) {
	for _, l := range Languages[2:] {
		all, before := wordsOf(l.Code), ""
		for line := range strings.Lines(all) {
			en, said, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
			if !ok || said == "" || en <= before {
				t.Errorf("%s: %q is in the wrong place or empty", l.Code, line)
			}
			before = en
			if Places(Plain.Replace(en)) != Places(Plain.Replace(said)) {
				t.Errorf("%s: the places of %q differ", l.Code, line)
			}
			if got, ok := find(all, Plain.Replace(en)); !ok || got != Plain.Replace(said) {
				t.Errorf("%s: %q is not found", l.Code, en)
			}
		}
	}
}

func TestOther(t *testing.T) {
	old := german
	defer func() { german = old }()
	german = "%d of %s\tvon %[2]s: %[1]d\n100 %% %s\t%s 100 %%\nFiles\tDateien\n"
	files := T("Files", "Dosyalar")
	for _, x := range []struct {
		t    Text
		want [3]string
	}{
		{files, [3]string{"Files", "Dosyalar", "Dateien"}},
		{T("Nothing", "Hiç"), [3]string{"Nothing", "Hiç", "Nothing"}},
		{Tf("%d of %s", "%[2]s: %[1]d", 3, files), [3]string{"3 of Files", "Dosyalar: 3", "von Dateien: 3"}},
		{Tf("%s: %s", "%s: %s", "a.example", files), [3]string{"a.example: Files", "a.example: Dosyalar", "a.example: Dateien"}},
		{Tf("%s (%s)", "%s (%s)", Tf("%s, %s", "%s, %s", files, files), "%d"), [3]string{"Files, Files (%d)", "Dosyalar, Dosyalar (%d)", "Dateien, Dateien (%d)"}},
		{Tf("100 %% %s", "%%100 %s", "x"), [3]string{"100 % x", "%100 x", "x 100 %"}},
	} {
		b, _ := json.Marshal(x.t) // it comes from another process as a rule
		var got Text
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if g := [3]string{got.In("en"), got.In("tr"), got.In("de")}; g != x.want {
			t.Errorf("%q, not %q", g, x.want)
		}
	}
	for _, bad := range []string{"{", "[]", "[1]", `["%d of %s"]`, `["%[9]d %[0]d %s", {}, null]`} { // another server wrote it
		_ = Text{EN: "x", Of: bad}.In("de")
	}
}

func TestLocale(t *testing.T) {
	for wish, want := range map[string]string{"de-AT,de;q=0.9,en": "de", "es-MX": "es", "tr_TR.UTF-8": "tr", "fr, EN-us": "en", "fr": "", "": "", "C": "", "deu": ""} {
		if got := Locale(wish); got != want {
			t.Errorf("%q is %q", wish, got)
		}
	}
}
