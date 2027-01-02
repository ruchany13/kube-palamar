package bgm

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var priceNow = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

const priceRows = `{"Items":[
 {"currencyCode":"EUR","retailPrice":0.9,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series Windows","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":0.8,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Dasv5 Series Cloud Services","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":0.1,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"DevTestConsumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":0.02,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5 Spot","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5 Spot","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":0.03,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5 Low Priority","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5 Low Priority","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":0.21,"location":"EU West","effectiveStartDate":"2020-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"}
],"NextPageLink":"https://prices.azure.com/api/retail/prices?$skip=1000"}`

const morePriceRows = `{"Items":[
 {"currencyCode":"EUR","retailPrice":0.2,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Consumption","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":1000,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Reservation","reservationTerm":"1 Year","armSkuName":"Standard_D4as_v5"},
 {"currencyCode":"EUR","retailPrice":2000,"location":"EU West","effectiveStartDate":"2021-11-01T00:00:00Z","meterName":"D4as v5","productName":"Virtual Machines Dasv5 Series","skuName":"Standard_D4as_v5","unitOfMeasure":"1 Hour","type":"Reservation","reservationTerm":"3 Years","armSkuName":"Standard_D4as_v5"}
]}`

func TestPriceRequest(t *testing.T) {
	a, f, _ := client(t, reply{status: 200, body: priceRows}, reply{status: 200, body: morePriceRows})
	var headers []http.Header
	a.public = doer(func(r *http.Request) (*http.Response, error) { headers = append(headers, r.Header); return f.Do(r) })
	q := PriceQuery{"EUR", serviceVM, "westeurope", "Standard_D4as_v5"}
	p, err := a.Price(context.Background(), q)
	if err != nil || p != (Price{Location: "EU West", Hour: 0.2, Year1: 1000, Year3: 2000}) {
		t.Fatalf("%+v %v", p, err)
	}
	if len(f.got) != 2 || !strings.HasPrefix(f.got[0], "GET https://prices.azure.com/api/retail/prices?") || !strings.Contains(f.got[0], "currencyCode=EUR") {
		t.Errorf("%q", f.got)
	}
	for _, h := range headers {
		if len(h) != 0 { // neither the token nor who asks
			t.Errorf("%v", h)
		}
	}

	// Only words that can be a size or a region leave this computer, and links lead nowhere else.
	for _, bad := range []PriceQuery{{"EUR", serviceVM, "westeurope", "x' or 'a"}, {"EUR", serviceVM, "", "Standard_D4as_v5"}, {"", serviceVM, "westeurope", "Standard_D4as_v5"}} {
		a, f, _ = client(t)
		if _, err := a.Price(context.Background(), bad); err == nil || len(f.got) > 0 {
			t.Errorf("%+v: %v %q", bad, err, f.got)
		}
	}
	a, _, _ = client(t, reply{status: 200, body: `{"NextPageLink":"https://example.com/more"}`})
	if _, err = a.Price(context.Background(), q); err == nil {
		t.Error("followed a link to another host")
	}
	a, _, _ = client(t, reply{status: 429, body: `busy`})
	if _, err = a.Price(context.Background(), q); err == nil {
		t.Error("no error")
	}
}

type doer func(*http.Request) (*http.Response, error)

func (d doer) Do(r *http.Request) (*http.Response, error) { return d(r) }

func TestPricesThatAreNotClear(t *testing.T) {
	from := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	row := func(product, sku, arm string, price float64) priceRow {
		return priceRow{Currency: "EUR", Price: price, From: from, Product: product, SKU: sku, ArmSKU: arm, Type: "Consumption", Unit: "1 Hour", Location: "EU West"}
	}
	vm := PriceQuery{"EUR", serviceVM, "westeurope", "Standard_D4as_v5"}
	two := []priceRow{row("Virtual Machines Dasv5 Series", "Standard_D4as_v5", "Standard_D4as_v5", 0.2), row("Virtual Machines Dasv5 Series", "Standard_D4as_v5", "Standard_D4as_v5", 0.3)}
	if p := priceOf(two, vm, priceNow); p.Hour != 0 {
		t.Errorf("two prices: %+v", p)
	}
	two[1].From = priceNow.AddDate(0, 1, 0)
	if p := priceOf(two, vm, priceNow); p.Hour != 0.2 {
		t.Errorf("one is not valid yet: %+v", p)
	}
	pg := []priceRow{row("Azure Database for PostgreSQL Flexible Server General Purpose Ddsv5 Series Compute", "vCore", "x", 0.1),
		row("Azure Database for PostgreSQL Flexible Server General Purpose Ddsv5 Series Compute", "2 vCore", "Standard_D2ds_v5", 0.2),
		row("Azure Database for PostgreSQL Flexible Server General Purpose Dadsv5 Series Compute", "vCore", "y", 0.5),
		row("Azure Database for PostgreSQL Flexible Server Burstable BS Series Compute", "B2ms", "Standard_B2ms", 0.15),
		{Currency: "EUR", Price: 0.12, From: from, Product: "Azure Database for PostgreSQL Flex Server Storage", SKU: "Storage", Type: "Consumption", Unit: "1 GB/Month"}}
	if p := priceOf(pg, PriceQuery{"EUR", servicePostgres, "westeurope", "Ddsv5"}, priceNow); p.Hour != 0.1 || p.Storage != 0.12 {
		t.Errorf("%+v", p)
	}
	if p := priceOf(pg, PriceQuery{"EUR", servicePostgres, "westeurope", "Standard_B2ms"}, priceNow); p.Hour != 0.15 {
		t.Errorf("%+v", p)
	}
	if p := priceOf(pg, PriceQuery{"USD", servicePostgres, "westeurope", "Ddsv5"}, priceNow); p != (Price{}) {
		t.Errorf("another currency: %+v", p)
	}
}

func TestPricesAreKeptForAWeek(t *testing.T) {
	f := &fakeBackend{prices: map[string]Price{"Standard_D4as_v5": {Hour: 0.2}}}
	dir := t.TempDir() + "/costs"
	now := priceNow
	open := func() *Service {
		s := NewService(f, nil, dir)
		s.now = func() time.Time { return now }
		return s
	}
	q := PriceQuery{"EUR", serviceVM, "westeurope", "Standard_D4as_v5"}
	ask := func(n int) (Price, []string) {
		t.Helper()
		got, problems := open().pricesOf(context.Background(), []PriceQuery{q})
		if len(f.pricesAsked) != n {
			t.Errorf("asked %d times, want %d", len(f.pricesAsked), n)
		}
		return got[q], problems
	}
	if p, _ := ask(1); p.Hour != 0.2 {
		t.Errorf("%+v", p)
	}
	now = now.Add(6 * 24 * time.Hour)
	ask(1)
	now = now.Add(2 * 24 * time.Hour)
	ask(2)
	now = now.Add(8 * 24 * time.Hour)
	f.priceErr = errors.New("down")
	if p, problems := ask(3); p.Hour != 0 || len(problems) != 1 || !strings.Contains(problems[0], "Standard_D4as_v5") {
		t.Errorf("%+v %q", p, problems)
	}
	if _, err := os.Stat(strings.TrimSuffix(dir, "costs") + "prices"); err != nil {
		t.Error(err)
	}
}
