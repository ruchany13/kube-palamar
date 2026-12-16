package hfm

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

// A diff or helm list against a cluster that cannot be reached hangs for 30–60 s before it fails, so jobs
// and the cluster status first ask each kube context for its version with a short timeout.
const reachTimeout = 5 * time.Second

// Output of kubectl, helm or helmfile when the API server could not be reached at all (as opposed to
// errors from a reachable cluster, such as RBAC or a bad chart).
var unreachableMarks = []string{
	"unable to connect to the server", "cluster unreachable", "dial tcp", "i/o timeout", "connection refused",
	"no such host", "no route to host", "network is unreachable", "context deadline exceeded",
	"client.timeout exceeded", "tls handshake timeout",
}

func looksUnreachable(output string) bool {
	low := strings.ToLower(output)
	for _, m := range unreachableMarks {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

// contextName is how messages name a kube context; "" is the current context.
func contextName(context string) string {
	if context == "" {
		return "(current context)"
	}
	return context
}

func unreachableMessage(context string) string {
	return "cluster unreachable: " + contextName(context)
}

func probeCommand(context string) []string {
	cmd := []string{"kubectl"}
	if context != "" {
		cmd = append(cmd, "--context", context)
	}
	return append(cmd, "version", "--request-timeout", fmt.Sprintf("%ds", int(reachTimeout.Seconds())))
}

// probeContext returns why the context's API server cannot be reached, or "" when it can (or when that
// cannot be told: without kubectl, or on an error that is not about the connection, the real command runs
// and reports it).
func probeContext(r run.Runner, context string) string {
	res := r.Run(probeCommand(context), "", reachTimeout+3*time.Second)
	if res.Code == 0 || res.Code == 127 {
		return ""
	}
	out := probeError(res.Output())
	if res.Code != 124 && !looksUnreachable(out) {
		return ""
	}
	if out == "" {
		out = "no answer"
	}
	return tailStr(out, 500)
}

// probeContexts checks each distinct context once, in parallel; the result holds only unreachable ones.
func probeContexts(r run.Runner, contexts []string) map[string]string {
	seen := map[string]bool{}
	var uniq []string
	for _, c := range contexts {
		if !seen[c] {
			seen[c] = true
			uniq = append(uniq, c)
		}
	}
	var mu sync.Mutex
	out := map[string]string{}
	var wg sync.WaitGroup
	for _, c := range uniq {
		wg.Add(1)
		go func(c string) {
			defer wg.Done()
			if why := probeContext(r, c); why != "" {
				mu.Lock()
				out[c] = why
				mu.Unlock()
			}
		}(c)
	}
	wg.Wait()
	return out
}

// probeError drops the client's own version lines that `kubectl version` prints before the error.
func probeError(output string) string {
	var keep []string
	for _, line := range strings.Split(output, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "Client Version:") || strings.HasPrefix(t, "Kustomize Version:") {
			continue
		}
		keep = append(keep, t)
	}
	return strings.Join(keep, "\n")
}
