package saved

import (
	"errors"
	"os"
	"testing"
)

// TestRealKeychain uses the login keychain of this Mac. It runs only with PGP_TEST_KEYCHAIN=1, so CI and
// a plain go test never touch it.
func TestRealKeychain(t *testing.T) {
	if os.Getenv("PGP_TEST_KEYCHAIN") != "1" {
		t.Skip("set PGP_TEST_KEYCHAIN=1 to use the real macOS Keychain")
	}
	s, err := New(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind() != KindKeychain {
		t.Fatalf("kind %s: %s", s.Kind(), s.Status().Note)
	}
	e := Entry{Env: "gotest", User: "pgadmin", Host: "pg.example.invalid", Port: 5432}
	key := Key(e.Env, e.User, e.Host, e.Port)
	t.Cleanup(func() { _ = s.Delete(key) })
	pw := "p'w \"with\" $pecial;chars ü"
	if err := s.Put(e, pw); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Get(key); err != nil || v != pw {
		t.Fatalf("%q %v", v, err)
	}
	if err := s.Delete(key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(key); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
