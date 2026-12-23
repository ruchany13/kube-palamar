package pgp

import (
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/shared"
)

func TestExampleFileIsValid(t *testing.T) {
	src := NewSource("../../examples/pgp.yaml", shared.NewStore(t.TempDir()+"/none.yaml"))
	if err := ValidateView(src.View()); err != nil {
		t.Fatal(err)
	}
	inv, err := src.Inventory()
	if err != nil || len(inv.Products) != 1 || len(inv.Products[0].Envs) != 2 || len(inv.Products[0].Services) != 2 {
		t.Fatalf("inventory: %+v %v", inv, err)
	}
}
