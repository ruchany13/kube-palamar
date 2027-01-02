package bgm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

const sub = "11111111-1111-1111-1111-111111111111"

type token struct{}

func (token) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "t", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

type reply struct {
	status int
	header map[string]string
	body   string
}

// arm answers requests in order and records them.
type fakeARM struct {
	t       *testing.T
	replies []reply
	got     []string // "METHOD path?query"
	bodies  []map[string]any
}

func (f *fakeARM) Do(r *http.Request) (*http.Response, error) {
	f.got = append(f.got, r.Method+" "+r.URL.String())
	var body map[string]any
	if r.Body != nil {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
	}
	f.bodies = append(f.bodies, body)
	if len(f.replies) == 0 {
		f.t.Fatalf("unexpected request %s", r.URL)
	}
	rep := f.replies[0]
	f.replies = f.replies[1:]
	h := http.Header{"Content-Type": {"application/json"}}
	for k, v := range rep.header {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: rep.status, Header: h, Body: io.NopCloser(strings.NewReader(rep.body)), Request: r}, nil
}

func client(t *testing.T, replies ...reply) (*Azure, *fakeARM, *[]time.Duration) {
	t.Helper()
	f := &fakeARM{t: t, replies: replies}
	a, err := newAzure(token{}, f)
	if err != nil {
		t.Fatal(err)
	}
	waits := &[]time.Duration{}
	a.sleep = func(_ context.Context, d time.Duration) error { *waits = append(*waits, d); return nil }
	return a, f, waits
}

func day(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }

func TestCostsReadsEveryPageByColumnName(t *testing.T) {
	a, f, _ := client(t,
		reply{status: 200, body: `{"properties":{"nextLink":"https://management.azure.com/subscriptions/x/next?$skiptoken=2",
			"columns":[{"name":"Cost"},{"name":"ResourceId"},{"name":"ResourceType"},{"name":"Currency"}],
			"rows":[[12.5,"/subscriptions/x/a","t/a","EUR"]]}}`},
		reply{status: 200, body: `{"properties":{"nextLink":null,
			"columns":[{"name":"ResourceId"},{"name":"Cost"},{"name":"Currency"},{"name":"ResourceType"}],
			"rows":[["",-1,"EUR","t/b"]]}}`})
	got, err := a.Costs(context.Background(), sub, day("2026-11-01"), day("2026-11-30"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != "EUR" || len(got.Rows) != 2 || got.Rows[0] != (CostRow{"/subscriptions/x/a", "t/a", 12.5}) || got.Rows[1] != (CostRow{"", "t/b", -1}) {
		t.Fatalf("%+v", got)
	}
	if !strings.HasPrefix(f.got[0], "POST https://management.azure.com/subscriptions/"+sub+"/providers/Microsoft.CostManagement/query?") {
		t.Fatal(f.got[0])
	}
	period := f.bodies[0]["timePeriod"].(map[string]any)
	if period["from"] != "2026-11-01T00:00:00Z" || period["to"] != "2026-11-30T23:59:59Z" || f.bodies[1] == nil {
		t.Fatalf("%v, second body %v", period, f.bodies[1])
	}
}

func TestCostsWithoutData(t *testing.T) {
	a, _, _ := client(t, reply{status: 204})
	if got, err := a.Costs(context.Background(), sub, day("2026-11-01"), day("2026-11-30")); err != nil || len(got.Rows) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCostsRefusesMixedCurrencies(t *testing.T) {
	a, _, _ := client(t, reply{status: 200, body: `{"properties":{"columns":[{"name":"Cost"},{"name":"ResourceId"},{"name":"Currency"}],"rows":[[1,"a","EUR"],[1,"b","USD"]]}}`})
	if _, err := a.Costs(context.Background(), sub, day("2026-11-01"), day("2026-11-30")); err == nil {
		t.Fatal("euros and dollars were added up")
	}
}

func TestThrottlingWaitsAsLongAsAzureAsks(t *testing.T) {
	ok := reply{status: 200, body: `{"properties":{"columns":[],"rows":[]}}`}
	a, f, waits := client(t, reply{status: 429, header: map[string]string{
		"x-ms-ratelimit-microsoft.costmanagement-entity-retry-after": "7",
		"x-ms-ratelimit-microsoft.costmanagement-tenant-retry-after": "31"}}, ok)
	if _, err := a.Costs(context.Background(), sub, day("2026-11-01"), day("2026-11-30")); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 2 || len(*waits) != 1 || (*waits)[0] != 31*time.Second {
		t.Fatalf("%d requests, waits %v", len(f.got), *waits)
	}

	a, f, _ = client(t, reply{status: 429, header: map[string]string{"Retry-After": "3000"}})
	_, err := a.Costs(context.Background(), sub, day("2026-11-01"), day("2026-11-30"))
	var th *Throttled
	if !errors.As(err, &th) || len(f.got) != 1 {
		t.Fatalf("%v after %d requests", err, len(f.got))
	}
}

func TestLinksToOtherHostsAreNotFollowed(t *testing.T) {
	for _, link := range []string{"https://evil.example.com/x", "http://management.azure.com/x", "https://management.azure.com.evil.example.com/x"} {
		a, f, _ := client(t, reply{status: 200, body: `{"value":[],"nextLink":"` + link + `"}`})
		if _, err := a.Subscriptions(context.Background()); err == nil || len(f.got) != 1 {
			t.Fatalf("%s: %v, %d requests", link, err, len(f.got))
		}
	}
}

func TestResourcesPages(t *testing.T) {
	a, f, _ := client(t,
		reply{status: 200, body: `{"data":[{"id":"/a","name":"a","type":"t","diskGB":null,"pvcName":"","skuName":null}],"$skipToken":"more"}`},
		reply{status: 200, body: `{"data":[{"id":"/b","name":"b","type":"t","diskGB":64}]}`})
	got, err := a.Resources(context.Background(), sub)
	if err != nil || len(got) != 2 || got[1].DiskGB != 64 {
		t.Fatalf("%+v %v", got, err)
	}
	if f.bodies[1]["options"].(map[string]any)["$skipToken"] != "more" {
		t.Fatalf("%v", f.bodies[1])
	}
}

func TestNoProviderIsRegistered(t *testing.T) {
	a, f, _ := client(t, reply{status: 409, body: `{"error":{"code":"MissingSubscriptionRegistration","message":"not registered"}}`})
	if _, err := a.Resources(context.Background(), sub); err == nil || len(f.got) != 1 {
		t.Fatalf("%v, requests %v", err, f.got)
	}
}

func TestMetrics(t *testing.T) {
	a, f, _ := client(t, reply{status: 200, body: `{"value":[{"name":{"value":"cpu_percent"},"timeseries":[{"data":[{"average":10,"maximum":20},{"average":30,"maximum":90},{}]}]},
		{"name":{"value":"memory_percent"},"timeseries":[]}]}`})
	got, err := a.Metrics(context.Background(), "/subscriptions/x/resourceGroups/rg (old)/providers/p/t/n", []string{"cpu_percent", "memory_percent"}, day("2026-11-01"), day("2026-12-01"))
	if err != nil || *got["cpu_percent"].Average != 20 || *got["cpu_percent"].Peak != 90 || got["memory_percent"].Average != nil {
		t.Fatalf("%+v %v", got, err)
	}
	if !strings.HasPrefix(f.got[0], "GET https://management.azure.com/subscriptions/x/resourceGroups/rg%20%28old%29/providers/p/t/n/providers/Microsoft.Insights/metrics?") &&
		!strings.HasPrefix(f.got[0], "GET https://management.azure.com/subscriptions/x/resourceGroups/rg%20(old)/providers/p/t/n/providers/Microsoft.Insights/metrics?") {
		t.Fatal(f.got[0])
	}
}
