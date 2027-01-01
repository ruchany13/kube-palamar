package pgp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
)

// A run provisions its steps one after another in the server process. Stopping takes effect between
// steps, never inside one: a role's password is never changed in the database without the new value
// reaching Key Vault (or the Credentials panel). Shutting the server down asks the run to stop the same way
// and waits for the current step.

const (
	maxJobs  = 30
	maxLines = 50_000
	stepTime = 5 * time.Minute
	// CredentialTTL is how long generated connection strings stay readable in the UI after a run.
	CredentialTTL = 15 * time.Minute
)

// StepState is a step's progress: pending | running | ok | error | stopped | not_run.
type StepState struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Error  string `json:"error"`
	// Rotate: the error is about the stored password; running again with this role rotated fixes it.
	Rotate string `json:"rotate,omitempty"`
}

// Credential is a generated connection string (or password) that did not go to Key Vault. It lives only
// in memory, until it is cleared or CredentialTTL after the run.
type Credential struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Value string `json:"value"`
}

// Job is one run.
type Job struct {
	mu            sync.Mutex
	ID            string
	Params        Params
	Prod          bool
	Command       string
	Started       time.Time
	Ended         time.Time
	Status        string // running | ok | failed | stopped
	ExitCode      *int
	StopRequested bool
	LogPath       string
	lines         []string
	steps         []StepState
	creds         []Credential
	credsCleared  bool
	done          chan struct{}
	log           *os.File
}

func unix(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return float64(t.UnixNano()) / 1e9
}

// Summary is the job list entry.
func (j *Job) Summary() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.summary()
}

func (j *Job) summary() map[string]any {
	counts := map[string]int{}
	for _, s := range j.steps {
		counts[s.Status]++
	}
	p := j.Params
	return map[string]any{"id": j.ID, "product": p.Product, "env": p.Env, "server": p.Server, "scope": p.Scope,
		"services": p.Services, "instances": p.Instances, "server_roles": p.ServerRoles,
		"rotate": p.Rotate, "prod": j.Prod, "status": j.Status, "exit_code": j.ExitCode, "started": unix(j.Started),
		"ended": unix(j.Ended), "stop_requested": j.StopRequested, "counts": counts, "command": j.Command,
		"credentials": len(j.creds)}
}

// Detail is the job with its steps and the log lines from since on.
func (j *Job) Detail(since int) map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.summary()
	if since > len(j.lines) || since < 0 {
		since = len(j.lines)
	}
	out["steps"] = append([]StepState{}, j.steps...)
	out["lines"] = append([]string{}, j.lines[since:]...)
	out["next"] = len(j.lines)
	out["log_path"] = j.LogPath
	out["params"] = j.Params
	out["credentials_cleared"] = j.credsCleared
	return out
}

func (j *Job) line(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, l := range strings.Split(text, "\n") {
		if len(j.lines) < maxLines {
			j.lines = append(j.lines, l)
		}
		if j.log != nil {
			_, _ = j.log.WriteString(l + "\n")
		}
	}
}

func (j *Job) setStep(i int, status, msg, rotate string) {
	j.mu.Lock()
	j.steps[i].Status, j.steps[i].Error, j.steps[i].Rotate = status, msg, rotate
	j.mu.Unlock()
}

func (j *Job) stopping() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.StopRequested
}

func (j *Job) addCredential(c Credential) {
	j.mu.Lock()
	j.creds = append(j.creds, c)
	j.mu.Unlock()
}

// Credentials returns the generated values that did not go to Key Vault.
func (j *Job) Credentials() []Credential {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]Credential{}, j.creds...)
}

// ClearCredentials forgets them.
func (j *Job) ClearCredentials() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.creds) > 0 {
		j.credsCleared = true
	}
	for i := range j.creds {
		j.creds[i].Value = ""
	}
	j.creds = nil
}

// Done is closed when the run ends.
func (j *Job) Done() <-chan struct{} { return j.done }

// Manager runs one job at a time and keeps the last ones.
type Manager struct {
	Dialer Dialer
	Vault  Vault        // nil: Key Vault is not available
	Vaults VaultLister  // nil: the vaults cannot be listed
	Saved  *saved.Store // nil: passwords cannot be saved on this computer
	Dir    string
	TTL    time.Duration
	mu     sync.Mutex
	jobs   []*Job
}

// NewManager stores job logs (never secrets) in dir.
func NewManager(d Dialer, v Vault, dir string) *Manager {
	return &Manager{Dialer: d, Vault: v, Dir: dir, TTL: CredentialTTL}
}

var errBusy = errors.New("Another run is in progress; wait for it or stop it.")

// Running returns the running job, if any.
func (m *Manager) Running() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.Summary()["status"] == "running" {
			return j
		}
	}
	return nil
}

// Get returns a job by id.
func (m *Manager) Get(id string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id {
			return j, true
		}
	}
	return nil, false
}

// List returns the jobs, newest first.
func (m *Manager) List() []map[string]any {
	m.mu.Lock()
	jobs := append([]*Job{}, m.jobs...)
	m.mu.Unlock()
	out := []map[string]any{}
	for i := len(jobs) - 1; i >= 0; i-- {
		out = append(out, jobs[i].Summary())
	}
	return out
}

// Stop asks the running job to stop after its current step.
func (m *Manager) Stop(id string) (*Job, error) {
	j, ok := m.Get(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.Status != "running" {
		return nil, errors.New("The run is not running.")
	}
	j.StopRequested = true
	return j, nil
}

// Drain asks a running job to stop and waits for its current step (at most timeout).
func (m *Manager) Drain(timeout time.Duration) {
	j := m.Running()
	if j == nil {
		return
	}
	_, _ = m.Stop(j.ID)
	fmt.Fprintf(os.Stderr, "Waiting for the current step of run %s to finish…\n", j.ID)
	select {
	case <-j.done:
	case <-time.After(timeout):
	}
}

func newID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b)
}

// Start begins a run of plan. password is the typed admin password (manual mode); it is held by the
// run only and dropped when it ends.
func (m *Manager) Start(plan *Plan, inv *Inventory, password string) (*Job, error) {
	if plan.Params.AdminMode == ModeManual && password == "" {
		return nil, errors.New("The admin password is empty.")
	}
	if inv.KeyVault && m.Vault == nil {
		return nil, errors.New("Key Vault is on but not available.")
	}
	m.mu.Lock()
	for _, j := range m.jobs {
		if j.Summary()["status"] == "running" {
			m.mu.Unlock()
			return nil, errBusy
		}
	}
	j := &Job{ID: newID(), Params: plan.Params, Prod: plan.Env.Prod, Command: plan.Summary(),
		Started: time.Now(), Status: "running", done: make(chan struct{})}
	for _, s := range plan.Steps {
		j.steps = append(j.steps, StepState{Name: s.Name, Kind: s.Kind, Status: "pending"})
	}
	if m.Dir != "" {
		if err := os.MkdirAll(m.Dir, 0o700); err == nil {
			_ = os.Chmod(m.Dir, 0o700)
			j.LogPath = filepath.Join(m.Dir, j.ID+".log")
			if f, err := os.OpenFile(j.LogPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
				j.log = f
			}
		}
	}
	m.jobs = append(m.jobs, j)
	m.trim()
	m.mu.Unlock()
	if inv.KeyVault {
		m.Vault.Forget(plan.Env.Vault) // the status must be read again after a run writes secrets
		m.Vault.Forget(plan.ServerVault())
	}
	go m.run(j, plan, inv, password)
	return j, nil
}

// trim drops the oldest finished jobs beyond maxJobs (m.mu held).
func (m *Manager) trim() {
	for len(m.jobs) > maxJobs {
		old := m.jobs[0]
		if old.Summary()["status"] == "running" {
			return
		}
		m.jobs = m.jobs[1:]
		if old.LogPath != "" {
			_ = os.Remove(old.LogPath)
		}
	}
}

func (m *Manager) finish(j *Job, code int) {
	j.mu.Lock()
	j.ExitCode = &code
	j.Ended = time.Now()
	stopped := false
	for i := range j.steps {
		switch j.steps[i].Status {
		case "pending", "running":
			j.steps[i].Status = "not_run"
		case "stopped":
			stopped = true
		}
	}
	switch {
	case code == 0:
		j.Status = "ok"
	case j.StopRequested && stopped:
		j.Status = "stopped"
	default:
		j.Status = "failed"
	}
	if j.log != nil {
		_ = j.log.Close()
		j.log = nil
	}
	hasCreds := len(j.creds) > 0
	j.mu.Unlock()
	if hasCreds {
		time.AfterFunc(m.TTL, j.ClearCredentials)
	}
	close(j.done)
}

// runner is one run's state.
type runner struct {
	m     *Manager
	j     *Job
	plan  *Plan
	inv   *Inventory
	admin Admin
	pw    string // admin password
}

type stepError struct {
	msg    string
	rotate string
}

func (e *stepError) Error() string { return e.msg }

func failf(format string, a ...any) error { return &stepError{msg: fmt.Sprintf(format, a...)} }

func (m *Manager) run(j *Job, plan *Plan, inv *Inventory, password string) {
	r := &runner{m: m, j: j, plan: plan, inv: inv}
	code := r.main(password)
	m.finish(j, code)
}

func vaultMsg(err error) string { return keyvault.Message(err) }

func (r *runner) main(password string) int {
	j, srv, p := r.j, r.plan.Server, r.plan.Params
	for _, l := range strings.Split(r.plan.Text(r.inv), "\n") {
		j.line("%s", l)
	}
	j.line("")
	pw, err := r.adminPassword(password)
	if err != nil {
		j.line("ERROR: %s", err.Error())
		return 1
	}
	r.pw = pw
	ctx, cancel := context.WithTimeout(context.Background(), stepTime)
	admin, err := r.m.Dialer.Admin(ctx, r.adminInfo("postgres"))
	if err == nil {
		err = admin.Preflight(ctx)
		if err != nil {
			admin.Close()
		}
	}
	cancel()
	if err != nil {
		j.line("ERROR: preflight failed (%s@%s:%d): %v", p.AdminUser, srv.AdminHost, srv.AdminPort, err)
		return 1
	}
	r.admin = admin
	defer admin.Close()
	r.remember(func(format string, a ...any) { j.line(format, a...) })
	// Service databases get privileges for the server roles that cover them, so those roles must exist
	// (or be made earlier in this run).
	made := map[string]bool{}
	for _, st := range r.plan.Steps {
		if st.Kind == KindServerRole {
			made[st.ServerRole] = true
		}
	}
	checked := map[string]bool{}
	for _, st := range r.plan.Steps {
		if st.Kind != KindService {
			continue
		}
		for _, sr := range r.plan.covering(st.Base) {
			if made[sr.Name] || checked[sr.Name] {
				continue
			}
			checked[sr.Name] = true
			ctx, cancel := context.WithTimeout(context.Background(), stepTime)
			ok, err := admin.RoleExists(ctx, sr.Role)
			cancel()
			if err != nil {
				j.line("ERROR: role check: %v", err)
				return 1
			}
			if !ok {
				j.line("ERROR: the %s server role (%s) is missing on %s; run the infra (or all) scope first.", sr.Name, sr.Role, srv.Name)
				return 1
			}
		}
	}

	var results []string
	code := 0
	for i, st := range r.plan.Steps {
		if j.stopping() {
			for k := i; k < len(r.plan.Steps); k++ {
				j.setStep(k, "stopped", "", "")
				j.line("■ %s stopped", r.plan.Steps[k].Name)
				results = append(results, "■ "+r.plan.Steps[k].Name+" stopped")
			}
			code = 1
			break
		}
		j.setStep(i, "running", "", "")
		j.line("▸ %s", st.Name)
		ctx, cancel := context.WithTimeout(context.Background(), stepTime)
		err := r.step(ctx, st)
		cancel()
		if err == nil {
			j.setStep(i, "ok", "", "")
			j.line("✔ %s done", st.Name)
			results = append(results, "✔ "+st.Name)
			continue
		}
		var se *stepError
		rotate := ""
		if errors.As(err, &se) {
			rotate = se.rotate
		}
		j.setStep(i, "error", err.Error(), rotate)
		j.line("✗ %s: %s", st.Name, err.Error())
		results = append(results, "✗ "+st.Name+" error: "+err.Error())
		code = 1
		break
	}
	j.line("")
	j.line("Summary (%s/%s on %s):", r.plan.Product.Name, r.plan.Env.Name, srv.Name)
	for _, l := range results {
		j.line("  %s", l)
	}
	return code
}

func (r *runner) adminInfo(db string) ConnInfo {
	e := r.plan.Server
	return ConnInfo{Host: e.AdminHost, Port: e.AdminPort, User: r.plan.Params.AdminUser, Password: r.pw,
		Database: db, SSLMode: r.inv.SSLMode}
}

func (r *runner) login(ctx context.Context, role, pw, db string) error {
	info := r.adminInfo(db)
	info.User, info.Password = role, pw
	return r.m.Dialer.Login(ctx, info)
}

// password returns the step's password: a new one when the role is new or rotated, else the one in Key
// Vault (checked by logging in). Without Key Vault an existing password is unknown and kept ("").
func (r *runner) password(ctx context.Context, st Step, verifyDB string, t target, inConnString bool) (string, bool, error) {
	kvName := t.name
	exists, err := r.admin.RoleExists(ctx, st.Role)
	if err != nil {
		return "", false, failf("role check: %v", err)
	}
	if !exists || r.plan.Rotates(st) {
		r.j.line("    new password generated for %s", st.Role)
		return NewPassword(), true, nil
	}
	if !r.inv.KeyVault {
		return "", false, nil
	}
	v, found, err := r.m.Vault.Get(t.vault, kvName)
	if err != nil {
		return "", false, failf("could not read Key Vault (%s): %s", kvName, vaultMsg(err))
	}
	if !found {
		return "", false, &stepError{rotate: st.Role,
			msg: fmt.Sprintf("role %s exists but Key Vault has no %s; rotate %s to give it a new password on purpose", st.Role, kvName, st.Role)}
	}
	if inConnString {
		v, _ = ConnPassword(v)
	}
	if v == "" {
		return "", false, &stepError{rotate: st.Role, msg: fmt.Sprintf("the password in Key Vault is empty or unreadable (%s)", kvName)}
	}
	if err := r.login(ctx, st.Role, v, verifyDB); err != nil {
		return "", false, &stepError{rotate: st.Role,
			msg: fmt.Sprintf("%s could not log in with the Key Vault password; nothing was changed (%v)", st.Role, err)}
	}
	return v, false, nil
}

func (r *runner) step(ctx context.Context, st Step) error {
	targets := r.plan.targets(r.inv, st)
	verifyDB := "postgres"
	isRole := st.Kind == KindServerRole
	if !isRole {
		ok, err := r.admin.DatabaseExists(ctx, st.Role)
		if err != nil {
			return failf("database check: %v", err)
		}
		if ok {
			verifyDB = st.Role
		}
	}
	pw, isNew, err := r.password(ctx, st, verifyDB, targets[0], !isRole)
	if err != nil {
		return err
	}
	verifier := ""
	if pw != "" {
		verifier = Verifier(pw)
	}
	if isRole {
		if err := r.serverRole(ctx, r.plan.role(st.ServerRole), verifier); err != nil {
			return err
		}
	} else {
		if err := r.admin.EnsureService(ctx, st.Role, verifier); err != nil {
			return failf("role and database: %v", err)
		}
		if err := r.admin.SetupServiceDB(ctx, st.Role); err != nil {
			return failf("schema grants in %s: %v", st.Role, err)
		}
		for _, sr := range r.plan.covering(st.Base) {
			if err := r.admin.GrantDB(ctx, st.Role, sr.Role, sr.DBPrivileges); err != nil {
				return failf("%s privileges in %s: %v", sr.Name, st.Role, err)
			}
			r.j.line("    %s (%s): %s", sr.Name, sr.Role, strings.Join(sr.DBPrivileges, ", "))
		}
	}
	if pw == "" {
		r.j.line("    %s exists; its password is kept (Key Vault is off, so it is not known here). Rotate %s to get a connection string.", st.Role, st.Role)
		return nil
	}
	loginDB := st.Role
	if isRole {
		loginDB = "postgres"
	}
	if err := r.login(ctx, st.Role, pw, loginDB); err != nil {
		if isNew {
			r.keep(st, targets, pw)
		}
		return failf("could not log in as %s with the new password: %v", st.Role, err)
	}
	for i, t := range targets {
		value := t.value(pw)
		if !r.inv.KeyVault {
			r.j.addCredential(Credential{Name: t.name, Role: st.Role, Value: value})
			r.j.line("    %s: shown once under Credentials", t.name)
			continue
		}
		changed, err := r.m.Vault.Set(t.vault, t.name, value)
		if err != nil {
			if isNew {
				r.keep(st, targets[i:], pw)
				return failf("Key Vault write failed (%s): %s; the new values are shown once under Credentials", t.name, vaultMsg(err))
			}
			return failf("Key Vault write failed (%s): %s", t.name, vaultMsg(err))
		}
		if changed {
			r.j.line("    Key Vault: %s", t.name)
		} else {
			r.j.line("    Key Vault: %s (unchanged)", t.name)
		}
	}
	return nil
}

// serverRole makes a server role and gives it its privileges in the service databases already on the
// server, whichever product they belong to.
func (r *runner) serverRole(ctx context.Context, sr ServerRole, verifier string) error {
	if slices.Contains(sr.Attributes, "replication") {
		if lvl, err := r.admin.Setting(ctx, "wal_level"); err == nil && lvl != "logical" {
			r.j.line("    WARNING: wal_level is %s; logical replication (CDC) needs wal_level = logical, a server parameter pgp does not change.", lvl)
		}
	}
	if err := r.admin.EnsureServerRole(ctx, sr.ServerRole, verifier); err != nil {
		return failf("%s: %v", sr.Role, err)
	}
	n := 0
	for _, d := range r.inv.ServerDatabases(r.plan.Server.Name) {
		if !sr.Covers(d.Role) {
			continue
		}
		ok, err := r.admin.DatabaseExists(ctx, d.DB)
		if err != nil {
			return failf("database check: %v", err)
		}
		if !ok {
			continue
		}
		if err := r.admin.GrantDB(ctx, d.DB, sr.Role, sr.DBPrivileges); err != nil {
			return failf("privileges in %s: %v", d.DB, err)
		}
		n++
	}
	if len(sr.DBPrivileges) > 0 {
		r.j.line("    %s in %d existing database(s)", strings.Join(sr.DBPrivileges, ", "), n)
	}
	return nil
}

// keep puts values that could not be stored into the Credentials panel, so a new password is not lost.
func (r *runner) keep(st Step, targets []target, pw string) {
	for _, t := range targets {
		r.j.addCredential(Credential{Name: t.name, Role: st.Role, Value: t.value(pw)})
	}
}
