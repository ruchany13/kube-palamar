package kvm

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
)

// clusters answers kubectl: the output by "<context> <resource and place>", or an error when it starts with "!".
type clusters struct {
	run.Runner
	answers map[string]string
	asked   chan string
}

func (c clusters) Run(cmd []string, _ string, _ time.Duration) run.Result {
	context, args := "", []string{}
	for i := 1; i < len(cmd); i++ {
		switch {
		case cmd[i] == "--context":
			i++
			context = cmd[i]
		case cmd[i] == "-o":
			i++
		case cmd[i] != "get" && !strings.HasPrefix(cmd[i], "--"):
			args = append(args, cmd[i])
		}
	}
	key := strings.TrimSpace(context + " " + strings.Join(args, " "))
	c.asked <- key
	out, ok := c.answers[key]
	if !ok {
		out = `{"items": []}`
	}
	if text, failed := strings.CutPrefix(out, "!"); failed {
		return run.Result{Code: 1, Stderr: text}
	}
	return run.Result{Stdout: out}
}

func newClusters(answers map[string]string) (*Kubectl, func() []string) {
	c := clusters{answers: answers, asked: make(chan string, 100)}
	return NewKubectl(c), func() []string {
		asked := []string{}
		for len(c.asked) > 0 {
			asked = append(asked, <-c.asked)
		}
		slices.Sort(asked)
		return asked
	}
}

func store(namespace, name, vault string) string {
	return `{"metadata": {"name": "` + name + `", "namespace": "` + namespace + `"}, "spec": {"provider": {"azurekv": {"vaultUrl": "https://` + vault + `.vault.azure.net/"}}}}`
}

func secretFrom(namespace, name, ref string) string {
	return `{"metadata": {"name": "` + name + `", "namespace": "` + namespace + `"}, "spec": {"secretStoreRef": ` + ref + `, "data": [{"remoteRef": {"key": "mail"}}]}}`
}

func list(items ...string) string { return `{"items": [` + strings.Join(items, ",") + `]}` }

const (
	shopURI  = "https://kv-shop.vault.azure.net/"
	otherURI = "https://KV-other.vault.azure.net"
)

func TestScanFindsBothKindsOfStores(t *testing.T) {
	kube, asked := newClusters(map[string]string{
		"config get-contexts":       "one\ntwo\ndown\nclosed\nhalf\nplain\n",
		"one clustersecretstore":    list(store("", "all", "kv-shop")),
		"two secretstore -A":        list(store("shop", "mine", "kv-shop"), store("other", "theirs", "kv-other")),
		"down clustersecretstore":   "!Unable to connect to the server: dial tcp: i/o timeout",
		"closed clustersecretstore": "!Error from server (Forbidden): clustersecretstores is forbidden",
		"closed secretstore -A":     "!Error from server (Forbidden): secretstores is forbidden",
		"half clustersecretstore":   list(store("", "all", "kv-other")),
		"half secretstore -A":       "!Error from server (Forbidden): secretstores is forbidden",
		"plain clustersecretstore":  `!error: the server doesn't have a resource type "clustersecretstore"`,
	})
	scan, err := kube.Scan("", false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, scan.of(shopURI), []Reader{{"one", []Store{{"", "all"}}}, {"two", []Store{{"shop", "mine"}}}}, "both kinds")
	eq(t, scan.of(otherURI), []Reader{{"two", []Store{{"other", "theirs"}}}, {"half", []Store{{"", "all"}}}}, "a store of the cluster without the right to list the others")
	eq(t, scan.Unreachable, []string{"down"}, "unreachable")
	eq(t, scan.Denied, []string{"closed", "half"}, "denied")

	asked()
	if _, err := kube.Scan("one", false); err != nil || len(asked()) != 0 {
		t.Fatal("what was seen is remembered")
	}
	if _, err := kube.Scan("down", false); err != nil || len(asked()) != 1 {
		t.Fatal("one that did not answer is asked again, and only once")
	}
}

func TestFindLooksAtTheStore(t *testing.T) {
	all := []string{
		secretFrom("shop", "local", `{"name": "mine"}`), // the kind left out is SecretStore
		secretFrom("shop", "cluster", `{"name": "mine", "kind": "ClusterSecretStore"}`),
		secretFrom("shop", "another", `{"name": "theirs", "kind": "SecretStore"}`),
		`{"metadata": {"name": "own", "namespace": "shop"}, "spec": {"secretStoreRef": {"name": "theirs"},
		  "data": [{"remoteRef": {"key": "mail"}, "sourceRef": {"storeRef": {"name": "mine", "kind": "SecretStore"}}}]}}`,
	}
	kube, asked := newClusters(map[string]string{
		"one externalsecret -n shop": list(all...),
		"one externalsecret -A":      list(append(all, secretFrom("other", "local", `{"name": "mine"}`))...),
	})
	find := func(stores ...Store) string {
		t.Helper()
		items, err := kube.Find("one", "mail", stores)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, x := range items {
			names = append(names, x["namespace"].(string)+"/"+x["name"].(string))
		}
		return strings.Join(names, " ")
	}
	eq(t, find(Store{"shop", "mine"}), "shop/local shop/own", "a SecretStore serves its namespace")
	eq(t, asked(), []string{"one externalsecret -n shop"}, "no other namespace is read")
	eq(t, find(Store{"", "mine"}), "shop/cluster", "a ClusterSecretStore of the same name")
	eq(t, find(Store{"", "mine"}, Store{"other", "mine"}), "shop/cluster other/local", "both")
	eq(t, find(), "shop/local shop/cluster shop/another shop/own other/local", "without a known store: by the secret's name")
}

func TestClustersAreReviewedBeforeTheyAreWritten(t *testing.T) {
	kube := &fakeKube{readers: []string{"one", "two"}, missed: Missed{Unreachable: []string{"down"}, Denied: []string{"closed"}}}
	c, src := files(t, "keyvault: {kube_contexts: {kv-t: down}}\n", newFake("a"), kube)
	var found struct {
		Vaults              map[string][]Reader
		Unreachable, Denied []string
	}
	c.req("GET", "/api/clusters", nil, hd).json(t, &found)
	eq(t, len(found.Vaults["kv-t"]), 2, "found")
	eq(t, found.Unreachable, []string{"down"}, "unreachable")
	eq(t, found.Denied, []string{"closed"}, "denied")
	eq(t, src.Get().KubeContexts, map[string]string{"kv-t": "down"}, "a search writes nothing")

	save := func(contexts map[string]string) int {
		t.Helper()
		var st map[string]any
		c.req("GET", "/api/settings", nil, hd).json(t, &st)
		config := st["config"].(map[string]any)
		config["kube_contexts"] = contexts
		return c.req("PUT", "/api/settings", map[string]any{"sha": st["sha"], "config": config}, hd).code
	}
	kube.scans = nil
	eq(t, save(map[string]string{"kv-t": "down"}), 200, "what the file says stays, reachable or not")
	eq(t, len(kube.scans), 0, "and no cluster is asked")
	eq(t, save(map[string]string{"kv-t": "down", "kv-core-01": "three"}), 502, "a cluster that is not known to read it")
	eq(t, save(map[string]string{"kv-t": "down", "kv-core-01": "two"}), 200, "a reader")
	eq(t, kube.scans, []string{"three", "two"}, "only the new one is checked")
	eq(t, src.Get().KubeContexts, map[string]string{"kv-t": "down", "kv-core-01": "two"}, "written")
	kube.missed = Missed{}
	eq(t, save(map[string]string{"kv-t": "three", "kv-core-01": "two"}), 400, "not a reader")
}

func TestASearchSaysWhatItMissed(t *testing.T) {
	kube := &fakeKube{readers: []string{"one"}, missed: Missed{Unreachable: []string{"down"}, Denied: []string{"closed"}}}
	c, _ := files(t, "keyvault: {kube_contexts: {kv-t: down}}\n", newFake("a"), kube)
	get := func(vault, more string) (code int, out struct {
		Contexts, Unreachable, Denied []string
		Choose                        bool
		Items                         []json.RawMessage
	}) {
		r := c.req("GET", "/api/vaults/"+vault+"/externalsecrets?name=a"+more, nil, hd)
		r.json(t, &out)
		return r.code, out
	}
	code, out := get("kv-t", "") // the cluster in the settings cannot be reached
	eq(t, code, 200, "answer")
	eq(t, len(out.Contexts)+len(out.Items), 0, "nothing is guessed")
	eq(t, out.Unreachable, []string{"down"}, "by name")
	_, out = get("kv-t", "&choose=true")
	eq(t, out.Choose, true, "another cluster than the one in the settings is not taken without asking")
	_, out = get("kv-core-01", "")
	eq(t, out.Contexts, []string{"one"}, "found")
	eq(t, out.Denied, []string{"closed"}, "said with a result too")
}
