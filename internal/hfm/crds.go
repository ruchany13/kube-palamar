package hfm

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// CRDFile is the name of the optional file next to the helmfile that lists CRDs Helm must not own.
const CRDFile = "crds.yaml"

const crdKind = "crds"

// crdSet is one entry of crds.yaml: a ref and the manifests (URLs or paths) that contain {ref}.
type crdSet struct {
	Ref     string            `yaml:"ref"`
	Sources []string          `yaml:"sources"`
	Extra   map[string]crdSet `yaml:"extra"`
	// ForceConflicts passes --force-conflicts, for CRDs that only kubectl manages (often first applied
	// client-side, which leaves "kubectl-client-side-apply" as the owner of their fields).
	ForceConflicts bool `yaml:"force_conflicts"`
}

// CRDSpec is the resolved list of manifests of one release, applied with one kubectl call.
type CRDSpec struct {
	Release        string
	Sources        []string
	ForceConflicts bool
}

// LoadCRDSpecs reads crds.yaml from dir. A missing file means no release has CRDs.
func LoadCRDSpecs(dir string) (map[string]CRDSpec, error) {
	path := filepath.Join(dir, CRDFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]CRDSpec{}, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseCRDSpecs(data, dir)
}

// ParseCRDSpecs resolves {ref} in every source. Extra sets come first (in name order): they are what the
// release's own CRDs build on, such as Gateway API under a gateway's CRDs. Relative paths are resolved
// against dir, like helmfile does for values files.
func ParseCRDSpecs(data []byte, dir string) (map[string]CRDSpec, error) {
	// A manifest that happens to be called crds.yaml is not hfm's list.
	var manifest struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
	}
	if yaml.Unmarshal(data, &manifest) == nil && manifest.APIVersion != "" && manifest.Kind != "" {
		return map[string]CRDSpec{}, nil
	}
	var raw map[string]crdSet
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, invalid("%s: %v", CRDFile, err)
	}
	out := map[string]CRDSpec{}
	for release, set := range raw {
		var sources []string
		names := make([]string, 0, len(set.Extra))
		for name := range set.Extra {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			s, err := resolveSources(set.Extra[name], dir, release+".extra."+name)
			if err != nil {
				return nil, err
			}
			sources = append(sources, s...)
		}
		s, err := resolveSources(set, dir, release)
		if err != nil {
			return nil, err
		}
		sources = append(sources, s...)
		if len(sources) == 0 {
			return nil, invalid("%s: %s has no sources", CRDFile, release)
		}
		force := set.ForceConflicts
		for _, x := range set.Extra {
			force = force || x.ForceConflicts // one kubectl call: the flag covers all sources
		}
		out[release] = CRDSpec{Release: release, Sources: sources, ForceConflicts: force}
	}
	return out, nil
}

func resolveSources(set crdSet, dir, where string) ([]string, error) {
	var out []string
	for _, src := range set.Sources {
		src = strings.TrimSpace(src)
		if strings.Contains(src, "{ref}") {
			if set.Ref == "" {
				return nil, invalid("%s: %s uses {ref} but sets no ref", CRDFile, where)
			}
			src = strings.ReplaceAll(src, "{ref}", set.Ref)
		}
		if src == "" {
			continue
		}
		if !strings.Contains(src, "://") && !filepath.IsAbs(src) {
			src = filepath.Join(dir, src)
		}
		out = append(out, src)
	}
	return out, nil
}

// crdCommand is the kubectl call of a CRD run: diff or apply, server-side so large CRDs fit. Without
// force_conflicts in crds.yaml a field owned by another manager stops the run instead of being taken.
func crdCommand(context, verb string, sources []string, force bool) []string {
	cmd := []string{"kubectl"}
	if context != "" {
		cmd = append(cmd, "--context", context)
	}
	cmd = append(cmd, verb, "--server-side")
	if force {
		cmd = append(cmd, "--force-conflicts")
	}
	for _, s := range sources {
		cmd = append(cmd, "-f", s)
	}
	return cmd
}

func crdInstallation(context, release string) string {
	return crdKind + ":" + context + "/" + release
}

var (
	// kubectl diff writes each object to a temporary LIVE-/MERGED- directory; the paths differ per run.
	// On Windows they have backslashes, and diff quotes a path with a space in it.
	crdTempPathRE = regexp.MustCompile(`(?:"[^"]*|\S*)[/\\](?:LIVE|MERGED)-\d+[/\\]+`)
	// The diffed file is named group.version.Kind.namespace.name, e.g.
	// apiextensions.k8s.io.v1.CustomResourceDefinition..gateways.gateway.networking.k8s.io
	crdFileRE = regexp.MustCompile(`^diff -u -N (?:"[^"]*|\S*)[/\\]LIVE-\d+[/\\]+\S*?\.([A-Z][A-Za-z0-9]*)\.([^.\s]*)\.([^\s"]+)"? `)
)

// ParseKubectlDiff summarizes `kubectl diff` output like ParseDiff does for helmfile: the body without the
// temporary paths (so equal diffs on different clusters get equal digests) and the changed objects.
func ParseKubectlDiff(lines []string) (string, map[string]any) {
	resources := []map[string]string{}
	counts := map[string]int{}
	body := make([]string, 0, len(lines))
	var current map[string]string
	for _, line := range lines {
		if m := crdFileRE.FindStringSubmatch(line); m != nil {
			current = map[string]string{"namespace": m[2], "name": m[3], "kind": m[1], "action": "changed"}
			counts["changed"]++
			if len(resources) < 500 {
				resources = append(resources, current)
			}
		} else if current != nil && strings.HasPrefix(line, "@@ -0,0 ") {
			counts["changed"]--
			counts["added"]++
			current["action"] = "added"
			current = nil
		} else if strings.HasPrefix(line, "@@") {
			current = nil
		}
		body = append(body, crdTempPathRE.ReplaceAllString(strings.TrimRight(line, " \t\r\n"), ""))
	}
	sum := sha256.Sum256([]byte(strings.Join(body, "\n")))
	return hex.EncodeToString(sum[:]), map[string]any{"added": counts["added"], "changed": counts["changed"], "removed": 0,
		"resources": resources}
}

// crdRuns adds one CRD run per kube context and release for the releases that crds.yaml lists. CRDs are
// cluster-scoped, so envs sharing a cluster share the run; prod if any of those envs is prod.
func (m *JobManager) crdRuns(runs []*Run) ([]*Run, error) {
	specs, err := LoadCRDSpecs(m.state.Cwd())
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, nil
	}
	byKey := map[string]*Run{}
	var out []*Run
	for _, r := range runs {
		spec, ok := specs[r.Name]
		if !ok {
			continue
		}
		key := crdInstallation(r.Context, r.Name)
		if c := byKey[key]; c != nil {
			c.Prod = c.Prod || r.Prod
			continue
		}
		c := &Run{ID: newID(), Kind: crdKind, Index: r.Index, Env: r.Env, Label: r.Label + " · CRDs", Context: r.Context,
			Name: r.Name, Installation: key, Prod: r.Prod, Status: "pending", Summary: map[string]any{},
			Sources: append([]string{}, spec.Sources...), ForceConflicts: spec.ForceConflicts}
		byKey[key] = c
		out = append(out, c)
	}
	return out, nil
}

func (r *Run) crdText() string {
	return fmt.Sprintf("%s / CRDs of %s (%d manifests)", contextOrDash(r.Context), r.Name, len(r.Sources))
}

func contextOrDash(c string) string {
	if c == "" {
		return "(current context)"
	}
	return c
}
