package kvm

import "testing"

// Files from before shared_scope and an environment's namespace went away open and save, and mean the same.
func TestEarlierKeysAreIgnored(t *testing.T) {
	const regex = `regex: "(?P<app>shop)-(?P<env>test|prod)--(?P<scope>web|shared)--(?P<key>.+)"`
	open := func(body string) (*client, *Source) {
		return files(t, body, newFake("shop-test--shared--Db--Pwd", "shop-test--web--Db--Pwd"), nil)
	}
	read := func(c *client) (out [3]string) {
		for i, p := range []string{"/api/vaults/kv-t/secrets/shop-test--shared--Db--Pwd", "/api/compare?app=shop&base=test", "/api/compare?app=shop&base=test&scope=shared"} {
			r := c.req("GET", p, nil, hd)
			eq(t, r.code, 200, p)
			out[i] = string(r.body)
		}
		return out
	}
	now, _ := open("products: {shop: {environments: {test: {vault: kv-t}, prod: {vault: kv-p}}}}\nnaming: {" + regex + "}\n")
	was, src := open("products: {shop: {environments: {test: {vault: kv-t, namespace: shop-test}, prod: {vault: kv-p, namespace: Not_checked}}}}\nnaming: {" + regex + ", shared_scope: shared}\n")
	eq(t, read(was), read(now), "names and comparison")
	_, sha, _ := src.Raw()
	r := was.req("PUT", "/api/settings", map[string]any{"sha": sha, "config": toSettingsJSON(src.Get())}, hd)
	eq(t, r.code, 200, "save: "+string(r.body))
	eq(t, read(was), read(now), "after saving")
}
