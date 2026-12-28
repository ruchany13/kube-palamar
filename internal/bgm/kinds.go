package bgm

import "strings"

// kind is one row of the first page: resources of these types together.
type kind struct {
	key, label, group string
	types             []string // lowercase
}

const (
	kindAKS        = "aks"
	kindPVC        = "pvc"
	kindPostgres   = "postgresql"
	kindUnassigned = "unassigned"

	typeAKS      = "microsoft.containerservice/managedclusters"
	typeDisk     = "microsoft.compute/disks"
	typeScaleSet = "microsoft.compute/virtualmachinescalesets"
	typePostgres = "microsoft.dbforpostgresql/flexibleservers"
)

// kinds names the common types. A type that is not here gets a row of its own under its Azure name, so
// nothing is hidden because this list does not know it.
var kinds = []kind{
	{kindAKS, "AKS", "Compute", []string{typeAKS}},
	{"vm", "Virtual machine", "Compute", []string{"microsoft.compute/virtualmachines"}},
	{"vmss", "VM scale set", "Compute", []string{typeScaleSet}},
	{"appplan", "App Service plan", "Compute", []string{"microsoft.web/serverfarms"}},
	{"webapp", "Web app / Function", "Compute", []string{"microsoft.web/sites"}},
	{"containerapp", "Container app", "Compute", []string{"microsoft.app/containerapps", "microsoft.app/managedenvironments"}},
	{"acr", "Container registry", "Compute", []string{"microsoft.containerregistry/registries"}},

	{kindPostgres, "PostgreSQL", "Databases", []string{typePostgres, "microsoft.dbforpostgresql/servers", "microsoft.dbforpostgresql/servergroupsv2"}},
	{"mysql", "MySQL", "Databases", []string{"microsoft.dbformysql/flexibleservers", "microsoft.dbformysql/servers"}},
	{"sqldb", "SQL database", "Databases", []string{"microsoft.sql/servers/databases", "microsoft.sql/servers/elasticpools", "microsoft.sql/managedinstances"}},
	{"sqlserver", "SQL server", "Databases", []string{"microsoft.sql/servers"}},
	{"cosmos", "Cosmos DB", "Databases", []string{"microsoft.documentdb/databaseaccounts"}},
	{"redis", "Redis", "Databases", []string{"microsoft.cache/redis", "microsoft.cache/redisenterprise"}},

	{kindPVC, "PVC (disk)", "Storage", nil},
	{"disk", "Managed disk", "Storage", []string{typeDisk}},
	{"snapshot", "Disk snapshot", "Storage", []string{"microsoft.compute/snapshots"}},
	{"storage", "Storage account", "Storage", []string{"microsoft.storage/storageaccounts"}},
	{"backup", "Backup vault", "Storage", []string{"microsoft.recoveryservices/vaults", "microsoft.dataprotection/backupvaults"}},

	{"vnet", "Virtual network", "Networking", []string{"microsoft.network/virtualnetworks"}},
	{"publicip", "Public IP", "Networking", []string{"microsoft.network/publicipaddresses", "microsoft.network/publicipprefixes"}},
	{"lb", "Load balancer", "Networking", []string{"microsoft.network/loadbalancers"}},
	{"appgw", "Application gateway", "Networking", []string{"microsoft.network/applicationgateways"}},
	{"natgw", "NAT gateway", "Networking", []string{"microsoft.network/natgateways"}},
	{"vpngw", "VPN / ExpressRoute gateway", "Networking", []string{"microsoft.network/virtualnetworkgateways"}},
	{"firewall", "Firewall", "Networking", []string{"microsoft.network/azurefirewalls"}},
	{"bastion", "Bastion", "Networking", []string{"microsoft.network/bastionhosts"}},
	{"endpoint", "Private endpoint", "Networking", []string{"microsoft.network/privateendpoints"}},
	{"frontdoor", "Front Door / CDN", "Networking", []string{"microsoft.cdn/profiles", "microsoft.network/frontdoors"}},
	{"dns", "DNS zone", "Networking", []string{"microsoft.network/dnszones", "microsoft.network/privatednszones"}},
	{"nic", "Network interface", "Networking", []string{"microsoft.network/networkinterfaces"}},
	{"nsg", "Network security group", "Networking", []string{"microsoft.network/networksecuritygroups"}},

	{"loganalytics", "Log Analytics", "Monitoring", []string{"microsoft.operationalinsights/workspaces"}},
	{"appinsights", "Application Insights", "Monitoring", []string{"microsoft.insights/components"}},
	{"prometheus", "Azure Monitor workspace", "Monitoring", []string{"microsoft.monitor/accounts"}},
	{"grafana", "Managed Grafana", "Monitoring", []string{"microsoft.dashboard/grafana"}},

	{"servicebus", "Service Bus", "Messaging", []string{"microsoft.servicebus/namespaces"}},
	{"eventhub", "Event Hubs", "Messaging", []string{"microsoft.eventhub/namespaces"}},

	{"keyvault", "Key Vault", "Security", []string{"microsoft.keyvault/vaults"}},
	{"identity", "Managed identity", "Security", []string{"microsoft.managedidentity/userassignedidentities"}},

	{kindReservation, "Reservation", "Other", []string{typeReservation}},
	{"saas", "Marketplace SaaS", "Other", []string{"microsoft.saas/resources"}},
	{kindUnassigned, "Not tied to a resource", "Other", nil},
}

var (
	kindByType = map[string]*kind{}
	kindByKey  = map[string]*kind{}
)

func init() {
	for i := range kinds {
		k := &kinds[i]
		kindByKey[k.key] = k
		for _, t := range k.types {
			kindByType[t] = k
		}
	}
}

func kindOf(resourceType string) kind {
	t := strings.ToLower(resourceType)
	if k := kindByType[t]; k != nil {
		return *k
	}
	return kind{key: t, label: strings.TrimPrefix(t, "microsoft."), group: "Other"}
}

// resourceID is a parsed Azure resource ID; its parts are lowercase except for name.
type resourceID struct{ group, kind, name string }

func parseID(id string) resourceID {
	var r resourceID
	parts := strings.Split(strings.Trim(id, "/"), "/")
	provider := -1
	for i, p := range parts {
		switch strings.ToLower(p) {
		case "resourcegroups":
			if i+1 < len(parts) && r.group == "" {
				r.group = strings.ToLower(parts[i+1])
			}
		case "providers":
			provider = i
		}
	}
	r.name = parts[len(parts)-1]
	if provider >= 0 && provider+1 < len(parts) {
		types := []string{parts[provider+1]}
		for i := provider + 2; i < len(parts); i += 2 {
			types = append(types, parts[i])
		}
		r.kind = strings.ToLower(strings.Join(types, "/"))
	}
	return r
}

// parentID drops the last type/name pair, or returns "" when id is a top-level resource.
func parentID(id string) string {
	i := strings.LastIndex(strings.ToLower(id), "/providers/")
	if i < 0 {
		return ""
	}
	parts := strings.Split(id[i+len("/providers/"):], "/") // namespace, type, name, type, name…
	if len(parts) < 5 {
		return ""
	}
	return id[:i] + "/providers/" + strings.Join(parts[:len(parts)-2], "/")
}
