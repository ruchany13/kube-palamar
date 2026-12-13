package hfm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func TestHelmfilePathOrder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PALAMAR_CONFIG_DIR", dir)
	t.Setenv("HFM_FILE", "")
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "hfm.yaml"), []byte("file: /own/helmfile.yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := shared.NewStore(filepath.Join(dir, "palamar.yaml"))
	tool := Setup(store)
	check := func(want string, wantExplicit bool) {
		t.Helper()
		got, explicit, err := tool.HelmfilePath()
		if err != nil || got != want || explicit != wantExplicit {
			t.Fatalf("got %q %v %v, want %q %v", got, explicit, err, want, wantExplicit)
		}
	}
	check("/own/helmfile.yaml", false) // no shared file: hfm.yaml
	if err := os.WriteFile(store.File(), []byte("helmfile: {file: /shared/helmfile.yaml}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("/shared/helmfile.yaml", false) // the shared file wins over hfm.yaml
	t.Setenv("HFM_FILE", "/env/helmfile.yaml")
	check("/env/helmfile.yaml", true)
	tool.File = "/flag/helmfile.yaml"
	check("/flag/helmfile.yaml", true)
}
