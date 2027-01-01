package pgp

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"sort"
	"time"

	"github.com/ruchany13/kube-palamar/internal/core/run"
	"github.com/ruchany13/kube-palamar/internal/core/server"
)

// VaultLister finds the Key Vaults a connection string can be saved in. Its error says why there are none.
type VaultLister interface{ ListVaults() ([]string, error) }

// AzVaults asks the Azure CLI for the vaults of the selected subscription.
type AzVaults struct{ Runner run.Runner }

// ListVaults implements VaultLister.
func (a AzVaults) ListVaults() ([]string, error) {
	if _, err := exec.LookPath("az"); err != nil {
		return nil, server.Errf(http.StatusNotImplemented, "Key Vault needs the Azure CLI (az), which is not installed on this computer.")
	}
	res := a.Runner.Run([]string{"az", "keyvault", "list", "--query", "[].name", "-o", "json"}, "", time.Minute)
	if res.Code != 0 {
		return nil, server.Errf(http.StatusUnauthorized, "Azure did not list your Key Vaults. Sign in with `az login`, then try again.")
	}
	var names []string
	if err := json.Unmarshal([]byte(res.Stdout), &names); err != nil {
		return nil, server.Errf(http.StatusBadGateway, "Azure's list of Key Vaults could not be read: %v", err)
	}
	sort.Strings(names)
	return names, nil
}
