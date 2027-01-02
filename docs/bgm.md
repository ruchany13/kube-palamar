# bgm: Budget Manager

[Türkçe](bgm_TR.md) | English

bgm answers two questions about your Azure subscriptions: what is in them, and what does it cost? Instead of a
list of hundreds of resources you see one row per kind (AKS, PostgreSQL, PVC, Redis, virtual network…)
with the number of resources and their cost over the last one, three or six months. Click a row to see the
resources behind it.

![The first page of bgm: one row per kind of resource, with the number and the cost](images/bgm.png)

bgm only reads. It changes nothing in Azure or in your clusters, and nothing has to be installed in either.

A [report](#report) says what was spent, on what, and what changed, on one page, as a PDF or in Excel.
[Recommendations](#recommendations) say what could be done to pay less, how much it would save and why. bgm does not
forecast costs.

## Before you start

bgm ships inside `palamar` (see the [README](../README.md)) and runs under http://127.0.0.1:8760/bgm/. If
your `palamar.yaml` has a `tools:` list, turn bgm on under **Tools** on the **Shared settings** page.
To run it on its own (port 8768), build it with Go 1.26 or newer:
`go install github.com/ruchany13/kube-palamar/cmd/bgm@latest`.

You need the Azure CLI, `az login` and two roles on the subscription:

| Role | For |
|---|---|
| Reader | the resources and the usage of clusters and PostgreSQL servers |
| Cost Management Reader | the costs. Without it the resources are listed without amounts |
| Reservations Reader (optional, in the tenant) | expiry and usage of [reservations](#reservations) |

bgm shows the subscriptions of the tenant you are logged in to. For another tenant, run
`az login --tenant <tenant>`.

`kubectl` is optional. Disks that AKS creates carry the name of their PVC in a tag, which bgm reads. For
the kube contexts in `palamar.yaml` it also runs `kubectl get pv`, which finds disks that were attached by
hand and volumes whose claim is gone (`Released`).

## The first page

Pick a period and the subscriptions. **All subscriptions** in the menu shows them together; to see one or some, tick
them and press **Show**. The page then adds them up,
starts with what each one costs, and says under every resource where it is. A subscription whose costs you may
not read, or that is billed in another currency, is not in the totals, and the page says so.

The resources appear first. The costs follow month by month: the first time this can take a few minutes per
subscription, because Azure limits how often costs may be read. Later visits are quick.

- **Last month** is the last finished month, and **Trend** compares it with the month before.
- **This month so far** is not finished and is never part of the period's total.
- **6-month average** (or 3-month) is the period's total divided by its months. A resource younger than the period
  counts as zero in the months before it, so its average is lower than what it costs per month today.
- **Share** is the kind's part of the period's total.
- What costs nothing, such as a virtual network, is not shown. Untick **Hide free ones** to see it; kinds that cost
  nothing then share the row **Without a cost**. A search finds free ones too.
- A kind bgm has no name for is shown under its Azure type, so nothing is left out.

Every amount is in exactly one row, so the rows add up to the total. Three rows need a word:

- **AKS** holds what a cluster's node resource group contains: nodes, load balancers and public IPs, and the
  cluster's own fee. Click a cluster to see the parts.
- **PVC (disk)** holds the disks of PersistentVolumeClaims; they are not counted under AKS as well. Claims on
  Azure Files are not listed: Azure bills those per storage account, so they are under **Storage account**.
- **Not tied to a resource** holds charges Azure names no resource for, such as marketplace offers.

### No longer in Azure

Resources that were deleted still cost money in the months before. They stay in the totals, so the numbers match the
bill, but they are out of sight: every list has them in one closed row at the end, **No longer in Azure**. Click it to
see each one, the newest first, with

- **deleted 6 Nov 2026** when Azure still knows the day. It keeps deletions for 90 days, and bgm keeps the days it found
  on this computer, so they are not lost afterwards.
- **last charge Oct 2026** otherwise. The resource may have existed for longer than it was charged. **Deleted** then
  means that it is certain, because Azure lists every disk, and **probably deleted** that Azure may leave some of that
  kind out.

## Details

Click a kind for its resources. Under each name is what it is: the namespace, cluster and size of a PVC, the version
and size of a PostgreSQL server. The small columns show its months, the last one being the month so far; hold the
mouse over them for the amounts. A yellow label is a state to look at, such as **Unattached**: no node uses the disk,
and it is charged all the same. A grey one says that the resource was deleted. On a small screen the lists leave out the
small columns, the share and the average, and on a phone also without the trend.

Click a resource for its own page: the cost of each month, its properties, and for a cluster what its cost is
made of, by kind. Click a kind of part to see each one. **Esc**, the button on top and the browser's back button lead back.

A cluster shows its **node pools**: how many nodes each has now and the limits of its autoscaler, how the number of
nodes went up and down in the last 30 days, their CPU and memory, and the cost of the pool with the disks of its nodes.
The average starts with the first node, so a new pool does not look smaller than it is.

Click a pool to see its machines, which Azure keeps in a scale set, and the disks of its nodes. A scale set stays the
same through upgrades and autoscaling. If the pool was deleted and made again, the ones before are under **Earlier scale
sets**, with their own disks. The number beside **Disks of the nodes** counts every disk that was charged in the
months bgm read, not the disks that exist: each new node gets its own OS disk, and the autoscaler and upgrades replace
nodes. The machines include their share of the [reservations](#reservations) that
cover them.

A PostgreSQL flexible server also shows CPU, memory, storage and
connections of the last 30 days: the average (the bar), and the highest value of any hour (the mark).

## Reservations

A reservation is a promise to Azure to use a kind of machine or database for one or three years, for a lower price.
You pay it every month, used or not, and what it covers is then charged at zero. In the portal that makes a cluster
look cheap and the reservation expensive.

bgm puts the price where it was used. Azure bills how many hours of a reservation every resource used, and bgm divides
the month's price by them: a cluster, a node pool or a database shows its full cost, with a line that says how much of
it comes from reservations. What nothing used stays under **Unused reservations**: that is money for nothing.

- Nothing is added or lost. The total is that of the bill, and so is that of each subscription.
- A reservation of a VM size covers its own size first and then the other sizes of the same series, by their cores.
- A reservation may be paid by one subscription and used by another. Show both together to see it where it was used.
  In a single subscription, what others used counts as unused.
- A reservation that was paid up front for all its years is not divided, because its price belongs to no month. Nor is
  one with only one monthly payment so far.
- In the month so far the unused part is too high by a day or two, because Azure reports usage late.

Azure does not list reservations as resources, so bgm shows the orders it finds in the costs: what each one covers and its
term come from the bill and need no other role.

Quantity, expiry date, renewal and how much of it was used in the last 7 and 30 days need the **Reservations
Reader** role in the tenant, or Reader on the reservation order. Someone who is Reservations Administrator or User
Access Administrator there can give it. Without it the **Unused reservations** page says what is missing, and everything
else works.

## Report

**Report**, at the top, opens the report for the chosen subscriptions and period. It holds only what is and what was:

- **What happened**: the last month against the one before, the period's total, the dearest and the cheapest month,
  the largest costs, the largest rise and fall, in sentences and as a chart
- **Subscriptions**: what each one costs, when there are several
- **What changed**: the resources whose cost moved most, against the month before and against the start of the period,
  with those that are new or gone
- **Worth a look**: disks no node uses, clusters and servers that are stopped but still charged, reservations that end
  within 90 days or were used less than 80%
- **Cost by kind**, month by month, and **Resources**: those with a cost, and how many without one are left out
- **Clusters** with their node pools, and **Databases** with their usage
- **What is missing**: whatever could not be read, so nobody takes a gap for a zero

Two buttons save it. Both are off while costs are still being read.

- **PDF** opens the browser's print window; choose **Save as PDF** there.
- **Excel** saves the same numbers and sentences as an `.xlsx` file, with everything behind them: a sheet each for
  the summary, the changes, the findings, every resource with its properties (also those without a cost, and each
  deleted disk), the parts of the clusters, the node pools and the databases. The totals follow Excel's filters. A
  month that could not be read is empty, not zero. The charts are only in the PDF.

Any other page can be printed from the browser's menu; a list then gets a column for every month and property.

The files hold the names, IDs and costs of your resources, so mind who you send them to.

## Recommendations

**Recommendations**, at the top, lists what could be done to pay less in the chosen subscriptions. bgm does none of it
for you: it only reads.

![The recommendations: the possible saving per month, and a card for each one](images/bgm-advice.png)

The first number is the **possible saving per month**. Below it is a card for each recommendation, the largest saving
first. Click one to see why, what changed in the last month, the measurements, the calculation step by step, and what to
check before you do it. The names lead to the page of the resource.

| bgm looks for | The saving |
|---|---|
| Disks no node uses, public IPs nothing uses, clusters and servers that are stopped but still charged | what they cost last month |
| A reservation that is paid for and idle, while a node pool of another size in the same region pays the full price | the full price of the nodes that could move |
| Node pools that are hardly used, also at their busiest | fewer nodes, or nodes of half the size |
| PostgreSQL servers that are hardly used, also at their busiest | half the size |
| High availability on a server whose name looks like a test server | the second server |
| Use at the full price that stays the same month after month | the difference to a reservation for one year; the card has three years beside it |
| Log Analytics, storage and disks that cost more and more, and PostgreSQL storage that is mostly empty | none: only to know |

**How sure it is** stands on every card:

- **sure**: it is paid for, and nothing uses it
- **likely**: it follows from the usage of 30 days and the list prices
- **to ask**: the data cannot tell, somebody who knows the resource can
- **to know**: no saving is claimed

**Nothing is counted twice.** bgm goes through the rules in the order you would act: remove waste, fill idle
reservations, make things smaller, and only then reserve what is left. If two recommendations save the same money, both
are shown, but one of them is marked **not in the total**. Only nodes and servers that pay the full price save anything:
what a reservation covers is paid either way.

**When bgm does not know, it says so.** An amount without a price or a measurement is **—**, with the reason. There is no
advice on the size of something with less than 30 days of data. A change needs room: after it the busiest node may reach
70% of its CPU and 75% of its memory at most. **Left out** at the end of the page names what bgm looked at and gave no
advice on.

**Not for us** in a card hides it. It is then out of the total, and the others are worked out again without it. Only your
browser remembers this. Hidden ones are at the end of the page, where **Show again** brings them back.

The Excel file of the [report](#report) has the recommendations on a sheet of their own, without the hidden ones in the
total.

Good to know before you act:

- The prices are Azure's public list prices. If your contract has a discount, the real saving is smaller.
- Usage is what ran, not what the pods requested. If the requests hold the nodes, lower those first; the card says so.
- Spot and Windows nodes are left out. New reservations are only worked out for node pools and PostgreSQL, not for other
  virtual machines or Redis.
- Whether a reservation applies to a subscription depends on its scope. If your login may not read the scope, the card
  says that it has to be checked.

## Are the numbers right?

bgm shows the *actual cost*, before tax, in the billing currency. To compare, open **Cost analysis** in the
Azure portal for the same subscription and month and choose **Actual cost**. The totals are the same. A single
resource can cost more in bgm, by its share of [reservations](#reservations), which its page names. Azure adds charges with a delay, so the current month and the first days after a month's
end still change.

## What is stored

Costs are kept in `~/.local/state/bgm/costs` (or `$XDG_STATE_HOME/bgm/costs`), readable only by you: the IDs of
resources and their amounts per month. A finished month is read once more after it has settled, five days into the
next month, and never again. The days on which resources were deleted and the
hours of reservations they used are kept there as well. Other months are read at most once a day, or when you press **Refresh**, but not more
than every 15 minutes. Delete the directory to start over.

For the recommendations bgm asks Azure's public price list, `https://prices.azure.com`, which needs no login. It sends
the region, the service, the size and the currency, and nothing else: no names, no IDs, no subscriptions. The prices are
kept for 7 days in `prices`, beside `costs`.

## When something is missing

- **No costs … Cost Management Reader**: ask for that role on the subscription. In an Enterprise Agreement an
  administrator may also have to turn on that subscription owners see charges.
- **Azure limits how often costs can be read**: the limit is shared by everyone in the tenant. Months that were
  read are kept; press **Refresh** later for the others.
- **The price of … could not be read**: this computer cannot reach `prices.azure.com`, or the list has no such size. The
  recommendations that need the price are shown without an amount.
- **Cluster … could not be read**: PVC names then come from the disks' tags. Everything else works.
