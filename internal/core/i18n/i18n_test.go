package i18n

import (
	"net/http"
	"testing"
	"time"
)

func TestTurkish(t *testing.T) {
	r, _ := http.NewRequest("GET", "/", nil)
	if Of(r, "kvm") != nil {
		t.Error("English is the default")
	}
	r.AddCookie(&http.Cookie{Name: Cookie, Value: "tr"})
	l := Of(r, "kvm")
	for want, got := range map[string]string{
		"kaynak: names: 1-6 öğe olmalı.": "kaynak: " + l.T("names: 1-%d items required.", 6),
		"no such text 3":                 l.T("no such text %d", 3),
		"Secret metadata'sı bulunamadı: db: kubectl çıkış kodu 3": l.M("Secret metadata not found: db: kubectl exit code 3"),
		"Access is denied to you": l.M("Access is denied to you"),
		"4 Kas 2026":              l.Day(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)),
		"%34":                     l.Percent("34"),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	var en *Lang
	if en.T("names: 1-%d items required.", 6) != "names: 1-6 items required." || en.M("Rows") != "Rows" || en.Percent("3") != "3%" || en.Month(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)) != "Nov 2026" {
		t.Error("English changed")
	}
}
