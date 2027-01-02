package bgm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Azure has two records of a deletion: Resource Graph keeps every change of the last days and answers for the whole
// subscription at once, the activity log goes back 90 days and is asked for one resource at a time. What they say is
// kept on disk, so a date is still known when Azure has forgotten it.

const (
	logKeeps       = 90 * 24 * time.Hour
	deletedTimeout = time.Minute
	deletedAtOnce  = 8
	// maxDisksAsked: clusters leave disks behind by the hundred, so only the newest get a question of their own.
	maxDisksAsked = 150
	// A deletion can take a while to show up in the log, so a question without an answer is asked again for a day.
	askAgainFor = 24 * time.Hour
)

const deletedQuery = `resourcechanges
| where tostring(properties.changeType) =~ 'Delete'
| project id = tolower(tostring(properties.targetResourceId)), at = todatetime(properties.changeAttributes.timestamp)
| order by id asc`

// Deletions are the deletions Resource Graph still knows, by lowercase ID.
func (a *Azure) Deletions(ctx context.Context, subscription string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	err := query(ctx, a, subscription, deletedQuery, func(r struct {
		ID string    `json:"id"`
		At time.Time `json:"at"`
	}) {
		if r.At.After(out[r.ID]) {
			out[r.ID] = r.At
		}
	})
	return out, err
}

// Deleted is when the activity log says a resource was deleted; zero when it does not.
func (a *Azure) Deleted(ctx context.Context, id string, from, to time.Time) (time.Time, error) {
	var last time.Time
	q := url.Values{"api-version": {"2015-04-01"}, "$select": {"eventTimestamp,operationName,status"},
		"$filter": {fmt.Sprintf("eventTimestamp ge '%s' and eventTimestamp le '%s' and resourceUri eq '%s'",
			from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), strings.ReplaceAll(id, "'", "''"))}}
	parts := strings.SplitN(id, "/", 4)
	if len(parts) < 4 || !strings.EqualFold(parts[1], "subscriptions") {
		return last, nil
	}
	next := "/subscriptions/" + parts[2] + "/providers/Microsoft.Insights/eventtypes/management/values?" + q.Encode()
	for next != "" {
		var page struct {
			Value []struct {
				At        time.Time              `json:"eventTimestamp"`
				Operation struct{ Value string } `json:"operationName"`
				Status    struct{ Value string } `json:"status"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := a.call(ctx, http.MethodGet, next, nil, &page); err != nil {
			return last, err
		}
		kind := parseID(id).kind
		for _, e := range page.Value {
			// The operation names the type: deleting a child (a rule of a server) is not deleting the resource.
			if strings.EqualFold(e.Operation.Value, kind+"/delete") && strings.EqualFold(e.Status.Value, "Succeeded") && e.At.After(last) {
				last = e.At
			}
		}
		next = page.NextLink
	}
	return last, nil
}

// deletion is what is known of a resource Azure does not list. At is zero while nothing says when it went.
type deletion struct {
	At    time.Time `json:"at,omitzero"`
	First time.Time `json:"first"` // when it was first asked for
}

func (c cache) deletedPath(subscription string) string {
	return filepath.Join(c.dir, subscription, "deleted.json")
}

func (c cache) loadDeleted(subscription string) map[string]deletion {
	out := map[string]deletion{}
	if c.dir == "" {
		return out
	}
	if data, err := os.ReadFile(c.deletedPath(subscription)); err == nil {
		if json.Unmarshal(data, &out) != nil || out == nil {
			return map[string]deletion{}
		}
	}
	return out
}

func (c cache) saveDeleted(subscription string, deleted map[string]deletion) error {
	if c.dir == "" {
		return nil
	}
	data, err := json.Marshal(deleted)
	if err != nil {
		return err
	}
	return writeFile(c.deletedPath(subscription), data)
}

// readDeleted finds out when the resources went that a scan has costs for but no longer sees. Without an answer
// the pages show the last month that was charged, so an error here is not worth more than a line in the log.
func (s *Service) readDeleted(ctx context.Context, sc *scan, subscription string) {
	v := sc.view(subscription)
	if v.Error != "" {
		return
	}
	type gone struct {
		id     string
		single bool // worth a question of its own
	}
	missing, asked := []gone{}, 0
	for _, it := range v.Items {
		if !it.Listed && it.Kind != kindUnassigned {
			single := true
			if it.Kind == kindPVC || it.Kind == "disk" {
				// The log has nothing on one that was last charged before the months it covers.
				single = asked < maxDisksAsked && total(it.Cost[max(0, len(it.Cost)-4):]) != 0
				if single {
					asked++
				}
			}
			missing = append(missing, gone{strings.ToLower(it.ID), single})
		}
		for _, p := range it.Parts {
			if !p.Listed {
				missing = append(missing, gone{p.id, !strings.Contains(p.id, "/"+typeDisk+"/")}) // not the disks of nodes
			}
		}
	}
	if len(missing) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, deletedTimeout)
	defer cancel()
	now := s.now()
	before := s.cache.loadDeleted(subscription)
	recent, err := s.backend.Deletions(ctx, subscription)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bgm: recent deletions could not be read: %v\n", err)
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, deletedAtOnce)
		found = map[string]deletion{} // what exists again is dropped with it
		fails error
	)
	for _, g := range missing {
		d := before[g.id]
		if at := recent[g.id]; at.After(d.At) {
			d.At = at
		}
		known := !d.First.IsZero()
		if !known {
			d.First = now
		}
		if g.single || !d.At.IsZero() {
			mu.Lock()
			found[g.id] = d
			mu.Unlock()
		}
		if !d.At.IsZero() || !g.single || known && now.Sub(d.First) > askAgainFor {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			at, err := s.backend.Deleted(ctx, g.id, now.Add(-logKeeps+time.Hour), now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fails = errors.Join(fails, err)
				delete(found, g.id) // not answered: asked again with the next reading
				return
			}
			d.At = at
			found[g.id] = d
		})
	}
	wg.Wait()
	if fails != nil {
		fmt.Fprintf(os.Stderr, "bgm: some deletions could not be read: %v\n", fails)
	}
	sc.mu.Lock()
	sc.deleted = found
	sc.mu.Unlock()
	if err := s.cache.saveDeleted(subscription, found); err != nil {
		fmt.Fprintf(os.Stderr, "bgm: the dates of deletions are not kept: %v\n", err)
	}
}

// markDeleted writes the dates into a view.
func markDeleted(items []*Item, deleted map[string]deletion) {
	at := func(id string, listed bool) *time.Time {
		if d := deleted[id]; !listed && !d.At.IsZero() {
			return &d.At
		}
		return nil
	}
	for _, it := range items {
		it.Deleted = at(strings.ToLower(it.ID), it.Listed)
		for _, p := range it.Parts {
			p.Deleted = at(p.id, p.Listed)
		}
	}
}
