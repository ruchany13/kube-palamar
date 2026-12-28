package i18n

import (
	"net/http"
	"testing"
	"time"
)

func TestTurkish(t *testing.T) {
	r, _ := http.NewRequest("GET", "/", nil)
	if Of(r, "bgm") != nil {
		t.Error("English is the default")
	}
	r.AddCookie(&http.Cookie{Name: Cookie, Value: "tr"})
	l := Of(r, "bgm")
	for want, got := range map[string]string{
		"kaynak: Son 6 ay": "kaynak: " + l.T("Last %d months", 6),
		"no such text 3":   l.T("no such text %d", 3),
		"Maliyet yok: Maliyetler için abonelikte Cost Management Reader rolü gerekir. Not allowed to do this": l.M("No costs: Costs need the Cost Management Reader role on the subscription. Not allowed to do this"),
		"Access is denied to you": l.M("Access is denied to you"),
		"4 Kas 2026":              l.Day(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)),
		"%34":                     l.Percent("34"),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	var en *Lang
	if en.T("Last %d months", 6) != "Last 6 months" || en.M("Rows") != "Rows" || en.Percent("3") != "3%" || en.Month(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)) != "Nov 2026" {
		t.Error("English changed")
	}
}
