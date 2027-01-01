package hfm

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

var diffHeaderRE = regexp.MustCompile(`^([^,\s]*), ([^,]+), (.+?) has (changed|been added|been removed)`)

const (
	maxJobs         = 30
	maxLines        = 200_000
	scanConcurrency = 8
)

var repoLock sync.Mutex // a scan and a user job may prepare repos at the same time

// Worst first: an installation's sync state is the worst state among its env diffs.
var syncSeverity = []string{"error", "changes", "no_changes"}

func severityIndex(status string) int {
	for i, s := range syncSeverity {
		if s == status {
			return i
		}
	}
	return len(syncSeverity)
}

func newID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ParseDiff returns the resource part of a helmfile diff output and a summary of changed resources.
func ParseDiff(lines []string) ([]string, map[string]any) {
	var body []string
	resources := []map[string]string{}
	counts := map[string]int{}
	capturing := false
	actions := map[string]string{"changed": "changed", "been added": "added", "been removed": "removed"}
	for _, line := range lines {
		if strings.HasPrefix(line, "Affected releases are") || strings.HasPrefix(line, "No affected releases") ||
			strings.HasPrefix(line, "Identified at least one change") {
			capturing = false
			continue
		}
		if m := diffHeaderRE.FindStringSubmatch(line); m != nil {
			capturing = true
			action := actions[m[4]]
			counts[action]++
			if len(resources) < 500 {
				resources = append(resources, map[string]string{"namespace": m[1], "name": m[2], "kind": m[3], "action": action})
			}
		}
		if capturing {
			body = append(body, strings.TrimRight(line, " \t\r\n"))
		}
	}
	return body, map[string]any{"added": counts["added"], "changed": counts["changed"], "removed": counts["removed"], "resources": resources}
}

// Run is one helmfile diff/apply of one release in one env, or (Kind "crds") one kubectl diff/apply of the
// CRDs crds.yaml lists for a release, once per kube context.
type Run struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind,omitempty"`
	Sources []string `json:"sources,omitempty"`
	// ForceConflicts: kubectl --force-conflicts for a CRD run (crds.yaml force_conflicts).
	ForceConflicts bool           `json:"force_conflicts,omitempty"`
	Index          int            `json:"index"`
	Env            string         `json:"env"`
	Label          string         `json:"label"`
	Context        string         `json:"context"`
	Namespace      string         `json:"namespace"`
	Name           string         `json:"name"`
	Installation   string         `json:"installation"`
	Selector       string         `json:"selector"`
	Prod           bool           `json:"prod"`
	Status         string         `json:"status"`
	ExitCode       *int           `json:"exit_code"`
	Command        string         `json:"command"`
	Summary        map[string]any `json:"summary"`
	Digest         *string        `json:"digest"`
	Started        *float64       `json:"started"`
	Finished       *float64       `json:"finished"`
	Lines          int            `json:"lines"`
	output         []string
}

func (r *Run) public() Run {
	c := *r
	c.Lines = len(r.output)
	c.output = nil
	return c
}

type Job struct {
	ID            string
	Kind          string // diff | apply
	Intent        string // diff | apply | scan
	Created       float64
	Runs          []*Run
	Status        string
	Finished      *float64
	Error         *string
	Source        *string
	Log           []string
	Cancelled     bool
	processes     map[run.Process]bool
	Installations []map[string]any
	Groups        []map[string]any
}

func (j *Job) public(full bool) map[string]any {
	counts := map[string]int{}
	for _, r := range j.Runs {
		counts[r.Status]++
	}
	out := map[string]any{"id": j.ID, "kind": j.Kind, "intent": j.Intent, "created": j.Created, "status": j.Status,
		"finished": j.Finished, "error": j.Error, "source": j.Source, "cancelled": j.Cancelled, "counts": counts}
	if full {
		log := j.Log
		if len(log) > 300 {
			log = log[len(log)-300:]
		}
		runs := make([]Run, len(j.Runs))
		for i, r := range j.Runs {
			runs[i] = r.public()
		}
		out["log"] = orEmpty(log)
		out["runs"] = runs
		out["installations"] = orEmptyMaps(j.Installations)
		out["groups"] = orEmptyMaps(j.Groups)
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func orEmptyMaps(s []map[string]any) []map[string]any {
	if s == nil {
		return []map[string]any{}
	}
	return s
}

func fptr(f float64) *float64 { return &f }
func sptr(s string) *string   { return &s }

func (j *Job) setError(msg string) { j.Error = sptr(msg) }

// JobManager runs diff/apply jobs in the background. All job and run fields are guarded by mu.
type JobManager struct {
	state       *HelmfileState
	runner      run.Runner
	concurrency func() int // asked when a job starts, so a changed setting applies to the next one
	mu          sync.Mutex
	order       []string
	jobs        map[string]*Job
}

func NewJobManager(state *HelmfileState, r run.Runner, concurrency func() int) *JobManager {
	return &JobManager{state: state, runner: r, concurrency: concurrency, jobs: map[string]*Job{}}
}

func (m *JobManager) List() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]map[string]any, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		out = append(out, m.jobs[m.order[i]].public(false))
	}
	return out
}

// Busy reports whether a user (non-scan) job is pending or running.
func (m *JobManager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if active(j.Status) && j.Intent != "scan" {
			return true
		}
	}
	return false
}

// ScanJob is the id of the running sync scan, if any.
func (m *JobManager) ScanJob() *string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.order) - 1; i >= 0; i-- {
		j := m.jobs[m.order[i]]
		if j.Intent == "scan" && active(j.Status) {
			return sptr(j.ID)
		}
	}
	return nil
}

func active(status string) bool { return status == "pending" || status == "running" }

func (m *JobManager) Public(id string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, notFound("Not found: %s", id)
	}
	return j.public(true), nil
}

func (m *JobManager) Output(jobID, runID string, offset int) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return nil, notFound("Not found: %s", jobID)
	}
	for _, r := range j.Runs {
		if r.ID == runID {
			if offset > len(r.output) {
				offset = len(r.output)
			}
			lines := append([]string{}, r.output[offset:]...)
			return map[string]any{"offset": len(r.output), "lines": lines, "status": r.Status}, nil
		}
	}
	return nil, notFound("Not found: %s", runID)
}

// StartScan diffs every active env target (optionally only on some clusters). Results feed the Releases
// out-of-sync state; it is a normal diff job, so its output can be inspected and applied from Jobs.
func (m *JobManager) StartScan(contexts []string) (*Job, error) {
	snap, err := m.state.Current()
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, c := range contexts {
		want[c] = true
	}
	var targets []Target
	for _, d := range snap.Definitions {
		for _, inst := range d.Installations {
			if len(contexts) > 0 && !want[inst.Context] {
				continue
			}
			for _, env := range inst.Envs {
				targets = append(targets, Target{Index: d.Index, Env: env})
			}
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	return m.StartDiff(targets, "scan")
}

// SyncState is the latest helmfile diff outcome per installation, from scans and manual diffs alike.
// A later diff replaces earlier ones; a successful apply counts as in sync until the next diff.
func (m *JobManager) SyncState() map[string]map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]map[string]any{}
	for _, id := range m.order {
		job := m.jobs[id]
		if job.Kind == "apply" {
			for _, r := range job.Runs {
				if r.Status == "applied" {
					out[r.Installation] = map[string]any{"status": "applied", "at": r.Finished, "job": job.ID,
						"envs": []string{r.Env}, "summary": r.Summary, "scanning": false}
				}
			}
			continue
		}
		done := map[string][]*Run{}
		var doneOrder []string
		running := map[string]bool{}
		for _, r := range job.Runs {
			if severityIndex(r.Status) < len(syncSeverity) {
				if _, ok := done[r.Installation]; !ok {
					doneOrder = append(doneOrder, r.Installation)
				}
				done[r.Installation] = append(done[r.Installation], r)
			} else if active(r.Status) && active(job.Status) {
				running[r.Installation] = true
			}
		}
		for _, inst := range doneOrder {
			if running[inst] {
				continue // wait for all env diffs of this installation in this job
			}
			runs := done[inst]
			worst := runs[0]
			for _, r := range runs[1:] {
				if severityIndex(r.Status) < severityIndex(worst.Status) {
					worst = r
				}
			}
			envs := []string{}
			at := 0.0
			for _, r := range runs {
				if r.Status == worst.Status {
					envs = append(envs, r.Env)
				}
				if r.Finished != nil && *r.Finished > at {
					at = *r.Finished
				}
			}
			out[inst] = map[string]any{"status": worst.Status, "at": at, "job": job.ID, "envs": envs,
				"summary": worst.Summary, "scanning": false}
		}
		for inst := range running {
			prev, ok := out[inst]
			entry := map[string]any{"status": nil, "at": nil, "job": job.ID, "envs": []string{}, "summary": map[string]any{}}
			if ok {
				entry = map[string]any{}
				for k, v := range prev {
					entry[k] = v
				}
			}
			entry["scanning"] = true
			out[inst] = entry
		}
	}
	return out
}

// Target is a release (definition index) in one env.
type Target struct {
	Index int    `json:"index"`
	Env   string `json:"env"`
}

func (m *JobManager) StartDiff(targets []Target, intent string) (*Job, error) {
	snap, err := m.state.Current()
	if err != nil {
		return nil, err
	}
	seen := map[Target]bool{}
	var runs []*Run
	for _, t := range targets {
		if seen[t] {
			continue
		}
		seen[t] = true
		rel, sel, err := m.state.Target(t.Index, t.Env)
		if err != nil {
			return nil, err
		}
		runs = append(runs, newRun(rel, sel, snap.Definitions[t.Index].Label, snap.IsProd(t.Env)))
	}
	if len(runs) == 0 {
		return nil, badRequest("No targets selected.")
	}
	// Sync scans compare releases only; CRDs are checked when a user diffs the release.
	if intent != "scan" {
		crds, err := m.crdRuns(runs)
		if err != nil {
			return nil, err
		}
		runs = append(crds, runs...)
	}
	job, err := m.create("diff", intent, runs, nil)
	if err != nil {
		return nil, err
	}
	go m.diff(job)
	return job, nil
}

func newRun(r *Rendered, selector, label string, prod bool) *Run {
	return &Run{ID: newID(), Index: r.Index, Env: r.Env, Label: label, Context: r.Context, Namespace: r.Namespace,
		Name: r.Name, Installation: r.InstallationID(), Selector: selector, Prod: prod, Status: "pending", Summary: map[string]any{}}
}

// applyPlan maps selected diff targets to one apply per real installation. Targets with identical diffs on
// one installation are applied once; for a single installation only one desired state can be chosen,
// otherwise the later apply would silently overwrite the earlier one.
func (m *JobManager) applyPlan(diffJobID string, runIDs []string) ([]*Run, *Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	source, ok := m.jobs[diffJobID]
	if !ok {
		return nil, nil, notFound("Not found: %s", diffJobID)
	}
	if source.Kind != "diff" || source.Status != "done" {
		return nil, nil, badRequest("Apply can only start from a finished diff job.")
	}
	byID := map[string]*Run{}
	for _, r := range source.Runs {
		byID[r.ID] = r
	}
	chosen := map[string]*Run{}
	var order []string
	seen := map[string]bool{}
	for _, id := range runIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		r := byID[id]
		if r == nil {
			return nil, nil, badRequest("Target not in diff job: %s", id)
		}
		if r.Status != "changes" {
			return nil, nil, badRequest("Only targets with changes can be applied: %s/%s (%s)", r.Env, r.Name, r.Status)
		}
		prev := chosen[r.Installation]
		if prev == nil {
			chosen[r.Installation] = r
			order = append(order, r.Installation)
		} else if deref(prev.Digest) != deref(r.Digest) {
			ns := r.Namespace
			if ns == "" {
				ns = "-"
			}
			return nil, nil, badRequest("Different diffs selected for %s/%s/%s (%s, %s). Select a single env diff per installation.",
				r.Context, ns, r.Name, prev.Env, r.Env)
		}
	}
	if len(order) == 0 {
		return nil, nil, badRequest("No targets selected to apply.")
	}
	// CRDs go first: the releases applied after them may already use the new fields.
	plan := make([]*Run, 0, len(order))
	for _, crdsFirst := range []bool{true, false} {
		for _, inst := range order {
			if r := chosen[inst]; (r.Kind == crdKind) == crdsFirst {
				plan = append(plan, r)
			}
		}
	}
	return plan, source, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// stillHas is an error when a Reload since the diff dropped the environment of a run or moved it to another
// kube context.
func (s *Snapshot) stillHas(plan []*Run) error {
	for _, r := range plan {
		if rel := s.release(r.Env, r.Index); rel == nil || rel.Context != r.Context {
			return conflict("%s/%s: Helmfile definition changed after the diff; run the diff again.", r.Env, r.Name)
		}
	}
	return nil
}

// IsProdApply: one of the runs changes production, as the environments are marked now.
func (m *JobManager) IsProdApply(diffJobID string, runIDs []string) (bool, error) {
	plan, source, err := m.applyPlan(diffJobID, runIDs)
	if err != nil {
		return false, err
	}
	snap, err := m.state.Current()
	if err != nil {
		return false, err
	}
	if err := snap.stillHas(plan); err != nil {
		return false, err
	}
	return slices.ContainsFunc(plan, func(r *Run) bool { return snap.isProdRun(r, source.Runs) }), nil
}

// isProdRun: CRDs are shared by every environment on the cluster, so one production environment among the
// runs of the diff is enough.
func (s *Snapshot) isProdRun(r *Run, all []*Run) bool {
	return s.IsProd(r.Env) || r.Kind == crdKind && slices.ContainsFunc(all, func(o *Run) bool {
		return o.Context == r.Context && o.Name == r.Name && s.IsProd(o.Env)
	})
}

func (m *JobManager) StartApply(diffJobID string, runIDs []string) (*Job, error) {
	plan, source, err := m.applyPlan(diffJobID, runIDs)
	if err != nil {
		return nil, err
	}
	snap, err := m.state.Current()
	if err != nil {
		return nil, err
	}
	if err := snap.stillHas(plan); err != nil {
		return nil, err
	}
	runs := make([]*Run, len(plan))
	for i, r := range plan {
		// A CRD run applies exactly the manifests its diff compared, even if crds.yaml changed since.
		runs[i] = &Run{ID: newID(), Kind: r.Kind, Sources: r.Sources, ForceConflicts: r.ForceConflicts, Index: r.Index, Env: r.Env, Label: r.Label,
			Context: r.Context, Namespace: r.Namespace, Name: r.Name, Installation: r.Installation, Selector: r.Selector,
			Prod: snap.isProdRun(r, source.Runs), Status: "pending", Summary: map[string]any{}}
	}
	job, err := m.create("apply", "apply", runs, sptr(source.ID))
	if err != nil {
		return nil, err
	}
	go m.apply(job)
	return job, nil
}

func (m *JobManager) Cancel(id string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, notFound("Not found: %s", id)
	}
	j.Cancelled = true
	if j.Kind == "diff" {
		for p := range j.processes {
			p.Terminate()
		}
	}
	return j.public(true), nil
}

func (m *JobManager) create(kind, intent string, runs []*Run, source *string) (*Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Read-only sync scans run beside user jobs; only one scan and one user job at a time.
	for _, j := range m.jobs {
		if active(j.Status) && (j.Intent == "scan") == (intent == "scan") {
			if intent == "scan" {
				return nil, conflict("A sync scan is already running.")
			}
			return nil, conflict("A job is already running; wait for it or stop it.")
		}
	}
	job := &Job{ID: newID(), Kind: kind, Intent: intent, Created: now(), Runs: runs, Status: "pending", Source: source,
		processes: map[run.Process]bool{}}
	m.jobs[job.ID] = job
	m.order = append(m.order, job.ID)
	for len(m.order) > maxJobs {
		delete(m.jobs, m.order[0])
		m.order = m.order[1:]
	}
	return job, nil
}

func (m *JobManager) logf(job *Job) func(string) {
	return func(line string) {
		m.mu.Lock()
		job.Log = append(job.Log, line)
		m.mu.Unlock()
	}
}

func (m *JobManager) prepare(job *Job) error {
	snap, err := m.state.Current()
	if err != nil {
		return err
	}
	var repos []string
	var charts []repoChart
	m.mu.Lock()
	for _, r := range job.Runs {
		if r.Kind == crdKind {
			continue
		}
		release := snap.release(r.Env, r.Index)
		if release == nil {
			m.mu.Unlock()
			return conflict("%s/%s: Helmfile definition changed after the diff; run the diff again.", r.Env, r.Name)
		}
		chart := release.Chart
		repo := strings.SplitN(chart, "/", 2)[0]
		if _, ok := snap.Repositories[repo]; ok && strings.Contains(chart, "/") &&
			!strings.HasPrefix(chart, "oci://") && !strings.HasPrefix(chart, ".") && !strings.HasPrefix(chart, "/") {
			repos = append(repos, repo)
			charts = append(charts, repoChart{chart: chart, version: deref(release.Version)})
		}
	}
	m.mu.Unlock()
	repoLock.Lock()
	defer repoLock.Unlock()
	allowUpdate := job.Kind != "apply"
	if err := PrepareRepos(m.runner, repos, snap.Repositories, m.logf(job), false, allowUpdate); err != nil {
		return err
	}
	return ensureRepoCharts(m.runner, charts, m.logf(job), allowUpdate)
}

// prepareAndProbe prepares repos while checking each kube context of the job once; runs on unreachable
// contexts are marked as errors right away, so they never wait for the long helmfile timeout. The result is
// kept for this job only: a cluster that comes back is used by the next job.
func (m *JobManager) prepareAndProbe(job *Job) error {
	m.mu.Lock()
	contexts := make([]string, len(job.Runs))
	for i, r := range job.Runs {
		contexts[i] = r.Context
	}
	m.mu.Unlock()
	probed := make(chan map[string]string, 1)
	go func() { probed <- probeContexts(m.runner, contexts) }()
	err := m.prepare(job)
	unreachable := <-probed
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	down := map[string]bool{}
	for c := range unreachable {
		down[c] = true
	}
	var names []string
	for _, c := range sortedKeys(down) {
		job.Log = append(job.Log, unreachableMessage(c)+": "+firstLine(unreachable[c]))
		names = append(names, contextName(c))
	}
	if len(names) > 0 {
		job.setError(fmt.Sprintf("Cluster unreachable: %s. Its targets were not run.", strings.Join(names, ", ")))
	}
	for _, r := range job.Runs {
		why, ok := unreachable[r.Context]
		if !ok || r.Status != "pending" {
			continue
		}
		r.Status = "error"
		r.Command = run.CommandText(probeCommand(r.Context))
		r.Started, r.Finished = fptr(now()), fptr(now())
		r.output = append([]string{"Error: " + unreachableMessage(r.Context)}, strings.Split(why, "\n")...)
	}
	return nil
}

// checkUnchanged renders each environment of the job once and marks the runs that would not go where the page
// says as errors (see Snapshot.unchanged).
func (m *JobManager) checkUnchanged(job *Job, workers int) error {
	snap, err := m.state.Current()
	if err != nil {
		return err
	}
	byEnv := map[string][]*Run{}
	m.mu.Lock()
	for _, r := range job.Runs {
		if r.Status == "pending" {
			byEnv[r.Env] = append(byEnv[r.Env], r)
		}
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)
	for env, runs := range byEnv {
		wg.Add(1)
		go func(env string, runs []*Run) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if m.cancelled(job) {
				return
			}
			b, err := m.state.build(env)
			for _, r := range runs {
				why := err
				if why == nil {
					why = snap.unchanged(r, b)
				}
				if why == nil {
					continue
				}
				m.mu.Lock()
				r.Status = "error"
				r.Command = run.CommandText(m.state.Helmfile(env, "build"))
				r.Started, r.Finished = fptr(now()), fptr(now())
				r.output = append([]string{}, strings.Split("Error: "+why.Error(), "\n")...)
				if job.Error == nil {
					job.setError(firstLine(why.Error()))
				}
				m.mu.Unlock()
			}
		}(env, runs)
	}
	wg.Wait()
	return nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

func (m *JobManager) execute(job *Job, r *Run, args []string) int {
	return m.executeCmd(job, r, m.state.Helmfile(r.Env, append([]string{"-l", r.Selector}, args...)...))
}

func (m *JobManager) executeCmd(job *Job, r *Run, cmd []string) int {
	m.mu.Lock()
	r.Command = run.CommandText(cmd)
	r.Status = "running"
	r.Started = fptr(now())
	m.mu.Unlock()
	var started []run.Process
	code := m.runner.Stream(cmd, m.state.Cwd(), func(line string) {
		m.mu.Lock()
		if len(r.output) < maxLines {
			r.output = append(r.output, line)
		}
		m.mu.Unlock()
	}, func(p run.Process) {
		m.mu.Lock()
		started = append(started, p)
		job.processes[p] = true
		if job.Cancelled && job.Kind == "diff" {
			p.Terminate()
		}
		m.mu.Unlock()
	})
	m.mu.Lock()
	for _, p := range started {
		delete(job.processes, p)
	}
	r.Finished = fptr(now())
	m.mu.Unlock()
	return code
}

func (m *JobManager) finish(job *Job, status string) {
	m.mu.Lock()
	job.Status = status
	job.Finished = fptr(now())
	m.mu.Unlock()
}

func (m *JobManager) cancelled(job *Job) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return job.Cancelled
}

func (m *JobManager) diff(job *Job) {
	m.mu.Lock()
	job.Status = "running"
	m.mu.Unlock()
	if err := m.prepareAndProbe(job); err != nil {
		m.mu.Lock()
		job.setError(err.Error())
		m.mu.Unlock()
		m.finish(job, "error")
		return
	}
	workers := max(m.concurrency(), 1)
	if job.Intent == "scan" && scanConcurrency > workers {
		workers = scanConcurrency
	}
	if err := m.checkUnchanged(job, workers); err != nil {
		m.mu.Lock()
		job.setError(err.Error())
		m.mu.Unlock()
		m.finish(job, "error")
		return
	}
	one := func(r *Run) {
		m.mu.Lock()
		done := r.Status != "pending" // cluster unreachable or the Helmfile changed
		m.mu.Unlock()
		if done {
			return
		}
		if m.cancelled(job) {
			m.mu.Lock()
			r.Status = "cancelled"
			m.mu.Unlock()
			return
		}
		if r.Kind == crdKind {
			m.diffCRDs(job, r)
			return
		}
		code := m.execute(job, r, []string{"diff", "--skip-deps", "--suppress-secrets", "--context", "3", "--detailed-exitcode"})
		m.mu.Lock()
		defer m.mu.Unlock()
		r.ExitCode = &code
		if job.Cancelled && code != 0 && code != 2 {
			r.Status = "cancelled"
			return
		}
		body, summary := ParseDiff(r.output)
		r.Summary = summary
		sum := sha256.Sum256([]byte(strings.Join(body, "\n")))
		r.Digest = sptr(hex.EncodeToString(sum[:]))
		switch code {
		case 0:
			r.Status = "no_changes"
		case 2:
			r.Status = "changes"
		default:
			r.Status = "error"
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)
	for _, r := range job.Runs {
		wg.Add(1)
		go func(r *Run) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			one(r)
		}(r)
	}
	wg.Wait()
	m.mu.Lock()
	job.Installations, job.Groups = summarize(job.Runs)
	status := "done"
	if job.Cancelled {
		status = "cancelled"
	}
	m.mu.Unlock()
	m.finish(job, status)
}

// diffCRDs runs kubectl diff; it exits 0 without differences, 1 with differences and above 1 on errors.
func (m *JobManager) diffCRDs(job *Job, r *Run) {
	code := m.executeCmd(job, r, crdCommand(r.Context, "diff", r.Sources, r.ForceConflicts))
	m.mu.Lock()
	defer m.mu.Unlock()
	r.ExitCode = &code
	if job.Cancelled && code > 1 {
		r.Status = "cancelled"
		return
	}
	digest, summary := ParseKubectlDiff(r.output)
	r.Summary, r.Digest = summary, sptr(digest)
	switch code {
	case 0:
		r.Status = "no_changes"
	case 1:
		r.Status = "changes"
	default:
		r.Status = "error"
	}
}

func (m *JobManager) skipPending(job *Job) {
	for _, r := range job.Runs {
		if r.Status == "pending" {
			r.Status = "skipped"
		}
	}
}

func (m *JobManager) apply(job *Job) {
	m.mu.Lock()
	job.Status = "running"
	m.mu.Unlock()
	fail := func(err error) {
		m.mu.Lock()
		job.setError(err.Error())
		m.skipPending(job)
		m.mu.Unlock()
		m.finish(job, "error")
	}
	if err := m.prepareAndProbe(job); err != nil {
		fail(err)
		return
	}
	// An unreachable cluster only fails its own installations; the others still run in order.
	m.mu.Lock()
	var unreachable []string
	for _, r := range job.Runs {
		if r.Status == "error" {
			unreachable = append(unreachable, r.Env+"/"+r.Name)
		}
	}
	m.mu.Unlock()
	for _, r := range job.Runs {
		m.mu.Lock()
		done := r.Status != "pending"
		m.mu.Unlock()
		if done {
			continue
		}
		if m.cancelled(job) {
			m.mu.Lock()
			r.Status = "skipped"
			m.mu.Unlock()
			continue
		}
		snap, err := m.state.Current()
		if err != nil {
			fail(err)
			return
		}
		// The last step before each command: the files may have changed since the diff, or during this job.
		check := func() error {
			b, err := m.state.build(r.Env)
			if err != nil {
				return err
			}
			if snap.IsProd(r.Env) && !r.Prod { // marked as production after this job was confirmed
				return conflict("%s is production now. Run the diff again.", r.Env)
			}
			return snap.unchanged(r, b)
		}
		var code int
		if r.Kind == crdKind {
			if err := check(); err != nil {
				fail(err)
				return
			}
			code = m.executeCmd(job, r, crdCommand(r.Context, "apply", r.Sources, r.ForceConflicts))
		} else {
			release := snap.release(r.Env, r.Index)
			if release == nil || release.InstallationID() != r.Installation {
				fail(fmt.Errorf("%s/%s: Helmfile definition changed after the diff; run the diff again.", r.Env, r.Name))
				return
			}
			if err := m.state.VerifySelector(release, r.Selector); err != nil {
				fail(err)
				return
			}
			if err := check(); err != nil {
				fail(err)
				return
			}
			code = m.execute(job, r, []string{"apply", "--skip-deps", "--suppress-secrets"})
		}
		m.mu.Lock()
		r.ExitCode = &code
		if r.Kind != crdKind {
			_, r.Summary = ParseDiff(r.output)
		}
		if code == 0 {
			r.Status = "applied"
			m.mu.Unlock()
			continue
		}
		r.Status = "error"
		job.setError(fmt.Sprintf("%s/%s failed; remaining installations were skipped.", r.Env, r.Name))
		m.skipPending(job)
		m.mu.Unlock()
		m.finish(job, "error")
		return
	}
	if len(unreachable) > 0 {
		m.mu.Lock()
		job.setError(fmt.Sprintf("Cluster unreachable, not applied: %s.", strings.Join(unreachable, ", ")))
		m.mu.Unlock()
		m.finish(job, "error")
		return
	}
	status := "done"
	if m.cancelled(job) {
		status = "cancelled"
	}
	m.finish(job, status)
}

// summarize groups the runs of a finished diff job per installation and into diff cards.
func summarize(runs []*Run) ([]map[string]any, []map[string]any) {
	type inst struct {
		data    map[string]any
		members []*Run
	}
	insts := map[string]*inst{}
	var order []string
	for _, r := range runs {
		i := insts[r.Installation]
		if i == nil {
			i = &inst{data: map[string]any{"id": r.Installation, "kind": r.Kind, "index": r.Index, "label": r.Label,
				"context": r.Context, "namespace": r.Namespace, "name": r.Name, "envs": []string{}, "runs": []string{}, "prod": false}}
			insts[r.Installation] = i
			order = append(order, r.Installation)
		}
		i.data["envs"] = append(i.data["envs"].([]string), r.Env)
		i.data["runs"] = append(i.data["runs"].([]string), r.ID)
		i.data["prod"] = i.data["prod"].(bool) || r.Prod
		i.members = append(i.members, r)
	}
	installations := make([]map[string]any, 0, len(order))
	for _, id := range order {
		i := insts[id]
		statuses := map[string]bool{}
		digests := map[string]bool{}
		for _, r := range i.members {
			statuses[r.Status] = true
			if r.Status == "changes" || r.Status == "no_changes" {
				digests[deref(r.Digest)] = true
			}
		}
		switch {
		case statuses["error"]:
			i.data["status"] = "error"
		case statuses["cancelled"] || statuses["pending"] || statuses["running"]:
			i.data["status"] = "cancelled"
		case len(digests) > 1 || len(statuses) > 1:
			i.data["status"] = "conflict"
		default:
			i.data["status"] = i.members[0].Status
		}
		i.data["representative"] = i.members[0].ID
		i.data["summary"] = i.members[0].Summary
		installations = append(installations, i.data)
	}

	// Conflicted installations get their own cards so choosing one env diff there never drops other installations.
	groups := map[string]map[string]any{}
	var gorder []string
	for _, r := range runs {
		scope := ""
		if insts[r.Installation].data["status"] == "conflict" {
			scope = r.Installation
		}
		last := r.ID
		if r.Status == "changes" || r.Status == "no_changes" {
			last = "d:" + deref(r.Digest)
		}
		key := fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%s", r.Index, r.Kind, scope, r.Status, last)
		g := groups[key]
		if g == nil {
			g = map[string]any{"id": r.ID, "kind": r.Kind, "index": r.Index, "label": r.Label, "status": r.Status, "runs": []string{},
				"envs": []string{}, "installations": []string{}, "targets": []string{}, "summary": r.Summary, "prod": false}
			groups[key] = g
			gorder = append(gorder, key)
		}
		g["runs"] = append(g["runs"].([]string), r.ID)
		g["envs"] = append(g["envs"].([]string), r.Env)
		g["prod"] = g["prod"].(bool) || r.Prod
		ginsts := g["installations"].([]string)
		found := false
		for _, x := range ginsts {
			if x == r.Installation {
				found = true
			}
		}
		if !found {
			ns := r.Namespace
			if ns == "" {
				ns = "—"
			}
			g["installations"] = append(ginsts, r.Installation)
			target := fmt.Sprintf("%s / %s / %s", r.Context, ns, r.Name)
			if r.Kind == crdKind {
				target = r.crdText()
			}
			g["targets"] = append(g["targets"].([]string), target)
		}
	}
	out := make([]map[string]any, 0, len(gorder))
	for _, k := range gorder {
		out = append(out, groups[k])
	}
	return installations, out
}
