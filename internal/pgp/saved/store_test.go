package saved

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRing is a keychain in memory; err makes every call fail (a locked or missing keychain).
type fakeRing struct {
	mu    sync.Mutex
	items map[string]string
	err   error
}

func (f *fakeRing) Set(s, u, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if f.items == nil {
		f.items = map[string]string{}
	}
	f.items[s+"|"+u] = p
	return nil
}

func (f *fakeRing) Get(s, u string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	v, ok := f.items[s+"|"+u]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (f *fakeRing) Delete(s, u string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if _, ok := f.items[s+"|"+u]; !ok {
		return ErrNotFound
	}
	delete(f.items, s+"|"+u)
	return nil
}

var fastKDF = KDF{Time: 1, Memory: 64, Threads: 1}

func newStore(t *testing.T, o Options) *Store {
	t.Helper()
	if o.Dir == "" {
		o.Dir = filepath.Join(t.TempDir(), "pgp")
	}
	o.KDF = fastKDF
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var entry = Entry{Env: "test", User: "pgadmin", Host: "pg-test.example.internal", Port: 5432}

func TestKey(t *testing.T) {
	k := Key("test", "pgadmin", "pg-test.example.internal", 5432)
	if k != "test/pgadmin@pg-test.example.internal:5432" || !ValidKey(k) {
		t.Fatal(k)
	}
	for _, bad := range []string{"", "x", "a/b@c", "../x@y:1", "a/b@c:1\n"} {
		if ValidKey(bad) {
			t.Error("valid:", bad)
		}
	}
}

func TestBadMode(t *testing.T) {
	if _, err := New(Options{Mode: "plain"}); err == nil {
		t.Fatal("plain accepted")
	}
}

func TestKeychainStore(t *testing.T) {
	ring := &fakeRing{}
	s := newStore(t, Options{Ring: ring})
	if s.Kind() != KindKeychain {
		t.Fatal(s.Kind())
	}
	if _, err := s.Get(Key(entry.Env, entry.User, entry.Host, entry.Port)); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Put(entry, "s3cret-pw"); err != nil {
		t.Fatal(err)
	}
	key := Key(entry.Env, entry.User, entry.Host, entry.Port)
	if v, err := s.Get(key); err != nil || v != "s3cret-pw" {
		t.Fatal(v, err)
	}
	if ring.items[Service+"|"+key] != "s3cret-pw" {
		t.Fatal(ring.items)
	}
	st := s.Status()
	if st.Store != KindKeychain || len(st.Entries) != 1 || st.Entries[0].Key != key || st.Entries[0].Saved.IsZero() {
		t.Fatalf("%+v", st)
	}
	// The index holds names only.
	if filepath.Base(s.index()) != "saved-keychain.json" {
		t.Fatal(s.index())
	}
	b, _ := os.ReadFile(s.index())
	if strings.Contains(string(b), "s3cret") {
		t.Fatal("password in the index")
	}
	if fi, _ := os.Stat(s.index()); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatal(fi.Mode())
	}
	if err := s.Delete(key); err != nil {
		t.Fatal(err)
	}
	if len(ring.items) != 0 || len(s.Status().Entries) != 0 {
		t.Fatal(ring.items)
	}
	// Deleting what is not there is fine.
	if err := s.Delete(key); err != nil {
		t.Fatal(err)
	}
	_ = s.Put(entry, "a")
	e2 := entry
	e2.Env = "prod"
	_ = s.Put(e2, "b")
	if err := s.DeleteAll(); err != nil {
		t.Fatal(err)
	}
	if len(ring.items) != 0 || len(s.Status().Entries) != 0 {
		t.Fatal(ring.items)
	}
}

func TestKeychainLockedOrDenied(t *testing.T) {
	ring := &fakeRing{}
	s := newStore(t, Options{Mode: KindKeychain, Ring: ring})
	ring.err = errors.New("User interaction is not allowed.")
	var ke *KeychainError
	if err := s.Put(entry, "pw"); !errors.As(err, &ke) || !strings.Contains(err.Error(), "locked") {
		t.Fatal(err)
	}
	if _, err := s.Get("test/pgadmin@h:1"); !errors.As(err, &ke) {
		t.Fatal(err)
	}
}

func TestAutoFallsBackToFile(t *testing.T) {
	s := newStore(t, Options{Ring: &fakeRing{err: errors.New("no D-Bus session")}})
	st := s.Status()
	if st.Store != KindFile || !st.Locked || st.FileExists || !strings.Contains(st.Note, "D-Bus") {
		t.Fatalf("%+v", st)
	}
}

func TestFileStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "pgp")
	s := newStore(t, Options{Mode: KindFile, Dir: dir})
	key := Key(entry.Env, entry.User, entry.Host, entry.Port)
	if err := s.Put(entry, "pw"); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if err := s.Unlock("short"); err == nil {
		t.Fatal("short master password accepted")
	}
	if err := s.Unlock("correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(entry, "s3cret-pw"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.File())
	if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatal(fi, err)
	}
	if di, _ := os.Stat(dir); runtime.GOOS != "windows" && di.Mode().Perm() != 0o700 {
		t.Fatal(di.Mode())
	}
	raw, _ := os.ReadFile(s.File())
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "pgadmin") {
		t.Fatal("plaintext in the file")
	}

	// A new process: locked until unlocked with the same master password.
	s2 := newStore(t, Options{Mode: KindFile, Dir: dir})
	if _, err := s2.Get(key); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if err := s2.Unlock("wrong horse"); !errors.Is(err, ErrWrongMaster) {
		t.Fatal(err)
	}
	if err := s2.Unlock("correct horse"); err != nil {
		t.Fatal(err)
	}
	if v, err := s2.Get(key); err != nil || v != "s3cret-pw" {
		t.Fatal(v, err)
	}
	s2.Lock()
	if _, err := s2.Get(key); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if st := s2.Status(); len(st.Entries) != 1 || !st.Locked {
		t.Fatalf("%+v", st)
	}

	// Delete needs the key; DeleteAll does not (a forgotten master password).
	if err := s2.Delete(key); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if err := s2.DeleteAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s2.File()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if st := s2.Status(); len(st.Entries) != 0 || st.FileExists {
		t.Fatalf("%+v", st)
	}
}

func TestFileTamperingIsDetected(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, Options{Mode: KindFile, Dir: dir})
	if err := s.Unlock("correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(entry, "pw"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.File())
	for _, at := range []int{len(fileMagic) + 2, headerLen - 1, headerLen + 3, len(raw) - 1} {
		b := append([]byte{}, raw...)
		b[at] ^= 0x01
		if err := os.WriteFile(s.File(), b, 0o600); err != nil {
			t.Fatal(err)
		}
		s2 := newStore(t, Options{Mode: KindFile, Dir: dir})
		if err := s2.Unlock("correct horse"); err == nil {
			t.Errorf("byte %d changed, still opened", at)
		}
	}
	if err := os.WriteFile(s.File(), raw[:headerLen], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newStore(t, Options{Mode: KindFile, Dir: dir}).Unlock("correct horse"); err == nil {
		t.Error("truncated file opened")
	}
}

func TestFileIdleLock(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := newStore(t, Options{Mode: KindFile, Idle: time.Hour, Now: clock})
	if err := s.Unlock("correct horse"); err != nil {
		t.Fatal(err)
	}
	_ = s.Put(entry, "pw")
	key := Key(entry.Env, entry.User, entry.Host, entry.Port)
	now = now.Add(59 * time.Minute)
	if _, err := s.Get(key); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Minute) // used a minute ago: still open
	if _, err := s.Get(key); err != nil {
		t.Fatal(err)
	}
	now = now.Add(61 * time.Minute)
	if _, err := s.Get(key); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if !s.Status().Locked {
		t.Fatal("not locked")
	}
}

func TestKeychainHasNoMaster(t *testing.T) {
	s := newStore(t, Options{Ring: &fakeRing{}})
	if err := s.Unlock("correct horse"); err == nil {
		t.Fatal("unlock on keychain")
	}
}

func TestStoresKeepTheirOwnNames(t *testing.T) {
	dir := t.TempDir()
	kc := newStore(t, Options{Dir: dir, Ring: &fakeRing{}})
	if err := kc.Put(entry, "pw"); err != nil {
		t.Fatal(err)
	}
	f := newStore(t, Options{Mode: KindFile, Dir: dir})
	if n := len(f.Status().Entries); n != 0 {
		t.Fatal("the file store lists keychain names:", n)
	}
}
