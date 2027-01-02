package bgm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The public price list of Azure (https://prices.azure.com) answers without a login. It is asked for a region, a
// service and a size, and never learns a name, an ID or a subscription.

const (
	priceHost    = "prices.azure.com"
	priceFor     = 7 * 24 * time.Hour
	priceTimeout = 30 * time.Second
	pricesAtOnce = 4
	pricePages   = 10

	serviceVM       = "Virtual Machines"
	servicePostgres = "Azure Database for PostgreSQL"
)

// PriceQuery is one thing with a price.
type PriceQuery struct {
	Currency string
	Service  string // serviceVM or servicePostgres
	Region   string // as Azure Resource Manager names it: westeurope
	// Size is a VM size or a burstable server ("Standard_D4as_v5"), or a series of PostgreSQL servers ("Ddsv5"), whose
	// price is per vCore.
	Size string
}

// Price is the list price without tax. A part that is zero is not offered, or not clear.
type Price struct {
	Location string  `json:"location"` // the region in the words of the bill: "EU West"
	Hour     float64 `json:"hour"`     // pay as you go, Linux
	Year1    float64 `json:"year1"`    // a reservation for its whole term
	Year3    float64 `json:"year3"`
	Storage  float64 `json:"storage"` // of a PostgreSQL server, per GiB and month
}

var priceWord = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type priceRow struct {
	Currency string    `json:"currencyCode"`
	Price    float64   `json:"retailPrice"`
	Minimum  float64   `json:"tierMinimumUnits"`
	Location string    `json:"location"`
	From     time.Time `json:"effectiveStartDate"`
	Meter    string    `json:"meterName"`
	Product  string    `json:"productName"`
	SKU      string    `json:"skuName"`
	ArmSKU   string    `json:"armSkuName"`
	Type     string    `json:"type"`
	Term     string    `json:"reservationTerm"`
	Unit     string    `json:"unitOfMeasure"`
}

// Price asks the price list. Nothing of the login goes with it.
func (a *Azure) Price(ctx context.Context, q PriceQuery) (Price, error) {
	// What is sent comes from Azure, but it goes to a public service: only plain words of the expected kind.
	if !priceWord.MatchString(q.Region) || !priceWord.MatchString(q.Size) || !priceWord.MatchString(q.Currency) {
		return Price{}, fmt.Errorf("the price list has no such size")
	}
	filter := "serviceName eq '" + q.Service + "' and armRegionName eq '" + q.Region + "'"
	if q.Service == serviceVM {
		filter += " and armSkuName eq '" + q.Size + "'"
	}
	next := "https://" + priceHost + "/api/retail/prices?" + url.Values{"currencyCode": {q.Currency}, "$filter": {filter}}.Encode()
	rows := []priceRow{}
	for page := 0; next != ""; page++ {
		if u, err := url.Parse(next); err != nil || u.Scheme != "https" || u.Hostname() != priceHost || page == pricePages {
			return Price{}, fmt.Errorf("the price list answered with an unexpected link")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return Price{}, err
		}
		resp, err := a.public.Do(req)
		if err != nil {
			return Price{}, err
		}
		var answer struct {
			Items []priceRow `json:"Items"`
			Next  string     `json:"NextPageLink"`
		}
		err = json.NewDecoder(resp.Body).Decode(&answer)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return Price{}, fmt.Errorf("the price list answered with HTTP %d", resp.StatusCode)
		}
		if err != nil {
			return Price{}, err
		}
		rows = append(rows, answer.Items...)
		next = answer.Next
	}
	return priceOf(rows, q, time.Now()), nil
}

// priceOf picks the rows that count. The list has the same size again for Windows, Spot, Low Priority, DevTest and
// Cloud Services, some of them without saying so in the name of the size.
func priceOf(rows []priceRow, q PriceQuery, now time.Time) Price {
	var out Price
	from := map[*float64]time.Time{}
	unclear := map[*float64]bool{}
	set := func(to *float64, r priceRow) {
		switch {
		case r.From.Before(from[to]):
		case r.From.Equal(from[to]) && *to != 0 && *to != r.Price:
			unclear[to] = true // two prices for one thing
		default:
			*to, from[to] = r.Price, r.From
			delete(unclear, to)
		}
	}
	for _, r := range rows {
		name := r.Product + " " + r.SKU + " " + r.Meter
		if !strings.EqualFold(r.Currency, q.Currency) || r.Minimum != 0 || r.Price <= 0 || r.From.After(now) ||
			strings.Contains(name, "Windows") || strings.Contains(name, "Spot") || strings.Contains(name, "Low Priority") {
			continue
		}
		vm := q.Service == serviceVM && strings.EqualFold(r.ArmSKU, q.Size) && strings.HasPrefix(r.Product, "Virtual Machines ")
		pg := false
		if q.Service == servicePostgres && strings.Contains(r.Product, "Flexible Server") {
			if strings.HasPrefix(q.Size, "Standard_") {
				pg = strings.EqualFold(r.ArmSKU, q.Size)
			} else {
				pg = strings.Contains(r.Product, " "+q.Size+" Series Compute") && r.SKU == "vCore"
			}
		}
		if q.Service == servicePostgres && strings.HasSuffix(r.Product, "Flex Server Storage") && r.SKU == "Storage" && r.Type == "Consumption" {
			set(&out.Storage, r)
		}
		if !vm && !pg {
			continue
		}
		out.Location = r.Location
		switch {
		case r.Type == "Consumption" && r.Unit == "1 Hour":
			set(&out.Hour, r)
		case r.Type == "Reservation" && r.Term == "1 Year":
			set(&out.Year1, r)
		case r.Type == "Reservation" && r.Term == "3 Years":
			set(&out.Year3, r)
		}
	}
	for to := range unclear {
		*to = 0
	}
	return out
}

type savedPrice struct {
	Fetched time.Time `json:"fetched"`
	Price
}

// pricePath is beside the costs: prices belong to no subscription.
func (c cache) pricePath(q PriceQuery) string {
	service := strings.ReplaceAll(strings.ToLower(q.Service), " ", "-")
	return filepath.Join(filepath.Dir(c.dir), "prices", url.PathEscape(strings.Join([]string{q.Currency, service, q.Region, q.Size}, "."))+".json")
}

// pricesOf reads what is not kept yet. What could not be read is missing from the answer and named in the problems.
func (s *Service) pricesOf(ctx context.Context, list []PriceQuery) (map[PriceQuery]Price, []string) {
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		slots    = make(chan struct{}, pricesAtOnce)
		out      = map[PriceQuery]Price{}
		problems []string
	)
	for _, q := range list {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var kept savedPrice
			if s.cache.dir != "" {
				if data, err := os.ReadFile(s.cache.pricePath(q)); err == nil && json.Unmarshal(data, &kept) != nil {
					kept = savedPrice{}
				}
			}
			if age := s.now().Sub(kept.Fetched); kept.Fetched.IsZero() || age > priceFor || age < 0 {
				p, err := s.backend.Price(ctx, q)
				if err != nil {
					mu.Lock()
					defer mu.Unlock()
					problems = append(problems, "The price of "+q.Size+" could not be read: "+message(err))
					return
				}
				kept = savedPrice{s.now().UTC(), p}
				if s.cache.dir != "" {
					if data, err := json.Marshal(kept); err == nil {
						if err := writeFile(s.cache.pricePath(q), data); err != nil {
							fmt.Fprintf(os.Stderr, "bgm: prices are not kept: %v\n", err)
						}
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			out[q] = kept.Price
		})
	}
	wg.Wait()
	return out, problems
}
