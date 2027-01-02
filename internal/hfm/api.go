package hfm

import (
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/web"
)

const (
	maxTargets = 300
	// APIHeader must be on every API request (see server.Secure).
	APIHeader = "X-HFM"
)

func badRequest(format string, a ...any) error { return server.BadRequest(format, a...) }
func notFound(format string, a ...any) error   { return server.NotFound(format, a...) }
func conflict(format string, a ...any) error   { return server.Conflict(format, a...) }
func invalid(format string, a ...any) error {
	return server.Errf(http.StatusUnprocessableEntity, format, a...)
}

// Options for NewServer.
type Options struct {
	Concurrency func() int // parallel diffs; nil: DefaultConcurrency
	Hosts       []string
	Registry    Registry // nil: real HTTP
}

// NewServer wires the hfm API and UI.
func NewServer(state *HelmfileState, r run.Runner, o Options) http.Handler {
	if o.Registry == nil {
		o.Registry = HTTPRegistry{}
	}
	if o.Concurrency == nil {
		o.Concurrency = func() int { return DefaultConcurrency }
	}
	jobs := NewJobManager(state, r, o.Concurrency)
	versions := NewVersionManager(state, r, o.Registry)
	live := NewLiveStatus(state, r)
	var liveLock, reloadLock sync.Mutex

	mux := http.NewServeMux()
	h := func(pattern string, f func(r *http.Request) (any, error)) {
		mux.Handle(pattern, server.Handler(http.StatusConflict, f))
	}

	// ---- state -----------------------------------------------------------
	h("GET /api/state", func(*http.Request) (any, error) { return state.Public() })
	h("POST /api/reload", func(*http.Request) (any, error) {
		if !reloadLock.TryLock() {
			return nil, conflict("Reload already in progress.")
		}
		defer reloadLock.Unlock()
		if jobs.Busy() {
			return nil, conflict("Cannot reload while a job is running.")
		}
		if _, err := state.Load(); err != nil {
			if _, old := state.Current(); old == nil {
				return nil, err // the page keeps showing what was loaded before
			}
		}
		return state.Public()
	})
	h("PUT /api/settings", func(r *http.Request) (any, error) {
		var body struct {
			SHA         string `json:"sha"`
			Helmfile    string `json:"helmfile"`
			Concurrency int    `json:"concurrency"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if err := state.setHelmfile(body.SHA, strings.TrimSpace(body.Helmfile), body.Concurrency); err != nil {
			return nil, err
		}
		return state.Public()
	})

	// ---- test or production ----------------------------------------------
	h("PUT /api/envs", func(r *http.Request) (any, error) {
		var body struct {
			SHA  string                        `json:"sha"`
			Envs map[string]shared.HelmfileEnv `json:"envs"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Envs) == 0 {
			return nil, invalid("envs is required.")
		}
		if err := state.choose(body.SHA, body.Envs); err != nil {
			return nil, err
		}
		return state.Public()
	})
	h("PUT /api/prod-confirmation", func(r *http.Request) (any, error) {
		var body struct {
			SHA string `json:"sha"`
			On  *bool  `json:"on"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.On == nil {
			return nil, invalid("on is required.")
		}
		if !*body.On && r.Header.Get("X-HFM-Confirm") != "OFF" {
			return nil, server.Errf(http.StatusPreconditionRequired, "Turning off the PROD confirmation has to be confirmed.")
		}
		if err := state.setProdConfirmation(body.SHA, *body.On); err != nil {
			return nil, err
		}
		return state.Public()
	})

	liveReport := func(report map[string]any) map[string]any {
		// The job first: a scan that ends in between is then reported as running with its final results, and the
		// page asks once more. The other way round it would stop asking with half of the results.
		report["scan_job"] = jobs.ScanJob()
		report["sync"] = jobs.SyncState()
		return report
	}
	h("GET /api/live", func(*http.Request) (any, error) { return liveReport(live.Report()), nil })
	// helm list (deployed versions for Updates) + a helmfile diff sync scan (Releases out-of-sync).
	h("POST /api/live/refresh", func(r *http.Request) (any, error) {
		var body struct {
			Contexts []string `json:"contexts"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Contexts) > 50 {
			return nil, invalid("Too many contexts.")
		}
		if !liveLock.TryLock() {
			return nil, conflict("Cluster scan already in progress.")
		}
		report := live.Refresh(body.Contexts)
		liveLock.Unlock()
		var scanErr *string
		var started *Job
		if jobs.ScanJob() == nil {
			var err error
			if started, err = jobs.StartScan(body.Contexts); err != nil {
				scanErr = sptr(err.Error())
			}
		}
		report = liveReport(report)
		if started != nil { // also when it has ended already, so the caller learns that there was one
			report["scan_job"] = started.ID
		}
		report["scan_error"] = scanErr
		return report, nil
	})

	// ---- jobs ------------------------------------------------------------
	h("GET /api/jobs", func(*http.Request) (any, error) { return jobs.List(), nil })
	h("POST /api/jobs/diff", func(r *http.Request) (any, error) {
		body := struct {
			Targets []Target `json:"targets"`
			Intent  string   `json:"intent"`
		}{Intent: "diff"}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Targets) == 0 || len(body.Targets) > maxTargets {
			return nil, invalid("targets: 1-%d items required.", maxTargets)
		}
		if body.Intent != "diff" && body.Intent != "apply" { // "scan" starts only from /api/live/refresh
			return nil, invalid("intent: diff or apply.")
		}
		for _, t := range body.Targets {
			if t.Index < 0 || t.Env == "" || len(t.Env) > 100 {
				return nil, invalid("Invalid target.")
			}
		}
		job, err := jobs.StartDiff(body.Targets, body.Intent)
		if err != nil {
			return nil, err
		}
		return jobs.Public(job.ID)
	})
	h("POST /api/jobs/apply", func(r *http.Request) (any, error) {
		var body struct {
			DiffJob string   `json:"diff_job"`
			Runs    []string `json:"runs"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.DiffJob == "" || len(body.DiffJob) > 40 || len(body.Runs) == 0 || len(body.Runs) > maxTargets {
			return nil, invalid("diff_job and runs are required.")
		}
		prod, err := jobs.IsProdApply(body.DiffJob, body.Runs)
		if err != nil {
			return nil, err
		}
		if prod && state.Settings.prodConfirmation() && r.Header.Get("X-HFM-Confirm") != "PROD" {
			return nil, server.Errf(http.StatusPreconditionRequired, "Confirmation required for apply including prod installations.")
		}
		job, err := jobs.StartApply(body.DiffJob, body.Runs)
		if err != nil {
			return nil, err
		}
		return jobs.Public(job.ID)
	})
	h("GET /api/jobs/{job}", func(r *http.Request) (any, error) { return jobs.Public(r.PathValue("job")) })
	h("GET /api/jobs/{job}/runs/{run}", func(r *http.Request) (any, error) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		return jobs.Output(r.PathValue("job"), r.PathValue("run"), offset)
	})
	h("POST /api/jobs/{job}/cancel", func(r *http.Request) (any, error) { return jobs.Cancel(r.PathValue("job")) })

	// ---- versions --------------------------------------------------------
	h("GET /api/versions", func(*http.Request) (any, error) {
		cands := []map[string]any{}
		for _, d := range versions.Candidates() {
			cands = append(cands, map[string]any{"index": d.Index, "label": d.Label, "chart": d.Charts[0],
				"version": d.Versions[0], "active_envs": d.ActiveEnvs})
		}
		return map[string]any{"candidates": cands, "results": versions.Results()}, nil
	})
	h("POST /api/versions/check", func(r *http.Request) (any, error) {
		var body struct {
			Indexes []int `json:"indexes"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		return versions.Check(body.Indexes)
	})
	h("POST /api/versions/values-diff", func(r *http.Request) (any, error) {
		var body struct {
			Index int    `json:"index"`
			To    string `json:"to"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.Index < 0 || body.To == "" || len(body.To) > 64 {
			return nil, invalid("index and to are required.")
		}
		return versions.ValuesDiff(body.Index, body.To)
	})
	h("POST /api/versions/apply", func(r *http.Request) (any, error) {
		var body struct {
			Changes []VersionChange `json:"changes"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Changes) == 0 || len(body.Changes) > 100 {
			return nil, invalid("changes: 1-100 items required.")
		}
		for _, c := range body.Changes {
			if c.Index < 0 || c.From == "" || c.To == "" || len(c.From) > 64 || len(c.To) > 64 {
				return nil, invalid("Invalid change.")
			}
		}
		if jobs.Busy() {
			return nil, conflict("Cannot modify Helmfile while a job is running.")
		}
		changed, err := versions.Apply(body.Changes)
		if err != nil {
			return nil, err
		}
		pub, err := state.Public()
		if err != nil {
			return nil, err
		}
		return map[string]any{"changed": changed, "state": pub}, nil
	})

	// ---- static ----------------------------------------------------------
	ui := web.Sub("hfm")
	mux.Handle("GET /static/", http.StripPrefix("/static/", server.Static(ui)))
	mux.Handle("GET /kit/", http.StripPrefix("/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("/api/", server.Handler(http.StatusNotFound, func(*http.Request) (any, error) { return nil, notFound("Not found") }))

	return server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: o.Hosts})
}
