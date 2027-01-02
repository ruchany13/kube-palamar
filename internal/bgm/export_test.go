package bgm

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/server"
)

func one(string) string { return "one" }

func book(t *testing.T, v View, months int, title string) sheet {
	t.Helper()
	for _, s := range workbook(report(merge([]View{v}, one), months, one, nil, nil, time.Now(), nil), one) {
		if s.name == title {
			return s
		}
	}
	t.Fatalf("no sheet %s", title)
	return sheet{}
}

func TestWorkbookAddsUp(t *testing.T) {
	month := &MonthCost{Currency: "EUR", Rows: []CostRow{
		{strings.ToLower(rg + "Microsoft.ContainerService/managedClusters/aks"), "", 60},
		{strings.ToLower(node + "Microsoft.Compute/virtualMachineScaleSets/pool"), "", 300},
		{strings.ToLower(rg + "Microsoft.DBforPostgreSQL/flexibleServers/pg1"), "", 100},
		{"", "microsoft.marketplace/offers", 25},
	}}
	v := View{Subscription: sub, Currency: "EUR"}
	costs := []*MonthCost{}
	for i, f := range monthStarts(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) {
		m := Month{Key: f.Format("2006-01"), State: "ok", Current: i == 6}
		c := month
		if i == 3 { // September could not be read
			m.State, m.Error, c = "error", "try later", nil
		}
		v.Months, costs = append(v.Months, m), append(costs, c)
	}
	v.Kinds, v.Items = group(testResources(), nil, costs)

	for _, months := range []int{1, 3, 6} {
		for title, want := range map[string]float64{"Summary": 485, "Resources": 485, "Cluster parts": 360, "Node pools": 300, "Databases": 100} {
			s := book(t, v, months, title)
			for r, row := range s.rows[s.header:] {
				if len(row) != len(s.rows[s.header]) && r <= s.last-s.header {
					t.Errorf("%s: row %d has %d cells, the header %d", s.name, r, len(row), len(s.rows[s.header]))
				}
			}
			if len(s.widths) != len(s.rows[s.header]) {
				t.Errorf("%s: %d widths for %d columns", s.name, len(s.widths), len(s.rows[s.header]))
			}
			for c, cell := range s.rows[s.last+1] {
				total, ok := cell.(colTotal)
				if !ok || !total.money {
					continue
				}
				sum := 0.0
				for _, row := range s.rows[s.header+1 : s.last+1] {
					sum += float64(row[c].(amount))
				}
				if math.Abs(sum-total.value) > 1e-9 || math.Mod(total.value, want) != 0 || total.value == 0 {
					t.Errorf("%s, %d months, column %d: rows %v, total %v", s.name, months, c, sum, total.value)
				}
			}
		}
	}

	// AKS is 360 in each of the last two months, 720 in total and 360 on average.
	if r := book(t, v, 2, "Summary"); r.rows[r.header+1][6] != amount(720) || r.rows[r.header+1][7] != amount(360) {
		t.Errorf("%v", r.rows[r.header+1])
	}

	// A month that was not read is empty in every table and so is the period's total; it is not zero.
	s := book(t, v, 6, "Summary")
	head, first := s.rows[s.header], s.rows[s.header+1]
	if head[7] != bold("Sep 2026 (EUR)") || first[7] != nil || head[10] != bold("Last 6 months (EUR)") || first[10] != nil || first[9] == nil ||
		head[11] != bold("6-month average (EUR)") || first[11] != nil {
		t.Errorf("%v\n%v", head, first)
	}
}

func TestExcelFile(t *testing.T) {
	f := &fakeBackend{resources: append(testResources(), Resource{ID: rg + "Microsoft.Cache/Redis/x", Name: `=HYPERLINK("http://x")<&>` + "\x01", Type: "Microsoft.Cache/Redis"})}
	s := NewService(f, nil, t.TempDir())
	srv := NewServer(s, []string{"127.0.0.1"})
	get := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1/api/export.xlsx?"+query, nil)
		r.Header.Set(APIHeader, "1")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	query := "subscription=" + sub + "&months="
	if w := get(query + "6"); w.Code != http.StatusConflict || len(f.take()) != 0 {
		t.Errorf("before the inventory: %d %s", w.Code, w.Body)
	}
	wait(t, s, false)
	for _, m := range []string{"", "0", "7", "x"} {
		if w := get(query + m); w.Code != http.StatusBadRequest {
			t.Errorf("months=%s: %d", m, w.Code)
		}
	}
	w := get(query + "3")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != xlsxType {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, file := range z.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		all += string(data)
		for d := xml.NewDecoder(bytes.NewReader(data)); ; {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", file.Name, err)
			}
		}
	}
	// A name that looks like a formula stays text.
	if !strings.Contains(all, `<t xml:space="preserve">=HYPERLINK(&#34;http://x&#34;)&lt;&amp;&gt;`) || strings.Contains(all, "<f>=") {
		t.Error("the name is not written as text")
	}

	f.costErr = func(string) error { return server.Errf(http.StatusForbidden, "no access") }
	s = NewService(f, nil, t.TempDir())
	srv = NewServer(s, []string{"127.0.0.1"})
	wait(t, s, false)
	if w := get(query + "6"); w.Code != http.StatusOK {
		t.Errorf("without access to costs: %d %s", w.Code, w.Body)
	}
}

func TestColumn(t *testing.T) {
	for i, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 51: "AZ", 52: "BA", 702: "AAA"} {
		if got := column(i); got != want {
			t.Errorf("column(%d) = %s, want %s", i, got, want)
		}
	}
}
