package pgp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/keyvault"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/internal/pgp/saved"
	"github.com/ruchany13/kube-palamar/web"
)

const (
	// APIHeader must be on every API request (see server.Secure).
	APIHeader = "X-PGP"
	// ConfirmHeader confirms a run: the environment's name on production, "yes" elsewhere.
	ConfirmHeader = "X-PGP-Confirm"
)

func invalid(format string, a ...any) error {
	return server.Errf(http.StatusUnprocessableEntity, format, a...)
}

// apiError maps errors to statuses: validation 422/400, Azure errors as Azure reports them.
func apiError(err error) error {
	if err == nil {
		return nil
	}
	var se *server.Error
	if errors.As(err, &se) {
		return err
	}
	var inv *shared.Invalid
	if errors.As(err, &inv) {
		return invalid("%s", inv.Msg)
	}
	return err
}

// Server is the pgp HTTP handler; Drain lets a running step finish when the server stops.
type Server struct {
	http.Handler
	Jobs *Manager
}

// Drain implements cli.Drainer.
func (s *Server) Drain(timeout time.Duration) { s.Jobs.Drain(timeout) }

type runBody struct {
	Params
	Password string `json:"password"`
}

// NewServer wires the pgp API and UI.
func NewServer(src *Source, jobs *Manager, hosts []string) *Server {
	mux := http.NewServeMux()
	h := func(pattern string, fallback int, f func(r *http.Request) (any, error)) {
		mux.Handle(pattern, server.Handler(fallback, func(r *http.Request) (any, error) {
			v, err := f(r)
			return v, apiError(err)
		}))
	}
	inventory := func() (*Inventory, error) {
		inv, err := src.Inventory()
		if err != nil {
			return nil, server.Errf(http.StatusUnprocessableEntity, "Settings: %v", err)
		}
		return inv, nil
	}
	plan := func(r *http.Request, body *runBody) (*Plan, *Inventory, error) {
		if err := server.Decode(r, body); err != nil {
			return nil, nil, err
		}
		inv, err := inventory()
		if err != nil {
			return nil, nil, err
		}
		pl, err := body.Params.Validate(inv)
		if err != nil {
			return nil, nil, server.BadRequest("%s", err.Error())
		}
		return pl, inv, nil
	}

	h("GET /api/inventory", http.StatusInternalServerError, func(*http.Request) (any, error) { return inventory() })

	// Which secrets exist in Key Vault: names and the enabled flag only, never values.
	h("GET /api/status", http.StatusBadGateway, func(r *http.Request) (any, error) {
		inv, err := inventory()
		if err != nil {
			return nil, err
		}
		e, ok := inv.Env(r.URL.Query().Get("env"))
		if !ok {
			return nil, server.NotFound("Unknown environment: %s.", r.URL.Query().Get("env"))
		}
		rows := []map[string]any{}
		expected := inv.ExpectedSecrets(e)
		if !inv.KeyVault || jobs.Vault == nil {
			for _, s := range expected {
				rows = append(rows, map[string]any{"service": s.Service, "cell": s.Cell, "kind": s.Kind, "name": s.Name, "db": s.DB, "state": "unknown"})
			}
			return map[string]any{"env": e.Name, "vault": nil, "key_vault": false, "fetched": nil, "rows": rows, "admin_secret": nil}, nil
		}
		at, names, err := jobs.Vault.Names(e.Vault, r.URL.Query().Get("refresh") == "true" || r.URL.Query().Get("refresh") == "1")
		if err != nil {
			return nil, keyvault.HTTPError(err)
		}
		for _, s := range expected {
			state := "missing"
			if enabled, ok := names[s.Name]; ok {
				state = map[bool]string{true: "present", false: "disabled"}[enabled]
			}
			rows = append(rows, map[string]any{"service": s.Service, "cell": s.Cell, "kind": s.Kind, "name": s.Name, "db": s.DB, "state": state})
		}
		_, adminExists := names[e.AdminSecret]
		return map[string]any{"env": e.Name, "vault": e.Vault, "key_vault": true, "fetched": at, "rows": rows,
			"admin_secret": map[string]any{"name": e.AdminSecret, "exists": adminExists}}, nil
	})

	// Which roles and databases exist on the server (needs the admin password; changes nothing).
	h("POST /api/db-status", http.StatusBadGateway, func(r *http.Request) (any, error) {
		var body runBody
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		inv, err := inventory()
		if err != nil {
			return nil, err
		}
		body.Scope, body.Services, body.Cells, body.Rotate = "all", nil, nil, nil
		pl, err := body.Params.Validate(inv)
		if err != nil {
			return nil, server.BadRequest("%s", err.Error())
		}
		rr := &runner{m: jobs, j: &Job{}, plan: pl, inv: inv}
		pw, err := rr.adminPassword(body.Password)
		if err != nil {
			return nil, server.BadRequest("%s", err.Error())
		}
		rr.pw = pw
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		admin, err := jobs.Dialer.Admin(ctx, rr.adminInfo("postgres"))
		if err != nil {
			return nil, server.Errf(http.StatusBadGateway, "Could not connect as %s: %v", pl.Params.AdminUser, err)
		}
		defer admin.Close()
		var notes []string
		rr.remember(func(format string, a ...any) { notes = append(notes, fmt.Sprintf(format, a...)) })
		out := map[string]map[string]bool{}
		check := func(role string, db bool) error {
			if _, ok := out[role]; ok {
				return nil
			}
			re, err := admin.RoleExists(ctx, role)
			if err != nil {
				return err
			}
			de := false
			if db {
				if de, err = admin.DatabaseExists(ctx, role); err != nil {
					return err
				}
			}
			out[role] = map[string]bool{"role": re, "database": de}
			return nil
		}
		for _, s := range inv.ExpectedSecrets(pl.Env) {
			if err := check(s.DB, s.Service != otelRole); err != nil {
				return nil, server.Errf(http.StatusBadGateway, "%v", err)
			}
		}
		return map[string]any{"env": pl.Env.Name, "roles": out, "notes": notes}, nil
	})

	h("POST /api/plan", http.StatusBadRequest, func(r *http.Request) (any, error) {
		var body runBody
		pl, inv, err := plan(r, &body)
		if err != nil {
			return nil, err
		}
		return map[string]any{"code": 0, "output": pl.Text(inv), "command": pl.Summary(), "params": pl.Params}, nil
	})

	h("GET /api/jobs", http.StatusInternalServerError, func(*http.Request) (any, error) { return jobs.List(), nil })
	h("POST /api/jobs", http.StatusBadRequest, func(r *http.Request) (any, error) {
		var body runBody
		pl, inv, err := plan(r, &body)
		if err != nil {
			return nil, err
		}
		want := "yes"
		if pl.Env.Prod {
			want = pl.Env.Name
		}
		if r.Header.Get(ConfirmHeader) != want {
			if pl.Env.Prod {
				return nil, server.Errf(http.StatusPreconditionRequired, "PROD: type the environment name to confirm (%s).", pl.Env.Name)
			}
			return nil, server.Errf(http.StatusPreconditionRequired, "The run is not confirmed.")
		}
		job, err := jobs.Start(pl, inv, body.Password)
		body.Password = ""
		if err != nil {
			if errors.Is(err, errBusy) {
				return nil, server.Conflict("%s", err.Error())
			}
			return nil, server.BadRequest("%s", err.Error())
		}
		return job.Detail(0), nil
	})
	job := func(r *http.Request) (*Job, error) {
		j, ok := jobs.Get(r.PathValue("id"))
		if !ok {
			return nil, server.NotFound("Run not found.")
		}
		return j, nil
	}
	h("GET /api/jobs/{id}", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		j, err := job(r)
		if err != nil {
			return nil, err
		}
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		return j.Detail(since), nil
	})
	h("POST /api/jobs/{id}/stop", http.StatusConflict, func(r *http.Request) (any, error) {
		j, err := jobs.Stop(r.PathValue("id"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, server.NotFound("Run not found.")
		}
		if err != nil {
			return nil, server.Conflict("%s", err.Error())
		}
		return j.Summary(), nil
	})
	h("GET /api/jobs/{id}/credentials", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		j, err := job(r)
		if err != nil {
			return nil, err
		}
		return map[string]any{"credentials": j.Credentials()}, nil
	})
	h("DELETE /api/jobs/{id}/credentials", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		j, err := job(r)
		if err != nil {
			return nil, err
		}
		j.ClearCredentials()
		return map[string]bool{"ok": true}, nil
	})

	// ---- settings ----------------------------------------------------------
	state := func() (any, error) {
		legacy := shared.LegacyPath()
		_, sha, err := src.Raw()
		if err != nil {
			return nil, err
		}
		_, legacyErr := os.Stat(legacy)
		return map[string]any{"file": src.File(), "sha": sha, "exists": sha != "", "shared": src.UsesShared(),
			"writable": true, "config": src.View(), "legacy": map[string]any{"path": legacy, "found": legacyErr == nil}}, nil
	}
	h("GET /api/settings", http.StatusInternalServerError, func(*http.Request) (any, error) { return state() })
	h("PUT /api/settings", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		var body struct {
			SHA    string         `json:"sha"`
			Config shared.PGPView `json:"config"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if err := src.Save(body.Config, body.SHA); err != nil {
			return nil, err
		}
		return state()
	})
	h("GET /api/settings/legacy", http.StatusInternalServerError, func(*http.Request) (any, error) {
		legacy := shared.LegacyPath()
		v, err := ImportLegacy(legacy)
		if errors.Is(err, os.ErrNotExist) {
			return nil, server.NotFound("No earlier settings file at %s.", legacy)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": legacy, "config": v}, nil
	})

	// ---- saved admin passwords: names only; a saved password never goes back to the browser ----
	store := func() (*saved.Store, error) {
		if jobs.Saved == nil {
			return nil, server.Errf(http.StatusNotImplemented, "Saved passwords are not available.")
		}
		return jobs.Saved, nil
	}
	h("GET /api/saved", http.StatusInternalServerError, func(*http.Request) (any, error) {
		st, err := store()
		if err != nil {
			return nil, err
		}
		return st.Status(), nil
	})
	h("POST /api/saved/unlock", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		st, err := store()
		if err != nil {
			return nil, err
		}
		var body struct {
			Master string `json:"master"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		err = st.Unlock(body.Master)
		body.Master = ""
		if err != nil {
			return nil, invalid("%s", sentence(err))
		}
		return st.Status(), nil
	})
	h("POST /api/saved/lock", http.StatusInternalServerError, func(*http.Request) (any, error) {
		st, err := store()
		if err != nil {
			return nil, err
		}
		st.Lock()
		return st.Status(), nil
	})
	h("DELETE /api/saved", http.StatusInternalServerError, func(r *http.Request) (any, error) {
		st, err := store()
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		switch {
		case q.Get("all") == "1" || q.Get("all") == "true":
			err = st.DeleteAll()
		case saved.ValidKey(q.Get("key")):
			err = st.Delete(q.Get("key"))
		default:
			return nil, server.BadRequest("Give key=<env>/<user>@<host>:<port> or all=1.")
		}
		if errors.Is(err, saved.ErrLocked) {
			return nil, server.Conflict("%s", sentence(err))
		}
		if err != nil {
			return nil, server.Errf(http.StatusBadGateway, "%s", sentence(err))
		}
		return st.Status(), nil
	})

	ui := web.Sub("pgp")
	mux.Handle("GET /static/", http.StripPrefix("/static/", server.Static(ui)))
	mux.Handle("GET /kit/", http.StripPrefix("/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("/api/", server.Handler(http.StatusNotFound, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))
	return &Server{Handler: server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts}), Jobs: jobs}
}

// adminPassword resolves the admin password for a check outside a run.
func (r *runner) adminPassword(typed string) (string, error) {
	e, p := r.plan.Env, r.plan.Params
	switch p.AdminMode {
	case ModeVault:
		if r.m.Vault == nil {
			return "", errors.New("Key Vault is not available.")
		}
		v, found, err := r.m.Vault.Get(e.Vault, p.AdminSecret)
		if err != nil {
			return "", errors.New("Could not read the admin password from Key Vault: " + vaultMsg(err))
		}
		if !found || v == "" {
			return "", errors.New("The admin password secret does not exist (or is empty): " + p.AdminSecret + " in " + e.Vault)
		}
		return v, nil
	case ModeManual:
		if typed == "" {
			return "", errors.New("Type the admin password.")
		}
		return typed, nil
	case ModeSaved:
		if r.m.Saved == nil {
			return "", errors.New("Saved passwords are not available.")
		}
		key := r.plan.SavedKey()
		v, err := r.m.Saved.Get(key)
		switch {
		case errors.Is(err, saved.ErrNotFound):
			return "", errors.New("No admin password is saved for " + key + ". Type it once with Remember ticked.")
		case errors.Is(err, saved.ErrLocked):
			return "", errors.New("The saved passwords are locked: unlock them with the master password (Settings, Saved passwords).")
		case err != nil:
			return "", errors.New("Could not read the saved admin password: " + sentence(err))
		}
		return v, nil
	}
	if e.AdminPasswordEnv != "" {
		if v := os.Getenv(e.AdminPasswordEnv); v != "" {
			return v, nil
		}
		return "", errors.New("$" + e.AdminPasswordEnv + " is empty in the environment pgp runs in.")
	}
	return "", nil
}

// remember saves a typed admin password that has just logged in, when the form asked for it. A failure
// is reported through note and does not stop the run.
func (r *runner) remember(note func(format string, a ...any)) {
	p := r.plan.Params
	if p.AdminMode != ModeManual || !p.Remember || r.pw == "" {
		return
	}
	if r.m.Saved == nil {
		note("WARNING: the admin password was not saved: saved passwords are not available.")
		return
	}
	if err := r.m.Saved.Put(r.plan.SavedEntry(), r.pw); err != nil {
		note("WARNING: the admin password was not saved: %s", sentence(err))
		return
	}
	where := "the OS keychain"
	if r.m.Saved.Kind() == saved.KindFile {
		where = "the encrypted file"
	}
	note("Admin password saved in %s as %s.", where, r.plan.SavedKey())
}

// sentence starts err's message with a capital letter and ends it with a full stop.
func sentence(err error) string {
	s := err.Error()
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}
