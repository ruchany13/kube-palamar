package pgp

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// memRing is a keychain in memory.
type memRing struct {
	mu    sync.Mutex
	items map[string]string
}

func (r *memRing) Set(s, u, p string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[s+"|"+u] = p
	return nil
}

func (r *memRing) Get(s, u string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.items[s+"|"+u]
	if !ok {
		return "", saved.ErrNotFound
	}
	return v, nil
}

func (r *memRing) Delete(s, u string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, s+"|"+u)
	return nil
}

func savedStore(t *testing.T, mode string) (*saved.Store, *memRing) {
	t.Helper()
	ring := &memRing{items: map[string]string{}}
	st, err := saved.New(saved.Options{Mode: mode, Dir: filepath.Join(t.TempDir(), "pgp"), Ring: ring,
		KDF: saved.KDF{Time: 1, Memory: 64, Threads: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return st, ring
}

const testKey = "test/postgres@pg-test.example.internal:5432"

func TestRunRemembersThenUsesSavedPassword(t *testing.T) {
	inv := inventory(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	srv := newFakeServer()
	m := NewManager(srv, nil, "")
	st, ring := savedStore(t, saved.ModeAuto)
	m.Saved = st

	// Saved mode with nothing saved: a clear error, nothing touched.
	j := runPlan(t, m, inv, Params{Env: "test", Scope: "infra", AdminMode: ModeSaved}, "")
	if j.Status != "failed" || !strings.Contains(lines(j), "No admin password is saved for "+testKey) {
		t.Fatalf("%s\n%s", j.Status, lines(j))
	}

	// A wrong typed password is not saved.
	j = runPlan(t, m, inv, Params{Env: "test", Scope: "infra", AdminMode: ModeManual, Remember: true}, "wrong")
	if j.Status != "failed" || len(st.Status().Entries) != 0 {
		t.Fatalf("%s %v", j.Status, st.Status())
	}

	j = runPlan(t, m, inv, Params{Env: "test", Scope: "infra", AdminMode: ModeManual, Remember: true}, "admin-pw")
	if j.Status != "ok" || !strings.Contains(lines(j), "Admin password saved in the OS keychain as "+testKey) {
		t.Fatalf("%s\n%s", j.Status, lines(j))
	}
	if ring.items[saved.Service+"|"+testKey] != "admin-pw" {
		t.Fatal(ring.items)
	}
	if strings.Contains(lines(j), "admin-pw") {
		t.Fatal("password in the log")
	}

	j = runPlan(t, m, inv, Params{Env: "test", Scope: "infra", AdminMode: ModeSaved}, "")
	if j.Status != "ok" || !strings.Contains(lines(j), "saved on this computer ("+testKey+")") {
		t.Fatalf("%s\n%s", j.Status, lines(j))
	}
}

func TestRememberOnlyInManualMode(t *testing.T) {
	inv := inventory(t, pgpYAML)
	pl, err := Params{Env: "test", Scope: "infra", AdminMode: ModeVault, Remember: true}.Validate(inv)
	if err != nil || pl.Params.Remember {
		t.Fatal(err, pl.Params)
	}
	if _, err := (Params{Env: "test", Scope: "infra", AdminMode: "plain"}).Validate(inv); err == nil {
		t.Fatal("bad mode accepted")
	}
}

func TestAPISavedPasswords(t *testing.T) {
	src, _ := source(t, strings.Replace(pgpYAML, "key_vault: true", "key_vault: false", 1))
	m := NewManager(newFakeServer(), nil, "")
	st, _ := savedStore(t, saved.KindFile)
	m.Saved = st
	c := client{t, NewServer(src, m, []string{"127.0.0.1"})}

	code, s := c.do("GET", "/api/saved", nil)
	if code != 200 || s["store"] != "file" || s["locked"] != true || s["file_exists"] != false {
		t.Fatalf("%d %v", code, s)
	}
	// Locked: remembering fails without failing the check.
	code, db := c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "manual", "password": "admin-pw", "remember": true})
	if code != 200 || !strings.Contains(strings.Join(anyStrings(db["notes"]), " "), "not saved: The saved passwords are locked") {
		t.Fatalf("%d %v", code, db)
	}
	if code, _ := c.do("POST", "/api/saved/unlock", map[string]any{"master": ""}); code != http.StatusUnprocessableEntity {
		t.Fatal(code)
	}
	if code, s = c.do("POST", "/api/saved/unlock", map[string]any{"master": "correct horse"}); code != 200 || s["locked"] != false {
		t.Fatalf("%d %v", code, s)
	}
	code, db = c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "manual", "password": "admin-pw", "remember": true})
	if code != 200 || !strings.Contains(strings.Join(anyStrings(db["notes"]), " "), "saved in the encrypted file") {
		t.Fatalf("%d %v", code, db)
	}
	if code, db = c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "saved"}); code != 200 {
		t.Fatalf("%d %v", code, db)
	}
	_, s = c.do("GET", "/api/saved", nil)
	entries := s["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["key"] != testKey {
		t.Fatalf("%v", s)
	}
	for k := range entries[0].(map[string]any) {
		if strings.Contains(strings.ToLower(k), "password") {
			t.Fatal("password field in the list:", k)
		}
	}

	c.do("POST", "/api/saved/lock", nil)
	if code, db = c.do("POST", "/api/db-status", map[string]any{"env": "test", "admin_mode": "saved"}); code != 400 || !strings.Contains(db["detail"].(string), "locked") {
		t.Fatalf("%d %v", code, db)
	}
	if code, _ := c.do("POST", "/api/saved/unlock", map[string]any{"master": "wrong horse"}); code != http.StatusUnprocessableEntity {
		t.Fatal(code)
	}
	if code, _ := c.do("DELETE", "/api/saved?key="+url.QueryEscape(testKey), nil); code != http.StatusConflict {
		t.Fatal("delete while locked:", code)
	}
	if code, _ := c.do("DELETE", "/api/saved?key=bogus", nil); code != 400 {
		t.Fatal(code)
	}
	c.do("POST", "/api/saved/unlock", map[string]any{"master": "correct horse"})
	if code, s = c.do("DELETE", "/api/saved?key="+url.QueryEscape(testKey), nil); code != 200 || len(s["entries"].([]any)) != 0 {
		t.Fatalf("%d %v", code, s)
	}
	if code, s = c.do("DELETE", "/api/saved?all=1", nil); code != 200 || s["file_exists"] != false {
		t.Fatalf("%d %v", code, s)
	}
}

func TestAPISavedOff(t *testing.T) {
	c, _, _, _ := newAPI(t, pgpYAML)
	if code, _ := c.do("GET", "/api/saved", nil); code != http.StatusNotImplemented {
		t.Fatal(code)
	}
}

func anyStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
