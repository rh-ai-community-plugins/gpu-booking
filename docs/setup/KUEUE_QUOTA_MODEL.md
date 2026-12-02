# Kueue & Quota Model

The plugin turns GPU reservations into native Kueue objects. This page explains the quota model —
how a booking becomes ClusterQueues, LocalQueues and HardwareProfiles, and why the shared pool is
shaped as a Kueue **Cohort**.

For what this means for day-to-day booking (auto-bookings, overrides, preemption banners), see
the *Kueue & Auto-Bookings* topic in the plugin's in-app help.

To set it up, follow [Configure GPU Queues and User Namespaces](CONFIGURE.md); this page explains
why it works that way.

---

## The `unreserved` cohort design

All GPU quota lives in a single Cohort named `unreserved`. The design has two rules:

1. **The cohort initially owns all resources.** Every unreserved workload *borrows* — its
   ClusterQueue has `nominalQuota: 0` and pulls from the cohort.
2. **A reservation carves quota out of the cohort.** When a user books, the cohort's quota is
   reduced by exactly the reserved amount, and a ClusterQueue for the booked namespace is created with that
   quota as protected `nominalQuota`.

```
Cohort: unreserved                      ← owns the whole pool, shrinks as users reserve
├── ClusterQueue: unreserved            (nominalQuota: 0 — borrows everything)
├── ClusterQueue: unreserved-priority   (optional, not created by the plugin)
├── ClusterQueue: user-alice            (nominalQuota: her reservation — protected)
└── ClusterQueue: user-bob              (nominalQuota: his reservation — protected)
```

### Borrowing vs reclaiming

- **Borrowing** is *"can I use your unused quota?"* — an unreserved workload runs on capacity
  nobody has reserved.
- **Reclaiming** is *"I need my quota back"* — a reserved workload evicts borrowers.

Reservation ClusterQueues are configured with `reclaimWithinCohort: Any` and
`borrowWithinCohort: Never`: they can preempt **any** borrowing workload to reclaim their quota,
but never borrow from the cohort themselves. This guarantees a reservation is honoured exactly,
while unreserved workloads still enjoy the idle pool. Unreserved workloads are not lost when
preempted — Kueue re-queues them and they resume when capacity frees up.

### Quotas are additive

Cohort and ClusterQueue quotas are **additive** in Kueue, so the plugin must reduce the Cohort by
exactly the reserved amount. If the shared `unreserved` ClusterQueue also declared a non-zero
`nominalQuota`, that would be added on top and silently inflate the total. Keep it at `0`.

Worked example — 8 total GPUs, alice reserves 1:

| Object | `nvidia.com/gpu` quota |
|---|---|
| Cohort `unreserved` | **7** (8 − 1) |
| ClusterQueue `unreserved` | **0** |
| ClusterQueue `user-alice` | **1** (protected) |
| **Effective total** | **8** ✔ |

### GPUs in use outside Kueue

Pods Kueue does not manage can hold GPUs on the same nodes. The kueue sync counts them per
flavor (pod GPU requests on that model's nodes beyond each namespace's LocalQueue usage), and
the reservation sync takes them off the Cohort's GPU quota too, clamped at 0. In the example
above, with a model server holding 2 GPUs outside Kueue, the Cohort gets **5**. Their CPU and
memory are not subtracted, and reservation queues are left alone: a reservation overlapping
such GPUs is an over-commit that is only logged.

- A count is published once two syncs in a row see it (the lower of the last two counts), so a
  LocalQueue status lagging its pods does not show up; when the pods cannot be listed, the last
  published count stays. After a restart, the Cohort is not updated until the first kueue sync
  has tried to count.
- Known limit: a namespace that runs both Kueue workloads and unmanaged pods can hide unmanaged
  GPUs while its Kueue reservation is larger than its live pods.
- Known limit: Kueue workloads admitted on a flavor that maps to no GPU model of the plugin
  (e.g. a flavor outside the `unreserved` Cohort without node labels) are not subtracted, so
  their pods count as external.
- A reservation is Kueue quota only: a reservation holder's own unmanaged pod shows both as the
  reserved unit and as an external one.

---

## Building blocks

### ResourceFlavors

A ResourceFlavor tells Kueue *which nodes* a quota line applies to. It matches the GPU pool's
node label and tolerates its taint:

```yaml
apiVersion: kueue.x-k8s.io/v1beta1
kind: ResourceFlavor
metadata:
  name: h200
spec:
  nodeLabels:
    node.kubernetes.io/instance-type: gx3d-160x1792x8h200
  tolerations:
    - key: nvidia.com/gpu
      operator: Equal
      value: h200
      effect: NoSchedule
```

Kueue tells GPU models apart only through flavors (every NVIDIA model advertises the same
`nvidia.com/gpu`), so the plugin uses **one flavor per GPU model**:

Discovery groups the GPU nodes by `nvidia.com/gpu.product` and books each model separately,
under the key `<model>/<resource>` (`nvidia-l40s/nvidia.com/gpu`,
`nvidia-a100/nvidia.com/mig-1g.10gb`, the model being the sanitized product). Nodes without a
product label join the model when there is only one, and are left out (with a warning) when
there are several; a cluster where no node has the label is keyed `gpu/<resource>`. While a
model's nodes advertise no GPU or lose their product label for a while (driver rollout, GPU
feature discovery restart), the backend keeps the model's last known keys with 0 units; it
forgets a model once all its nodes are gone, and takes a new layout (e.g. MIG reconfiguration)
as soon as the nodes advertise it. This memory does not survive a backend restart.

Bookings whose key matches no current GPU resource (a model missing for now, or a booking made
before the cluster had several models) are **held**: their namespace's existing queue is left
as it is (not drained, not updated, not subtracted from the cohort) and ends when its `until`
label passes. With discovery on, the reservation sync waits for the first discovery, and
booking keys are never migrated from a discovery where some GPU nodes' model is unknown while
others' is known. GPU feature discovery can label one model with several products (`-SHARED`
with renamed time-slicing replicas, `-MIG-<profile>` with `mig.strategy=single`): each counts
as a separate model.

- **One model** (the usual case): one flavor on every quota line. It picks the flavor whose
  `nodeLabels` match the GPU nodes, else the first flavor without node labels other than
  `default-flavor`, else `gpuConfig.flavorName` (default `h200`), created on
  `nvidia.com/gpu.present: "true"`.
- **Several models:** each model gets an existing flavor whose `nodeLabels` select all of that
  model's nodes and no other GPU node (one on `nvidia.com/gpu.product` is preferred; a flavor
  without node labels never qualifies), else a flavor named after the model (`nvidia-l40s`,
  suffixed `-2` when the name is taken) that the plugin creates with
  `nodeLabels: {nvidia.com/gpu.product: <product>}` and that model's taints as tolerations.
  A booking reserves quota on its model's flavor only, and CPU/memory come from that model's
  nodes.

The plugin's Kueue objects only reference flavors that exist. With `kueue.manageBaseline=false`,
create the missing flavors yourself (the backend logs their names and node labels); until then,
bookings of that model reserve nothing. A plain `default-flavor` (no node labels) is typically
reserved for CPU-only queues.

**Upgrading (breaking on clusters with several GPU models):** earlier releases keyed bookings
by the bare resource (`nvidia.com/gpu`). On the first sync the plugin rewrites those keys to
`<model>/<resource>` when a single model has that resource (also `gpu/<resource>` keys once GPU
feature discovery labels a single model), so single-model clusters upgrade cleanly. With several
models, a bare key cannot be mapped to one: those bookings are held (logged once), their
namespaces keep their existing queue until it expires, then reserve nothing; users must rebook
on a model.

### ClusterQueues

**`unreserved`** — the shared pool. Zero quota on every flavor; borrows from the cohort. It
must list every GPU flavor and resource, or workloads cannot borrow them. The plugin creates it
with the `gpubooking.openshift.io/managed: baseline` label; the `resourceGroups` of a labeled
queue belong to the plugin, which keeps them listing every existing flavor. Remove the label to
hand the queue back to the admin: the plugin never modifies an unlabeled `unreserved` queue and
logs what it lacks instead:

```yaml
apiVersion: kueue.x-k8s.io/v1beta1
kind: ClusterQueue
metadata:
  name: unreserved
spec:
  cohort: unreserved
  namespaceSelector: {}          # any namespace may submit
  preemption:
    reclaimWithinCohort: Never   # never evicts a reserved workload
  queueingStrategy: BestEffortFIFO
  resourceGroups:
    - coveredResources: [cpu, memory, nvidia.com/gpu, nvidia.com/mig-1g.18gb]
      flavors:
        - name: h200
          resources:
            - name: nvidia.com/gpu
              nominalQuota: "0"
```

**`unreserved-priority`** — an optional queue for high-priority unreserved work (e.g. platform
services). Restricted to namespaces with a selector label and allowed to preempt *other
borrowers* below a priority threshold:

```yaml
spec:
  cohort: unreserved
  namespaceSelector:
    matchLabels:
      example.com/priority-queue: "true"
  preemption:
    borrowWithinCohort:
      policy: LowerPriority
      maxPriorityThreshold: 100
    reclaimWithinCohort: LowerPriority
```

Paired with a WorkloadPriorityClass:

```yaml
apiVersion: kueue.x-k8s.io/v1beta1
kind: WorkloadPriorityClass
metadata:
  name: high-priority
value: 10000
```

**Reservation queues** (one per booked namespace, named after it) — created by the plugin, see below.

### LocalQueues

LocalQueues are the namespace-scoped entry point workloads submit to. A typical namespace has:

| LocalQueue | ClusterQueue | Purpose |
|---|---|---|
| `default` | `unreserved` | Best-effort work, borrows idle capacity (created by the plugin with `userNamespaces.provision`) |
| `reserved` | `<namespace>` (e.g. `user-alice`, `team-x`) | Created by the plugin for a booking |

```yaml
apiVersion: kueue.x-k8s.io/v1beta1
kind: LocalQueue
metadata:
  name: default
  namespace: user-alice
spec:
  clusterQueue: unreserved
```

### HardwareProfiles

HardwareProfiles (`infrastructure.opendatahub.io/v1`, namespace `redhat-ods-applications` for
shared ones) expose the queues in the RHOAI/ODH dashboard workbench launcher:

```yaml
apiVersion: infrastructure.opendatahub.io/v1
kind: HardwareProfile
metadata:
  name: unreserved-gpu
  namespace: redhat-ods-applications
  annotations:
    opendatahub.io/managed: "false"
    opendatahub.io/dashboard-feature-visibility: "[]"
spec:
  identifiers:
    - identifier: cpu
      resourceType: CPU
      maxCount: 19
    - identifier: memory
      resourceType: Memory
      maxCount: 216Gi
    - identifier: nvidia.com/gpu
      resourceType: Accelerator
      maxCount: 8
  scheduling:
    type: Queue
    kueue:
      localQueueName: default
```

---

## What the plugin creates for a booking

When a reservation becomes active (its date and hours have started), the reservation sync
applies three objects. For a user `alice` booking 2 full GPUs for the day:

**1. ClusterQueue `user-alice`** (namespace `user-alice`):

```yaml
apiVersion: kueue.x-k8s.io/v1beta1
kind: ClusterQueue
metadata:
  name: user-alice
  labels:
    gpubooking.openshift.io/until: "1764729600"   # booking end, unix seconds — drives expiry
    gpubooking.openshift.io/namespace: user-alice
spec:
  cohort: unreserved
  namespaceSelector:
    matchLabels:
      kubernetes.io/metadata.name: user-alice
  preemption:
    borrowWithinCohort: {policy: Never}   # protected quota: never borrowed away
    reclaimWithinCohort: Any              # evicts borrowers to reclaim quota
    withinClusterQueue: Never
  flavorFungibility:
    whenCanBorrow: Borrow          # TryNextFlavor when it lists several booked models
    whenCanPreempt: TryNextFlavor
  queueingStrategy: BestEffortFIFO
  resourceGroups:
    - coveredResources: [cpu, memory, nvidia.com/gpu, ...]
      flavors:
        - name: h200
          resources:
            - name: nvidia.com/gpu
              nominalQuota: "2"
            - name: cpu
              nominalQuota: "76"
            - name: memory
              nominalQuota: "760Gi"
```

CPU/memory follow the GPU config's *share* model: each resource type has a `share`, its
GPU equivalent (e.g. a MIG `1g.18gb` slice ≈ 0.125 GPU) over the total of its flavor, and the quota
is `units × share × CPU/memory of the flavor's nodes`. Each GPU type of a booked flavor adds at
least 2 CPU / 8Gi, booked or not.

**Several GPU models:** the queue still has one resource group, with one `flavors[]` entry per
model **the namespace booked** (and whose flavor exists); each entry lists every covered
resource, at the reserved amount (CPU/memory: that model's share of its own nodes). A workload
on the `reserved` queue therefore only runs on a booked model. The workload asks for
`nvidia.com/gpu`, not a model: when a namespace booked two models, Kueue picks between them
(`whenCanBorrow: TryNextFlavor`: a model that fits in the reservation is preferred to one that
fits only by borrowing, and the first model wins ties) unless the workload sets a node selector
on `nvidia.com/gpu.product`.

The user's namespace is created at their first booking when
`userNamespaces.provision=true` and they may create projects (see [CONFIGURE.md](CONFIGURE.md)).

**2. LocalQueue `reserved`** in `user-alice`, pointing at `user-alice`.

**3. HardwareProfile `reserved-gpu`** (one per GPU type, with a maximum of 0 for those not booked;
with several GPU models, one per booked type, e.g. `reserved-nvidia-l40s-gpu`) in `user-alice`, with
`scheduling.kueue.localQueueName: reserved` — this is the profile users pick in the workbench
launcher to land on their protected quota. Its CPU/memory caps are the namespace's quota on
that model's flavor. Profiles no longer applied (a model no longer booked, or `reserved-gpu`
after the cluster gains a second model) are deleted at the next sync. When the cluster gains a
second model, the profiles are renamed after their flavor (`reserved-nvidia-l40s-gpu`):
workbenches that reference `reserved-gpu` must be switched to the new profile. Picking a model's profile
does not pin the model: see the note on several GPU models above.

**Bookings for another project** (system bookings, made by an admin of that project or a
cluster admin, e.g. for a team or shared model-serving project) follow the same pattern in that
namespace: ClusterQueue named after the namespace, a `reserved` LocalQueue and
`reserved-<resource>` HardwareProfiles inside it. Every ClusterQueue carries a
`gpubooking.openshift.io/namespace` label for cleanup.

There is **one ClusterQueue per namespace**: the active user bookings of the namespace's owner
and all system bookings for it are summed into its quota (CPU/memory included), with the latest
booking end as its `until`. The plugin never takes over a ClusterQueue it did not create: a
booking for a namespace whose name is already used by such a ClusterQueue (e.g. a namespace
named `unreserved`) is refused with a conflict error, and the sync does not apply (nor subtract
from the cohort) a reservation it could not create.

**Upgrading from 0.1.x:** system bookings used `system-<namespace>` ClusterQueues. Kueue finds
an admitted workload's ClusterQueue through its LocalQueue, so the old queue is drained
*before* the namespace's `reserved` LocalQueue moves:

1. First sync after the upgrade: `system-<namespace>` gets `stopPolicy: HoldAndDrain`; the
   `reserved` LocalQueue and `reserved-*` HardwareProfiles stay on it, so Kueue evicts its
   running workloads, which re-queue and wait. The reservation keeps counting against the
   cohort.
2. Once nothing is admitted on it (or after the 30-minute drain timeout), the sync deletes
   `system-<namespace>`.
3. On the next sync after it is gone, the plugin creates the `<namespace>` ClusterQueue and
   recreates the `reserved` LocalQueue on it (a LocalQueue's ClusterQueue cannot change); the
   waiting workloads are admitted there.

Expect the namespace's reserved quota to be unavailable for one or two sync cycles (2 minutes
each) during the switch. Old queues of namespaces that are no longer booked are drained and
removed like expired reservations.

### Expiry and cleanup

Every reservation object carries a `gpubooking.openshift.io/until` label (unix timestamp of the
latest end among the namespace's active bookings). A cleaner loop every 2 minutes:

1. Drops reservations whose active window has passed and recomputes the `unreserved` Cohort with
   the freed quota
2. Drains ClusterQueues with no remaining bookings: sets `stopPolicy: HoldAndDrain` and removes the
   `reserved-*` HardwareProfiles so the dashboard stops offering them. The `reserved` LocalQueue
   stays: Kueue finds an admitted workload's ClusterQueue through its LocalQueue, so it only
   evicts the queue's workloads (they re-queue as pending) while the LocalQueue points at it
3. Deletes the ClusterQueue and the `reserved` LocalQueue once nothing is admitted on the queue,
   or after the 30-minute drain timeout (a queue that still has admitted workloads then stays in
   `Terminating` until they finish, and the backend logs a warning). The namespace's objects
   stay when the namespace still has an active reservation. Evicted workloads stay pending
   (their `reserved` LocalQueue is gone) and are admitted again when the namespace is next
   booked; delete them or resubmit them to the `default` LocalQueue to run them unreserved

Cancelling a booking triggers the same sync immediately, so the Kueue footprint tracks the
calendar.

---

## Static (GitOps) vs dynamic (plugin) provisioning

Two supported operating models:

| | Static (GitOps) | Dynamic (plugin-managed) |
|---|---|---|
| ResourceFlavors, ClusterQueues, LocalQueues, HardwareProfiles | Declared in Git, rendered by a Helm chart, reconciled by ArgoCD | Created/updated/deleted by the plugin's reservation sync |
| Reservations | Still need the plugin (or manual edits) to carve quota from the cohort | Fully automatic from bookings |
| Best for | Regulated environments where every object must be reviewed | Fast-moving teams; the default |

The two compose: many deployments manage the *baseline* (flavor, `unreserved` cohort and
queues, `default` profiles) in Git while letting the plugin own the per-reservation objects —
the plugin only touches the ClusterQueues it labels (`gpubooking.openshift.io/until`), the
`reserved*` LocalQueues and HardwareProfiles, the `unreserved` Cohort's quota and, with
`userNamespaces.provision`, the labels and `default` LocalQueue of the namespaces it books into. If you use
ArgoCD over the shared objects, add an `ignoreDifferences` on `/spec/resourceGroups` for
`ClusterQueue`/`Cohort` so syncs don't revert the quota the plugin subtracts for reservations,
and set `kueue.manageBaseline=false` so the plugin does not create the flavor and `unreserved`
ClusterQueue itself.

On clusters where Kueue quota (rather than live node discovery) is the source of truth, set
`gpuDiscovery.enabled=false` and provide the resource list and flavor name in the chart's
`gpuConfig` value (`resources`, `totalCpu`, `totalMemory`, `flavorName`). For several GPU
models, give each resource its `resource` and `flavor` (see [CONFIGURE.md](CONFIGURE.md)).

---

## Preemption policies at a glance

| Queue | `reclaimWithinCohort` | `borrowWithinCohort` | Effect |
|---|---|---|---|
| `unreserved` | `Never` | (default) | Can run on spare capacity, never evicts anyone |
| `unreserved-priority` | `LowerPriority` | `LowerPriority` (threshold 100) | May preempt lower-priority borrowers |
| Reservation queues (`<namespace>`) | `Any` | `Never` | Reclaims its full reservation from any borrower |

Preempted workloads surface in the plugin's booking page (preempted-workloads banner) and in
Kueue as `Evicted`/`Preempted` conditions on the Workload.

## Related pages

- [Cluster Prerequisites](PREREQUISITES.md) — installing Kueue and the GPU stack
- [RBAC & Access Control](RBAC.md) — the permissions behind these API calls
- [Deploying the Plugin on OpenShift](../deployment/OPENSHIFT_DEPLOY.md) — chart values
  (`kueue.syncEnabled`, `kueue.syncIntervalSeconds`, `gpuDiscovery.enabled`)
