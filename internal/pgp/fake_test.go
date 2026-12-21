package pgp

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

// fakeServer is a PostgreSQL server in memory: roles with their password, databases.
type fakeServer struct {
	mu        sync.Mutex
	version   int
	adminPass string
	roles     map[string]string // role -> password ("" unknown/kept)
	dbs       map[string]bool
	calls     []string
	walLevel  string
	failOn    string // a call name that fails
	onStep    func(call string)
}

func newFakeServer() *fakeServer {
	return &fakeServer{version: 180000, adminPass: "admin-pw", roles: map[string]string{}, dbs: map[string]bool{"postgres": true}, walLevel: "replica"}
}

func (f *fakeServer) record(call string) error {
	f.calls = append(f.calls, call)
	if f.onStep != nil {
		f.onStep(call)
	}
	if f.failOn != "" && strings.HasPrefix(call, f.failOn) {
		return errors.New("boom: " + call)
	}
	return nil
}

// checkVerifier returns the password a SCRAM verifier was made from, when it is one of candidates.
func checkVerifier(v, pw string) bool {
	if !strings.HasPrefix(v, "SCRAM-SHA-256$") {
		return v == pw
	}
	rest := strings.TrimPrefix(v, "SCRAM-SHA-256$")
	iterSalt, keys, _ := strings.Cut(rest, "$")
	iterS, saltB64, _ := strings.Cut(iterSalt, ":")
	storedB64, _, _ := strings.Cut(keys, ":")
	iter, _ := strconv.Atoi(iterS)
	salt, _ := base64.StdEncoding.DecodeString(saltB64)
	salted, _ := pbkdf2.Key(sha256.New, pw, salt, iter, 32)
	h := hmac.New(sha256.New, salted)
	h.Write([]byte("Client Key"))
	stored := sha256.Sum256(h.Sum(nil))
	return base64.StdEncoding.EncodeToString(stored[:]) == storedB64
}

func (f *fakeServer) Admin(_ context.Context, c ConnInfo) (Admin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Password != f.adminPass {
		return nil, errors.New("password authentication failed for user " + c.User)
	}
	return &fakeAdmin{f: f}, nil
}

func (f *fakeServer) Login(_ context.Context, c ConnInfo) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.roles[c.User]
	if !ok || v == "" || !checkVerifier(v, c.Password) {
		return errors.New("password authentication failed for user " + c.User)
	}
	if !f.dbs[c.Database] {
		return fmt.Errorf("database %q does not exist", c.Database)
	}
	return nil
}

type fakeAdmin struct{ f *fakeServer }

func (a *fakeAdmin) Close() {}

func (a *fakeAdmin) Preflight(context.Context) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	if a.f.version < MinServerVersion {
		return errors.New("PostgreSQL 16 or newer is required")
	}
	return a.f.record("preflight")
}

func (a *fakeAdmin) RoleExists(_ context.Context, role string) (bool, error) {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	_, ok := a.f.roles[role]
	return ok, nil
}

func (a *fakeAdmin) DatabaseExists(_ context.Context, db string) (bool, error) {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	return a.f.dbs[db], nil
}

func (a *fakeAdmin) setRole(role, verifier string) {
	if verifier != "" {
		a.f.roles[role] = verifier
	} else if _, ok := a.f.roles[role]; !ok {
		a.f.roles[role] = ""
	}
}

func (a *fakeAdmin) Setting(_ context.Context, name string) (string, error) {
	if name == "wal_level" {
		return a.f.walLevel, nil
	}
	return "", errors.New("unknown setting " + name)
}

func (a *fakeAdmin) EnsureServerRole(_ context.Context, r shared.ServerRole, verifier string) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	call := "server-role " + r.Role
	if len(r.Attributes) > 0 {
		call += " " + strings.Join(r.Attributes, ",")
	}
	if err := a.f.record(call); err != nil {
		return err
	}
	a.setRole(r.Role, verifier)
	return nil
}

func (a *fakeAdmin) GrantDB(_ context.Context, db, grantee string, privileges []string) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	return a.f.record("grant " + db + " " + grantee + " " + strings.Join(privileges, ","))
}

func (a *fakeAdmin) EnsureService(_ context.Context, role, verifier string) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	if err := a.f.record("service " + role); err != nil {
		return err
	}
	a.setRole(role, verifier)
	a.f.dbs[role] = true
	return nil
}

func (a *fakeAdmin) SetupServiceDB(_ context.Context, role string) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	return a.f.record("schema " + role)
}

// fakeVault is Key Vault in memory.
type fakeVault struct {
	mu      sync.Mutex
	secrets map[string]map[string]string // vault -> name -> value
	failSet string
	lists   int
}

func newFakeVault() *fakeVault { return &fakeVault{secrets: map[string]map[string]string{}} }

func (v *fakeVault) put(vault, name, value string) {
	if v.secrets[vault] == nil {
		v.secrets[vault] = map[string]string{}
	}
	v.secrets[vault][name] = value
}

func (v *fakeVault) Names(vault string, _ bool) (float64, map[string]bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lists++
	out := map[string]bool{}
	for n := range v.secrets[vault] {
		out[n] = true
	}
	return 1, out, nil
}

func (v *fakeVault) Get(vault, name string) (string, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	val, ok := v.secrets[vault][name]
	return val, ok, nil
}

func (v *fakeVault) Set(vault, name, value string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.failSet != "" && strings.Contains(name, v.failSet) {
		return false, errors.New("Forbidden: no set permission")
	}
	if cur, ok := v.secrets[vault][name]; ok && cur == value {
		return false, nil
	}
	v.put(vault, name, value)
	return true, nil
}

func (v *fakeVault) Forget(string) {}
