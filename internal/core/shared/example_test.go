package shared

import (
	"testing"

	"github.com/ruchany13/kube-palamar/internal/core/config"
)

func TestExampleFileIsValid(t *testing.T) {
	var c Config
	if found, err := config.LoadFile("../../../examples/palamar.yaml", &c); !found || err != nil {
		t.Fatalf("load: %v %v", found, err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if v := c.PGPView(); len(v.Products) != 1 || len(v.Servers) != 2 || len(c.KVM().Apps) != 1 {
		t.Fatalf("views: %+v", v)
	}
}
