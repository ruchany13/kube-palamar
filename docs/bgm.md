# bgm: Budget Manager

[Türkçe](bgm_TR.md) | English

bgm answers two questions about an Azure subscription: what is in it, and what does it cost? Instead of a
list of hundreds of resources you see one row per kind (AKS, PostgreSQL, PVC, Redis, virtual network…)
with the number of resources and their cost over the last one, three or six months. Click a row to see the
resources behind it.

bgm only reads. It changes nothing in Azure or in your clusters, and nothing has to be installed in either.

This is the first version. Advice on what is too large or unused is not part of it yet.

## Before you start

bgm ships inside `palamar` (see the [README](../README.md)) and runs under http://127.0.0.1:8760/bgm/. If
your `palamar.yaml` has a `tools:` list, turn bgm on under **Tools** on the **⚙ Shared settings** page.
To run it on its own (port 8768), build it with Go 1.26 or newer:
`go install github.com/ruchany13/kube-palamar/cmd/bgm@latest`.

You need the Azure CLI, `az login` and two roles on the subscription:

| Role | For |
|---|---|
| Reader | the resources and the usage of PostgreSQL servers |
| Cost Management Reader | the costs. Without it the resources are listed without amounts |

bgm shows the subscriptions of the tenant you are logged in to. For another tenant, run
`az login --tenant <tenant>`.

`kubectl` is optional. Disks that AKS creates carry the name of their PVC in a tag, which bgm reads. For
the kube contexts in `palamar.yaml` it also runs `kubectl get pv`, which finds disks that were attached by
hand and volumes whose claim is gone (`Released`).

## The first page

Pick a subscription and a period. The resources appear first. The costs follow month by month: the first
time this can take a few minutes, because Azure limits how often costs may be read. Later visits are quick.

- **Last month** is the last finished month, and **Trend** compares it with the month before.
- **This month so far** is not finished and is never part of the period's total.
- **Only with a cost** hides kinds that cost nothing, such as virtual networks.
- A kind bgm has no name for is shown under its Azure type, so nothing is left out.

Every amount is in exactly one row, so the rows add up to the subscription's total. Three rows need a word:

- **AKS** holds what a cluster's node resource group contains: nodes, load balancers and public IPs, and the
  cluster's own fee. Click a cluster to see the parts.
- **PVC (disk)** holds the disks of PersistentVolumeClaims; they are not counted under AKS as well. Claims on
  Azure Files are not listed: Azure bills those per storage account, so they are under **Storage account**.
- **Not tied to a resource** holds charges Azure names no resource for, such as marketplace offers.

**not listed** marks a cost whose resource Azure does not list: it was deleted since, or it is a plan such as
Defender for Cloud.

## Details

Click a kind for its resources with one column per month, and a resource for its properties. A PostgreSQL
flexible server also shows CPU, memory, storage and connections of the last 30 days: the average, and the
highest value of any hour.

## Are the numbers right?

bgm shows the *actual cost*, before tax, in the billing currency. To compare, open **Cost analysis** in the
Azure portal for the same subscription and month and choose **Actual cost**. Reservations count in the month
they were bought. Azure adds charges with a delay, so the current month and the first days after a month's
end still change.

## What is stored

Costs are kept in `~/.local/state/bgm/costs` (or `$XDG_STATE_HOME/bgm/costs`), readable only by you: the IDs of
resources and their amounts per month. A finished month is read once more after it has settled, five days into the
next month, and never again. Other months are read at most once a day, or when you press **↻ Refresh**, but not more
than every 15 minutes. Delete the directory to start over.

## When something is missing

- **No costs … Cost Management Reader**: ask for that role on the subscription. In an Enterprise Agreement an
  administrator may also have to turn on that subscription owners see charges.
- **Azure limits how often costs can be read**: the limit is shared by everyone in the tenant. Months that were
  read are kept; press **↻ Refresh** later for the others.
- **Cluster … could not be read**: PVC names then come from the disks' tags. Everything else works.
