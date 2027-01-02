package kvm

import (
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/ruchany13/kube-palamar/internal/core/eso"
	"github.com/ruchany13/kube-palamar/internal/core/server"
	"github.com/ruchany13/kube-palamar/internal/core/shared"
	"github.com/ruchany13/kube-palamar/web"
)

const (
	maxBulk = 500
	// APIHeader must be on every API request (see server.Secure).
	APIHeader = "X-KVM"
)

func invalid(format string, a ...any) error {
	return server.Errf(http.StatusUnprocessableEntity, format, a...)
}

func checkName(name string) error {
	if !kvNameRE.MatchString(name) {
		return server.BadRequest("Invalid secret name.")
	}
	return nil
}

// builtName is a name built from the naming settings, or why there is none.
type builtName struct {
	Name  string   `json:"name"`
	ESO   *ESOName `json:"eso"`
	Error string   `json:"error,omitempty"`
}

func built(conv eso.Convention) func(string, error) builtName {
	return func(name string, err error) builtName {
		if err != nil {
			return builtName{Error: err.Error()}
		}
		n := conv.Parse(name)
		return builtName{Name: name, ESO: &n}
	}
}

// NewServer wires the kvm API and UI. kube may be nil (ESO features then report kubectl as missing).
// store backs the Settings page; nil makes it read-only.
func NewServer(backend Backend, kube Kube, cfg func() Config, hosts []string, store SettingsStore) http.Handler {
	// problem: the settings cannot be read now. Then nothing is known: every vault is production and protected.
	problem := func() error {
		if store == nil {
			return nil
		}
		return store.Problem()
	}
	mark := func(vault string) Mark {
		if problem() != nil {
			return Mark{State: markNew}
		}
		return cfg().mark(vault)
	}
	isProd := func(vault string) bool { return mark(vault).State != markTest }
	protected := func() bool { return problem() != nil || cfg().ProdConfirmationOn() }
	named := func(r *http.Request, vault string) error {
		if isProd(vault) && r.Header.Get("X-KVM-Confirm") != vault {
			return server.Errf(http.StatusPreconditionRequired, "PROD vault: type the vault name to confirm (%s).", vault)
		}
		return nil
	}
	// guard: changes in a production vault need its name in a header, unless the protection is turned off.
	guard := func(r *http.Request, vault string) error {
		if !protected() {
			return nil
		}
		return named(r, vault)
	}

	// A hand-written naming section that is wrong stops what depends on it, with the reason.
	naming := func() (eso.Convention, error) {
		if !cfg().NamingOn() {
			return eso.Convention{}, server.Conflict("Apps and environments are turned off in kvm's settings. Turn them on there to use this.")
		}
		conv, err := cfg().Naming.Resolve()
		if err != nil {
			return conv, invalid("%v", err)
		}
		return conv, nil
	}

	// ExternalSecrets are an extra: without kubectl, or turned off, the page does not offer them.
	external := func() error {
		if !cfg().ExternalSecretsOn() {
			return server.Conflict("Kubernetes is turned off in kvm's settings.")
		}
		if kube == nil || !kube.Available() {
			return server.Errf(http.StatusServiceUnavailable, "kubectl not found.")
		}
		return nil
	}

	// readers are the clusters to look in for a vault: the one in the settings, else, or with all, every one that reads
	// it. The one in the settings is taken without a check when none of its stores is known to read the vault.
	readers := func(vault string, all, refresh bool) ([]Reader, Missed, error) {
		chosen := cfg().KubeContexts[vault]
		if all {
			chosen = ""
		}
		scan, err := kube.Scan(chosen, refresh)
		found := scan.of(backend.VaultInfo(vault).URI)
		if err == nil && chosen != "" && len(found) == 0 && !contains(scan.Unreachable, chosen) {
			found = []Reader{{Context: chosen}}
		}
		return found, scan.Missed, err
	}
	// reads checks a cluster before it is written down for a vault.
	reads := func(context, vault string) error {
		if err := external(); err != nil {
			return err
		}
		if context == "" {
			return server.BadRequest("The context does not read this vault.")
		}
		scan, err := kube.Scan(context, false)
		switch {
		case err != nil:
			return err
		case len(scan.of(backend.VaultInfo(vault).URI)) > 0:
			return nil
		case len(scan.Unreachable) > 0:
			return server.Errf(http.StatusBadGateway, "%s cannot be reached, so kvm cannot check that it reads %s.", context, vault)
		case len(scan.Denied) > 0:
			return server.BadRequest("You may not list all stores of %s, so kvm cannot check that it reads %s.", context, vault)
		}
		return server.BadRequest("%s does not read %s.", context, vault)
	}

	mux := http.NewServeMux()
	h := func(pattern string, f func(r *http.Request) (any, error)) {
		mux.Handle(pattern, server.Handler(http.StatusBadGateway, func(r *http.Request) (any, error) {
			v, err := f(r)
			return v, HTTPError(err)
		}))
	}

	// ---- discovery -------------------------------------------------------
	h("GET /api/subscriptions", func(*http.Request) (any, error) { return backend.ListSubscriptions() })
	h("GET /api/subscriptions/{sub}/vaults", func(r *http.Request) (any, error) { return backend.ListVaults(r.PathValue("sub")) })

	// ---- secrets ---------------------------------------------------------
	h("GET /api/vaults/{vault}/secrets", func(r *http.Request) (any, error) {
		vault := r.PathValue("vault")
		view := cfg().NamingOn()
		var conv eso.Convention
		if view {
			var err error
			if conv, err = naming(); err != nil {
				return nil, err
			}
			conv = conv.In(vault, cfg().targets())
		}
		at, items, err := backend.ListSecrets(vault, r.URL.Query().Get("refresh") == "true")
		if err != nil {
			return nil, err
		}
		names := make([]string, len(items))
		rows := make([]map[string]any, len(items))
		for i, s := range items {
			names[i] = s.Name
			rows[i] = map[string]any{"name": s.Name, "version": s.Version, "enabled": s.Enabled, "created_on": s.CreatedOn,
				"updated_on": s.UpdatedOn, "expires_on": s.ExpiresOn, "not_before": s.NotBefore, "content_type": s.ContentType,
				"tags": s.Tags, "managed": s.Managed, "eso": nil}
			if view {
				rows[i]["eso"] = conv.Parse(s.Name)
			}
		}
		m := mark(vault)
		if m.State == markNew {
			m.Suggest = cfg().suggest(vault, names)
		}
		out := map[string]any{"vault": backend.VaultInfo(vault), "fetched_at": at, "prod": m.State != markTest, "mark": m, "naming": nil,
			"presets": Presets(nil, cfg().Filters, names), "secrets": rows}
		if view {
			out["naming"], out["presets"] = conv, Presets(&conv, cfg().Filters, names)
		}
		return out, nil
	})
	// Only the mutation guard classification; never secret values.
	h("GET /api/vaults/{vault}/write-status", func(r *http.Request) (any, error) {
		vault := r.PathValue("vault")
		return map[string]any{"vault": vault, "prod": isProd(vault), "confirm": isProd(vault) && protected()}, nil
	})

	// What the page offers before a vault is opened.
	state := func() (any, error) {
		c := cfg()
		out := map[string]any{"naming": c.NamingOn(), "external_secrets": external() == nil, "show_filters": c.FiltersOn(),
			"prod_confirmation": protected(), "file": fileOf(store), "error": nil}
		if err := problem(); err != nil {
			out["error"] = err.Error()
		}
		return out, nil
	}
	h("GET /api/state", func(*http.Request) (any, error) { return state() })
	// patch: the buttons outside the Settings page each change one thing in the file.
	patch := func(pattern string, f func(r *http.Request) (func(*Config) error, error)) {
		h(pattern, func(r *http.Request) (any, error) {
			if store == nil {
				return nil, server.Errf(http.StatusNotImplemented, "Settings are read-only here.")
			}
			change, err := f(r)
			if err != nil {
				return nil, err
			}
			if err := store.Patch(change); err != nil {
				return nil, err
			}
			return state()
		})
	}
	patch("PUT /api/vault-marks", func(r *http.Request) (func(*Config) error, error) {
		var body struct {
			Vaults map[string]string `json:"vaults"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Vaults) == 0 {
			return nil, invalid("vaults is required.")
		}
		return func(c *Config) error {
			for vault, m := range body.Vaults {
				if m != markTest && m != markProd {
					return invalid("A vault is test or prod.")
				}
				if m == markTest {
					if err := c.confirmTest(vault, r.Header.Get("X-KVM-Confirm")); err != nil {
						return err
					}
				}
				c.Marked[vault] = m
				is := func(v string) bool { return v == vault }
				c.ProdVaults, c.NonProdVaults = slices.DeleteFunc(c.ProdVaults, is), slices.DeleteFunc(c.NonProdVaults, is)
				if m == markTest {
					c.NonProdVaults = append(c.NonProdVaults, vault)
				} else {
					c.ProdVaults = append(c.ProdVaults, vault)
				}
			}
			return nil
		}, nil
	})
	patch("PUT /api/prod-confirmation", func(r *http.Request) (func(*Config) error, error) {
		var body struct {
			On *bool `json:"on"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.On == nil {
			return nil, invalid("on is required.")
		}
		if !*body.On && r.Header.Get("X-KVM-Confirm") != "OFF" {
			return nil, server.Errf(http.StatusPreconditionRequired, "Turning off the PROD confirmation has to be confirmed.")
		}
		return func(c *Config) error { c.ProdConfirmation = body.On; return nil }, nil
	})
	patch("PUT /api/filters", func(r *http.Request) (func(*Config) error, error) {
		var body struct {
			Show   *bool          `json:"show"`
			Filter *shared.Filter `json:"filter"`
			Remove string         `json:"remove"` // the pattern to forget
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		return func(c *Config) error {
			if body.Show != nil {
				c.ShowFilters = body.Show
			}
			list := []shared.Filter{}
			placed := false
			for _, f := range c.Filters {
				switch {
				case body.Remove != "" && f.Key() == (shared.Filter{Match: body.Remove}).Key():
				case body.Filter != nil && f.Key() == body.Filter.Key():
					list, placed = append(list, *body.Filter), true
				default:
					list = append(list, f)
				}
			}
			if body.Filter != nil && !placed {
				list = append(list, *body.Filter)
			}
			c.Filters = list
			return nil
		}, nil
	})
	patch("PUT /api/vault-context", func(r *http.Request) (func(*Config) error, error) {
		var body struct{ Vault, Context string }
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if err := external(); err != nil {
			return nil, err
		}
		if err := reads(body.Context, body.Vault); err != nil {
			return nil, err
		}
		return func(c *Config) error {
			if c.KubeContexts == nil {
				c.KubeContexts = map[string]string{}
			}
			c.KubeContexts[body.Vault] = body.Context
			return nil
		}, nil
	})

	// ---- settings ----------------------------------------------------------
	legacy := LegacyPath()
	h("GET /api/settings", func(*http.Request) (any, error) {
		if store == nil {
			return map[string]any{"writable": false, "config": toSettingsJSON(cfg())}, nil
		}
		st, err := settingsState(store, legacy)
		if err == nil {
			st.(map[string]any)["writable"] = true
		}
		return st, err
	})
	h("PUT /api/settings", func(r *http.Request) (any, error) {
		if store == nil {
			return nil, server.Errf(http.StatusNotImplemented, "Settings are read-only here.")
		}
		body := struct {
			SHA    string       `json:"sha"`
			Config settingsJSON `json:"config"`
		}{}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		body.Config.ProdConfirmation = nil // has its own question
		for _, vault := range body.Config.NonProdVaults {
			if err := cfg().confirmTest(vault, r.Header.Get("X-KVM-Confirm")); err != nil {
				return nil, err
			}
		}
		var earlier Config // what the earlier tools' file says may be imported as it is
		now := cfg().KubeContexts
		for _, vault := range sortedKeys(body.Config.KubeContexts) {
			context := body.Config.KubeContexts[vault]
			if context == now[vault] {
				continue
			}
			if earlier.KubeContexts == nil {
				earlier, _ = ImportLegacy(legacy)
			}
			if context != "" && earlier.KubeContexts[vault] == context {
				continue
			}
			if err := reads(context, vault); err != nil {
				return nil, err
			}
		}
		if err := store.Save(body.Config.config(), body.SHA); err != nil {
			return nil, err
		}
		st, err := settingsState(store, legacy)
		if err == nil {
			st.(map[string]any)["writable"] = true
		}
		return st, err
	})
	// The earlier tools' settings, converted; the page shows them for review and saving.
	h("GET /api/settings/legacy", func(*http.Request) (any, error) {
		c, err := ImportLegacy(legacy)
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": legacy, "config": toSettingsJSON(c)}, nil
	})

	// ---- env comparison (names only) --------------------------------------
	h("GET /api/compare/apps", func(*http.Request) (any, error) {
		out := []map[string]any{}
		for _, a := range cfg().Apps {
			out = append(out, map[string]any{"app": a.Name, "envs": a.Envs})
		}
		return out, nil
	})
	h("GET /api/compare", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		app, base, scope := q.Get("app"), q.Get("base"), q.Get("scope")
		conv, err := naming()
		if err != nil {
			return nil, err
		}
		envs, ok := cfg().Apps.Find(app)
		if !ok || len(envs) == 0 {
			return nil, server.NotFound("App '%s' is not defined in the config (apps:).", app)
		}
		found := false
		var vaults []string
		seen := map[string]bool{}
		for _, e := range envs {
			found = found || e.Env == base
			if !seen[e.Vault] {
				seen[e.Vault] = true
				vaults = append(vaults, e.Vault)
			}
		}
		if !found {
			return nil, server.BadRequest("Env '%s' is not defined for %s.", base, app)
		}
		type loaded struct {
			items []SecretProps
			err   string
		}
		results := make([]loaded, len(vaults))
		var wg sync.WaitGroup
		for i, v := range vaults {
			wg.Add(1)
			go func(i int, v string) {
				defer wg.Done()
				_, items, err := backend.ListSecrets(v, q.Get("refresh") == "true")
				if err != nil {
					results[i].err = Message(err)
					return
				}
				results[i].items = items
			}(i, v)
		}
		wg.Wait()
		byVault := map[string]loaded{}
		for i, v := range vaults {
			byVault[v] = results[i]
		}
		cols := make([]CompareEnv, len(envs))
		for i, e := range envs {
			l := byVault[e.Vault]
			cols[i] = CompareEnv{Env: e.Env, Vault: e.Vault, Items: l.items, Error: l.err}
		}
		out := CompareEnvs(conv, app, cols, base, scope)
		out["naming"] = conv
		return out, nil
	})

	h("GET /api/vaults/{vault}/secrets/{name}", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		props, err := backend.GetSecretProps(vault, name)
		if err != nil {
			return nil, err
		}
		versions, err := backend.ListVersions(vault, name)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"props": props, "versions": versions, "eso": nil, "related": nil}
		if cfg().NamingOn() {
			conv, err := naming()
			if err != nil {
				return nil, err
			}
			conv = conv.In(vault, cfg().targets())
			out["eso"], out["related"] = conv.Parse(name), Related(conv, name, backend.CachedNames(vault))
		}
		return out, nil
	})
	h("GET /api/vaults/{vault}/secrets/{name}/value", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		value, err := backend.GetValue(vault, name, r.URL.Query().Get("version"))
		if err != nil {
			return nil, err
		}
		return map[string]string{"value": value}, nil
	})
	h("PUT /api/vaults/{vault}/secrets/{name}", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		body := struct {
			Value        string            `json:"value"`
			ContentType  *string           `json:"content_type"`
			Tags         map[string]string `json:"tags"`
			KeepMetadata *bool             `json:"keep_metadata"`
		}{}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.Value == "" {
			return nil, invalid("value: must not be empty.")
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		contentType, tags := body.ContentType, body.Tags
		if (body.KeepMetadata == nil || *body.KeepMetadata) && backend.CachedNames(vault)[name] {
			if cur, err := backend.GetSecretProps(vault, name); err == nil {
				if contentType == nil {
					contentType = cur.ContentType
				}
				if tags == nil {
					tags = cur.Tags
				}
			}
		}
		return backend.SetSecret(vault, name, body.Value, contentType, tags)
	})
	h("PATCH /api/vaults/{vault}/secrets/{name}", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.Enabled == nil {
			return nil, invalid("enabled is required.")
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		return backend.SetEnabled(vault, name, *body.Enabled)
	})
	h("DELETE /api/vaults/{vault}/secrets/{name}", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		if err := backend.Delete(vault, name); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
	h("POST /api/vaults/{vault}/bulk", func(r *http.Request) (any, error) {
		vault := r.PathValue("vault")
		var body struct {
			Action string   `json:"action"`
			Names  []string `json:"names"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if body.Action != "delete" && body.Action != "disable" && body.Action != "enable" {
			return nil, invalid("action: delete, disable or enable.")
		}
		if len(body.Names) == 0 || len(body.Names) > maxBulk {
			return nil, invalid("names: 1-%d items required.", maxBulk)
		}
		var names []string
		seen := map[string]bool{}
		for _, n := range body.Names {
			if err := checkName(n); err != nil {
				return nil, err
			}
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		results := backend.Bulk(vault, body.Action, names)
		ok := 0
		for _, res := range results {
			if res.OK {
				ok++
			}
		}
		return map[string]any{"results": results, "ok": ok, "failed": len(results) - ok}, nil
	})
	// Names are built here only, and read back before the page may use them. A target that fails has an error.
	h("POST /api/build-name", func(r *http.Request) (any, error) {
		var body struct {
			Targets []struct{ App, Env, Group string }
			Scope   string
			Key     string
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if len(body.Targets) > maxBulk {
			return nil, invalid("targets: at most %d.", maxBulk)
		}
		conv, err := naming()
		if err != nil {
			return nil, err
		}
		out := []builtName{}
		for _, t := range body.Targets {
			if t.Group != "" {
				out = append(out, built(conv)(conv.GroupSecret(t.Group, body.Scope, body.Key)))
			} else {
				b := built(conv)(conv.AppSecret(t.App, t.Env, body.Scope, body.Key))
				if b.ESO != nil {
					b.ESO.Env = t.Env // also when the name does not say it
				}
				out = append(out, b)
			}
		}
		return map[string]any{"names": out}, nil
	})
	// Explaining the layout of the names with an example: a preview of the choices, and saving them.
	h("POST /api/layout", func(r *http.Request) (any, error) {
		var body layoutRequest
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		_, items, err := backend.ListSecrets(body.Vault, false)
		if err != nil {
			return nil, err
		}
		names := make([]string, len(items))
		for i, s := range items {
			names[i] = s.Name
		}
		return cfg().previewLayout(body, names), nil
	})
	h("PUT /api/layout", func(r *http.Request) (any, error) {
		var body layoutRequest
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if err := saveLayout(store, body); err != nil {
			return nil, err
		}
		return state()
	})

	// ---- soft-deleted ----------------------------------------------------
	h("GET /api/vaults/{vault}/deleted", func(r *http.Request) (any, error) { return backend.ListDeleted(r.PathValue("vault")) })
	h("POST /api/vaults/{vault}/deleted/{name}/recover", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		return backend.Recover(vault, name)
	})
	h("DELETE /api/vaults/{vault}/deleted/{name}", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.PathValue("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		if err := named(r, vault); err != nil { // cannot be undone: asked also without the protection
			return nil, err
		}
		if err := backend.Purge(vault, name); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})

	// ---- ESO / kubectl ---------------------------------------------------
	// Which cluster reads which vault. The page shows it for review; nothing is written here.
	h("GET /api/clusters", func(*http.Request) (any, error) {
		if err := external(); err != nil {
			return nil, err
		}
		scan, err := kube.Scan("", true)
		if err != nil {
			return nil, err
		}
		vaults := map[string][]Reader{}
		for host, found := range scan.Readers {
			vault, _, _ := strings.Cut(host, ".")
			if hostOf(backend.VaultInfo(vault).URI) == host {
				vaults[vault] = found
			}
		}
		return struct {
			Vaults map[string][]Reader `json:"vaults"`
			Missed
		}{vaults, scan.Missed}, nil
	})
	h("GET /api/vaults/{vault}/externalsecrets", func(r *http.Request) (any, error) {
		vault, name := r.PathValue("vault"), r.URL.Query().Get("name")
		if err := checkName(name); err != nil {
			return nil, err
		}
		if err := external(); err != nil {
			return nil, err
		}
		q := r.URL.Query()
		choose := q.Get("choose") == "true"
		readers, missed, err := readers(vault, choose, q.Get("refresh") == "true")
		if err != nil {
			return nil, err
		}
		contexts := []string{}
		for _, x := range readers {
			contexts = append(contexts, x.Context)
		}
		out := struct {
			Contexts []string         `json:"contexts"`
			Choose   bool             `json:"choose,omitempty"`
			Items    []map[string]any `json:"items"`
			Detail   string           `json:"detail,omitempty"`
			Missed
		}{contexts, false, []map[string]any{}, "", missed}
		chosen := cfg().KubeContexts[vault]
		switch {
		case len(readers) > 1, choose && len(readers) == 1 && chosen != "" && contexts[0] != chosen:
			out.Choose = true // the page asks once; the answer is kept in the settings
		case len(readers) == 1:
			if out.Items, err = kube.Find(contexts[0], name, readers[0].Stores); err != nil {
				return nil, err
			}
		case chosen == "" || choose:
			out.Detail = "No cluster was found that reads this vault."
		}
		return out, nil
	})
	h("POST /api/vaults/{vault}/force-sync", func(r *http.Request) (any, error) {
		vault := r.PathValue("vault")
		var body struct{ Context, Namespace, Name, Secret string }
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		if err := checkName(body.Secret); err != nil {
			return nil, err
		}
		if err := guard(r, vault); err != nil {
			return nil, err
		}
		if err := external(); err != nil {
			return nil, err
		}
		all, missed, err := readers(vault, false, false)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all, func(x Reader) bool { return x.Context == body.Context })
		if i < 0 {
			if contains(missed.Unreachable, body.Context) {
				return nil, server.Errf(http.StatusBadGateway, "%s cannot be reached.", body.Context)
			}
			return nil, server.BadRequest("The context does not read this vault.")
		}
		matches, err := kube.Find(body.Context, body.Secret, all[i].Stores)
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			if m["namespace"] == body.Namespace && m["name"] == body.Name {
				return kube.ForceSync(body.Context, body.Namespace, body.Name)
			}
		}
		return nil, server.BadRequest("The ExternalSecret does not read the selected vault secret.")
	})

	// ---- static ----------------------------------------------------------
	ui := web.Sub("kvm")
	mux.Handle("GET /static/", http.StripPrefix("/static/", server.Static(ui)))
	mux.Handle("GET /kit/", http.StripPrefix("/kit/", server.Static(web.Sub("kit"))))
	mux.Handle("GET /{$}", server.File(ui, "index.html"))
	mux.Handle("/api/", server.Handler(http.StatusNotFound, func(*http.Request) (any, error) { return nil, server.NotFound("Not found") }))

	return server.Secure(mux, server.Options{APIHeader: APIHeader, Hosts: hosts})
}
