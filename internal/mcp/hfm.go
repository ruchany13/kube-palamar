package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ruchany13/kube-palamar/internal/hfm"
)

const (
	maxReleases    = 100
	maxDiffTargets = 20
	maxResources   = 50
	maxTextLines   = 400
	maxTextBytes   = 48 << 10
)

// jobWait is how long a diff tool waits for its job before it answers with the state so far. MCP clients
// give up on a call after about a minute.
var (
	jobWait = 25 * time.Second
	jobPoll = 500 * time.Millisecond
)

var hfmModule = module{name: "hfm", header: hfm.APIHeader, add: addHFM, routes: []string{
	"GET /api/state",
	"GET /api/live",
	"POST /api/live/refresh",
	"POST /api/jobs/diff",
	"GET /api/jobs/{job}",
	"GET /api/jobs/{job}/runs/{run}",
	"GET /api/versions",
	"POST /api/versions/check",
}}

// ---- what is read from the API (other fields are dropped here) ---------------

type hfmState struct {
	LoadedAt *float64 `json:"loaded_at"`
	Envs     []struct {
		hfmEnv
		Mark struct {
			State string `json:"state"`
		} `json:"mark"`
	} `json:"envs"`
	Failed  []hfmEnv `json:"failed_envs"`
	Confirm *bool    `json:"prod_confirmation"`
	Problem string   `json:"problem"`
	Defs    []struct {
		Index         int      `json:"index"`
		Label         string   `json:"label"`
		Charts        []string `json:"charts"`
		Installations []struct {
			ID        string   `json:"id"`
			Context   string   `json:"context"`
			Namespace string   `json:"namespace"`
			Name      string   `json:"name"`
			Envs      []string `json:"envs"`
			Prod      bool     `json:"prod"`
		} `json:"installations"`
	} `json:"definitions"`
}

type hfmLive struct {
	Contexts map[string]struct {
		At    *float64 `json:"at"`
		Error *string  `json:"error"`
	} `json:"contexts"`
	Defs map[string]struct {
		Installations []struct {
			ID       string   `json:"id"`
			Desired  []string `json:"desired"`
			Deployed *string  `json:"deployed"`
			State    string   `json:"state"`
			Status   *string  `json:"status"`
		} `json:"installations"`
	} `json:"definitions"`
	Sync map[string]struct {
		Status   *string    `json:"status"`
		At       *float64   `json:"at"`
		Envs     []string   `json:"envs"`
		Summary  hfmSummary `json:"summary"`
		Scanning bool       `json:"scanning"`
	} `json:"sync"`
	ScanJob   *string `json:"scan_job"`
	ScanError *string `json:"scan_error"`
}

type hfmSummary struct {
	Added     int           `json:"added"`
	Changed   int           `json:"changed"`
	Removed   int           `json:"removed"`
	Resources []hfmResource `json:"resources,omitempty"`
}

type hfmResource struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Action    string `json:"action"`
}

type hfmJob struct {
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Status string  `json:"status"`
	Error  *string `json:"error"`
	Runs   []struct {
		ID        string     `json:"id"`
		Kind      string     `json:"kind"`
		Label     string     `json:"label"`
		Env       string     `json:"env"`
		Context   string     `json:"context"`
		Namespace string     `json:"namespace"`
		Name      string     `json:"name"`
		Prod      bool       `json:"prod"`
		Status    string     `json:"status"`
		Lines     int        `json:"lines"`
		Summary   hfmSummary `json:"summary"`
	} `json:"runs"`
}

// ---- tool inputs and outputs ---------------------------------------------------

type hfmEnv struct {
	Name string `json:"name"`
	Prod bool   `json:"prod" jsonschema:"production; every environment the user did not mark as a test one"`
	Why  string `json:"prod_reason,omitempty" jsonschema:"why it counts as production when the user did not choose that"`
}

type hfmStatusIn struct {
	Env          string `json:"env,omitempty" jsonschema:"only this helmfile environment"`
	Release      string `json:"release,omitempty" jsonschema:"only releases whose name contains this text"`
	OnlyProblems bool   `json:"only_problems,omitempty" jsonschema:"only installations that are missing, failed, on another chart version, unreachable, or out of sync"`
}

type hfmStatusOut struct {
	LoadedAt     string            `json:"loaded_at" jsonschema:"when palamar last read the helmfile"`
	Environments []hfmEnv          `json:"environments"`
	ConfirmOff   bool              `json:"prod_confirmation_off,omitempty" jsonschema:"the user turned off typing PROD before an apply to production"`
	FailedEnvs   []string          `json:"failed_environments,omitempty" jsonschema:"environments that could not be rendered or have no kube context; their releases are not listed"`
	Clusters     []hfmCluster      `json:"clusters" jsonschema:"kube contexts scanned so far; none means nothing was compared with a cluster yet (hfm_scan)"`
	Scanning     bool              `json:"scanning,omitempty" jsonschema:"a scan is running, so sync states are incomplete"`
	Total        int               `json:"total" jsonschema:"installations that match"`
	Releases     []hfmInstallation `json:"releases"`
	Omitted      int               `json:"omitted,omitempty" jsonschema:"matches left out; narrow with env, release or only_problems"`
}

type hfmCluster struct {
	Context   string `json:"context"`
	ScannedAt string `json:"scanned_at"`
	Error     string `json:"error,omitempty"`
}

type hfmInstallation struct {
	Index      int      `json:"index" jsonschema:"release number for hfm_diff and hfm_versions"`
	Release    string   `json:"release"`
	Chart      string   `json:"chart"`
	Context    string   `json:"context"`
	Namespace  string   `json:"namespace"`
	Envs       []string `json:"envs"`
	Prod       bool     `json:"prod"`
	Desired    []string `json:"desired_versions"`
	Deployed   string   `json:"deployed_version,omitempty"`
	State      string   `json:"state" jsonschema:"deployed chart version against the helmfile: ok, drift, missing, failed, error, unreachable, unknown, or pending (not scanned)"`
	Sync       string   `json:"sync,omitempty" jsonschema:"last helmfile diff: no_changes, changes, error or applied; empty when never diffed"`
	SyncAt     string   `json:"sync_at,omitempty"`
	SyncCounts string   `json:"sync_counts,omitempty" jsonschema:"resources a helmfile apply would add, change and remove"`
}

type hfmScanIn struct {
	Contexts []string `json:"contexts,omitempty" jsonschema:"only these kube contexts; empty scans all of them"`
}

type hfmScanOut struct {
	Clusters []hfmCluster   `json:"clusters"`
	States   map[string]int `json:"states" jsonschema:"installations per state"`
	Job      string         `json:"job,omitempty" jsonschema:"the running diff scan, for hfm_diff_result"`
	Error    string         `json:"error,omitempty"`
}

type hfmDiffIn struct {
	Targets []hfm.Target `json:"targets" jsonschema:"releases to diff: index and env from hfm_status, 20 at most"`
}

type hfmJobIn struct {
	Job string `json:"job" jsonschema:"job id from hfm_diff or hfm_scan"`
}

type hfmDiffOut struct {
	Job    string   `json:"job"`
	Status string   `json:"status" jsonschema:"pending or running: call hfm_diff_result again; done, cancelled or error: finished"`
	Error  string   `json:"error,omitempty"`
	Runs   []hfmRun `json:"runs"`
	Note   string   `json:"note,omitempty"`
}

type hfmRun struct {
	Run       string     `json:"run"`
	Kind      string     `json:"kind,omitempty" jsonschema:"crds for the CRDs of a release"`
	Release   string     `json:"release"`
	Env       string     `json:"env"`
	Context   string     `json:"context"`
	Namespace string     `json:"namespace"`
	Prod      bool       `json:"prod"`
	Status    string     `json:"status"`
	Summary   hfmSummary `json:"summary"`
	Omitted   int        `json:"resources_omitted,omitempty"`
}

type hfmTextIn struct {
	Job    string `json:"job"`
	Run    string `json:"run" jsonschema:"run id from the diff result"`
	Offset int    `json:"offset,omitempty" jsonschema:"line to start from: next_offset of the previous answer"`
}

type hfmTextOut struct {
	Status string `json:"status"`
	Text   string `json:"text"`
	Next   int    `json:"next_offset,omitempty" jsonschema:"set when there are more lines"`
}

type hfmVersionsIn struct {
	Check   bool  `json:"check,omitempty" jsonschema:"look for newer versions in the chart repositories now; otherwise the last results"`
	Indexes []int `json:"indexes,omitempty" jsonschema:"only these releases (index from hfm_status)"`
}

type hfmVersionsOut struct {
	Releases  []hfmVersion `json:"releases"`
	Unchecked []string     `json:"unchecked,omitempty" jsonschema:"releases with no result yet; call again with check"`
}

type hfmVersion struct {
	Index   int      `json:"index"`
	Label   string   `json:"label"`
	Chart   string   `json:"chart"`
	Envs    []string `json:"active_envs"`
	Current string   `json:"current"`
	Latest  *string  `json:"latest"`
	Major   bool     `json:"major" jsonschema:"the newest version is a major upgrade"`
	Status  string   `json:"status"`
	Error   string   `json:"error,omitempty"`
}

func addHFM(s *sdk.Server, c *client, o Options) {
	sdk.AddTool(s, &sdk.Tool{Name: "hfm_status", Annotations: reads("Release status"),
		Description: "Show the Helmfile releases per environment: the chart version the helmfile wants, the deployed one, " +
			"and whether the last diff found changes. Answers from palamar's last scan; run hfm_scan first when it is old or missing."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in hfmStatusIn) (*sdk.CallToolResult, hfmStatusOut, error) {
			out, err := hfmStatus(ctx, c, in)
			return nil, out, err
		})

	sdk.AddTool(s, &sdk.Tool{Name: "hfm_scan", Annotations: works("Scan clusters"),
		Description: "Compare the helmfile with the clusters again: reads the deployed versions, then starts a helmfile diff of " +
			"every active release in the background. Changes nothing in the clusters, but it can take minutes on a large " +
			"helmfile. Use hfm_status for the result."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in hfmScanIn) (*sdk.CallToolResult, hfmScanOut, error) {
			var live hfmLive
			body := map[string]any{"contexts": in.Contexts}
			if err := c.call(ctx, "POST", "/hfm/api/live/refresh", nil, body, &live); err != nil {
				return nil, hfmScanOut{}, err
			}
			out := hfmScanOut{Clusters: live.clusters(), States: map[string]int{}, Error: text(live.ScanError)}
			for _, d := range live.Defs {
				for _, i := range d.Installations {
					out.States[i.State]++
				}
			}
			if live.ScanJob != nil {
				out.Job = *live.ScanJob
			}
			return nil, out, nil
		})

	diffNote := "Shows which resources would change, not the changed lines; the user can read those in palamar (hfm, Jobs)."
	if o.DiffText {
		diffNote = "hfm_diff_text shows the changed lines of a run."
	}
	sdk.AddTool(s, &sdk.Tool{Name: "hfm_diff", Annotations: works("Diff releases"),
		Description: "Run helmfile diff for chosen releases and list the resources an apply would add, change or remove. " +
			"Changes nothing in the clusters. palamar runs one job at a time, so the user cannot start another until it ends. " + diffNote},
		func(ctx context.Context, _ *sdk.CallToolRequest, in hfmDiffIn) (*sdk.CallToolResult, hfmDiffOut, error) {
			if len(in.Targets) == 0 || len(in.Targets) > maxDiffTargets {
				return nil, hfmDiffOut{}, fmt.Errorf("targets: 1-%d releases", maxDiffTargets)
			}
			var job hfmJob
			body := map[string]any{"targets": in.Targets, "intent": "diff"}
			if err := c.call(ctx, "POST", "/hfm/api/jobs/diff", nil, body, &job); err != nil {
				return nil, hfmDiffOut{}, err
			}
			out, err := hfmWait(ctx, c, job.ID, o)
			return nil, out, err
		})

	sdk.AddTool(s, &sdk.Tool{Name: "hfm_diff_result", Annotations: reads("Diff result"),
		Description: "Get the result of a diff or scan job, waiting a little when it still runs. " + diffNote},
		func(ctx context.Context, _ *sdk.CallToolRequest, in hfmJobIn) (*sdk.CallToolResult, hfmDiffOut, error) {
			out, err := hfmWait(ctx, c, in.Job, o)
			return nil, out, err
		})

	if o.DiffText {
		sdk.AddTool(s, &sdk.Tool{Name: "hfm_diff_text", Annotations: reads("Diff text"),
			Description: "Read the output of one run of a diff job. Kubernetes Secrets are suppressed and values that look like " +
				"credentials are masked; do not try to recover them."},
			func(ctx context.Context, _ *sdk.CallToolRequest, in hfmTextIn) (*sdk.CallToolResult, hfmTextOut, error) {
				out, err := hfmText(ctx, c, in)
				return nil, out, err
			})
	}

	sdk.AddTool(s, &sdk.Tool{Name: "hfm_versions", Annotations: works("Chart versions"),
		Description: "Show which releases have a newer chart version. With check it asks the chart repositories; " +
			"it never edits the helmfile."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in hfmVersionsIn) (*sdk.CallToolResult, hfmVersionsOut, error) {
			out, err := hfmVersions(ctx, c, in)
			return nil, out, err
		})
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return maskText(*s)
}

func (l *hfmLive) clusters() []hfmCluster {
	out := []hfmCluster{}
	for name, ctx := range l.Contexts {
		out = append(out, hfmCluster{Context: name, ScannedAt: stamp(ctx.At), Error: text(ctx.Error)})
	}
	slices.SortFunc(out, func(a, b hfmCluster) int { return strings.Compare(a.Context, b.Context) })
	return out
}

func hfmStatus(ctx context.Context, c *client, in hfmStatusIn) (hfmStatusOut, error) {
	var st hfmState
	var live hfmLive
	if err := c.call(ctx, "GET", "/hfm/api/state", nil, nil, &st); err != nil {
		return hfmStatusOut{}, err
	}
	if st.Problem != "" {
		return hfmStatusOut{}, fmt.Errorf("hfm has no helmfile loaded: %s", maskText(st.Problem))
	}
	if err := c.call(ctx, "GET", "/hfm/api/live", nil, nil, &live); err != nil {
		return hfmStatusOut{}, err
	}
	out := hfmStatusOut{LoadedAt: stamp(st.LoadedAt), Environments: []hfmEnv{}, Clusters: live.clusters(),
		Scanning: live.ScanJob != nil, Releases: []hfmInstallation{}, ConfirmOff: st.Confirm != nil && !*st.Confirm}
	known := false
	for _, e := range st.Envs {
		switch e.Mark.State {
		case "new":
			e.Why = "not chosen yet"
		case "moved":
			e.Why = "its cluster changed since it was chosen"
		}
		out.Environments = append(out.Environments, e.hfmEnv)
		known = known || e.Name == in.Env
	}
	for _, e := range st.Failed {
		out.FailedEnvs = append(out.FailedEnvs, e.Name)
		known = known || e.Name == in.Env
	}
	if in.Env != "" && !known {
		return hfmStatusOut{}, fmt.Errorf("the helmfile has no environment %q", in.Env)
	}
	for _, d := range st.Defs {
		rows := live.Defs[strconv.Itoa(d.Index)].Installations
		for _, inst := range d.Installations {
			if in.Env != "" && !slices.Contains(inst.Envs, in.Env) ||
				!strings.Contains(strings.ToLower(inst.Name), strings.ToLower(in.Release)) {
				continue
			}
			row := hfmInstallation{Index: d.Index, Release: inst.Name, Chart: strings.Join(d.Charts, ", "), Context: inst.Context,
				Namespace: inst.Namespace, Envs: inst.Envs, Prod: inst.Prod, State: "pending"}
			for _, r := range rows {
				if r.ID == inst.ID {
					row.State, row.Desired = r.State, r.Desired
					if r.Deployed != nil {
						row.Deployed = *r.Deployed
					}
				}
			}
			if sync, ok := live.Sync[inst.ID]; ok && sync.Status != nil {
				row.Sync, row.SyncAt = *sync.Status, stamp(sync.At)
				if row.Sync == "changes" {
					row.SyncCounts = fmt.Sprintf("+%d ~%d -%d", sync.Summary.Added, sync.Summary.Changed, sync.Summary.Removed)
				}
			}
			if in.OnlyProblems && !row.problem() {
				continue
			}
			out.Releases = append(out.Releases, row)
		}
	}
	out.Total = len(out.Releases)
	out.Releases, out.Omitted = cut(out.Releases, maxReleases)
	return out, nil
}

func (i hfmInstallation) problem() bool {
	switch i.State {
	case "ok", "unknown", "pending":
		return i.Sync == "changes" || i.Sync == "error"
	}
	return true
}

func hfmDiffJob(ctx context.Context, c *client, id string) (*hfmJob, error) {
	var job hfmJob
	if err := c.call(ctx, "GET", "/hfm/api/jobs/"+id, nil, nil, &job); err != nil {
		return nil, err
	}
	if job.Kind != "diff" { // an apply the user ran: its output is not a diff
		return nil, errors.New("only diff jobs are available over MCP")
	}
	return &job, nil
}

// hfmWait polls the job until it ends or jobWait is over.
func hfmWait(ctx context.Context, c *client, id string, o Options) (hfmDiffOut, error) {
	deadline := time.Now().Add(jobWait)
	for {
		job, err := hfmDiffJob(ctx, c, id)
		if err != nil {
			return hfmDiffOut{}, err
		}
		if job.Status != "pending" && job.Status != "running" || time.Now().After(deadline) {
			return job.result(o), nil
		}
		select {
		case <-ctx.Done():
			return hfmDiffOut{}, ctx.Err()
		case <-time.After(jobPoll):
		}
	}
}

func (j *hfmJob) result(o Options) hfmDiffOut {
	out := hfmDiffOut{Job: j.ID, Status: j.Status, Error: text(j.Error), Runs: []hfmRun{}}
	same, failed := 0, false
	for _, r := range j.Runs {
		if r.Status == "no_changes" && len(j.Runs) > maxDiffTargets { // a scan: only what needs a look
			same++
			continue
		}
		failed = failed || r.Status == "error"
		run := hfmRun{Run: r.ID, Kind: r.Kind, Release: r.Name, Env: r.Env, Context: r.Context, Namespace: r.Namespace,
			Prod: r.Prod, Status: r.Status, Summary: r.Summary}
		if run.Release == "" {
			run.Release = r.Label
		}
		run.Summary.Resources, run.Omitted = cut(r.Summary.Resources, maxResources)
		out.Runs = append(out.Runs, run)
	}
	var omitted int
	out.Runs, omitted = cut(out.Runs, maxReleases)
	var notes []string
	if same > 0 {
		notes = append(notes, fmt.Sprintf("%d runs without changes are not listed.", same))
	}
	if omitted > 0 {
		notes = append(notes, fmt.Sprintf("%d more runs are not listed; use hfm_status to narrow down.", omitted))
	}
	if failed && !o.DiffText {
		notes = append(notes, "The user can read why a run failed in palamar (hfm, Jobs).")
	}
	out.Note = strings.Join(notes, " ")
	return out
}

func hfmText(ctx context.Context, c *client, in hfmTextIn) (hfmTextOut, error) {
	if in.Offset < 0 {
		return hfmTextOut{}, errors.New("offset must not be negative")
	}
	if _, err := hfmDiffJob(ctx, c, in.Job); err != nil {
		return hfmTextOut{}, err
	}
	// Mask from the first line: whether a line is secret can depend on the ones above it.
	var res struct {
		Status string   `json:"status"`
		Lines  []string `json:"lines"`
	}
	if err := c.call(ctx, "GET", "/hfm/api/jobs/"+in.Job+"/runs/"+in.Run, url.Values{"offset": {"0"}}, nil, &res); err != nil {
		return hfmTextOut{}, err
	}
	lines := maskLines(res.Lines)
	start := min(in.Offset, len(lines))
	end, size := start, 0
	for end < len(lines) && end-start < maxTextLines && (end == start || size+len(lines[end]) < maxTextBytes) {
		if len(lines[end]) > maxTextBytes {
			lines[end] = lines[end][:maxTextBytes] + " … [cut]"
		}
		size += len(lines[end]) + 1
		end++
	}
	out := hfmTextOut{Status: res.Status, Text: strings.Join(lines[start:end], "\n")}
	if end < len(lines) {
		out.Next = end
	}
	return out, nil
}

func hfmVersions(ctx context.Context, c *client, in hfmVersionsIn) (hfmVersionsOut, error) {
	if in.Check {
		var ignored any
		body := map[string]any{}
		if len(in.Indexes) > 0 {
			body["indexes"] = in.Indexes
		}
		if err := c.call(ctx, "POST", "/hfm/api/versions/check", nil, body, &ignored); err != nil {
			return hfmVersionsOut{}, err
		}
	}
	var res struct {
		Candidates []hfmVersion `json:"candidates"`
		Results    []hfmVersion `json:"results"`
	}
	if err := c.call(ctx, "GET", "/hfm/api/versions", nil, nil, &res); err != nil {
		return hfmVersionsOut{}, err
	}
	wanted := func(v hfmVersion) bool { return len(in.Indexes) == 0 || slices.Contains(in.Indexes, v.Index) }
	out := hfmVersionsOut{Releases: []hfmVersion{}}
	checked := map[int]bool{}
	for _, v := range res.Results {
		checked[v.Index] = true
		if wanted(v) {
			v.Error = maskText(v.Error)
			out.Releases = append(out.Releases, v)
		}
	}
	for _, v := range res.Candidates {
		if !checked[v.Index] && wanted(v) {
			out.Unchecked = append(out.Unchecked, v.Label)
		}
	}
	return out, nil
}
