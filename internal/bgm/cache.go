package bgm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Costs are kept on disk (names of resources and amounts, 0600): a finished month does not change, and the
// quota for reading costs is shared by everyone in the tenant.

const (
	// Charges still arrive for a few days after a month ends.
	settledAfter = 5 * 24 * time.Hour
	// Azure refreshes costs every few hours and asks to read them about once a day.
	freshFor = 24 * time.Hour
	// Refresh reads a month again unless it was read just now.
	refreshAfter = 15 * time.Minute
)

type savedMonth struct {
	Fetched time.Time `json:"fetched"`
	MonthCost
}

// cache keeps nothing when dir is empty.
type cache struct{ dir string }

func (c cache) path(subscription string, first time.Time) string {
	return filepath.Join(c.dir, subscription, first.Format("2006-01")+".json")
}

func (c cache) load(subscription string, first time.Time) *savedMonth {
	if c.dir == "" {
		return nil
	}
	data, err := os.ReadFile(c.path(subscription, first))
	if err != nil {
		return nil
	}
	var m savedMonth
	if json.Unmarshal(data, &m) != nil || m.Fetched.IsZero() {
		return nil
	}
	return &m
}

func (c cache) save(subscription string, first time.Time, m savedMonth) error {
	if c.dir == "" {
		return nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeFile(c.path(subscription, first), data)
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// usable: the month was read after it had settled, or recently enough.
func (m *savedMonth) usable(first, now time.Time, refresh bool) bool {
	if m == nil {
		return false
	}
	if m.Fetched.After(first.AddDate(0, 1, 0).Add(settledAfter)) {
		return true
	}
	age := freshFor
	if refresh {
		age = refreshAfter
	}
	return now.Sub(m.Fetched) < age
}
