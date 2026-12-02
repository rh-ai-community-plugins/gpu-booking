# Kueue & Quota Model

<span class="badge">Topics: Kueue, Cohort, ClusterQueue, HardwareProfile</span>

---

Every reservation in the booking app is backed by real Kubernetes objects. This page explains the model so administrators understand what the plugin creates, why the shared pool is shaped as a Kueue **Cohort**, and how expiry works. For day-to-day effects (auto-bookings, overrides, preemption) see [Kueue & Auto-Bookings](kueue).

## The `unreserved` cohort

All GPU quota lives in a single Cohort named `unreserved` with two rules:

1. **The cohort owns the whole pool initially.** Unreserved workloads *borrow* — their ClusterQueue has `nominalQuota: 0`.
2. **A reservation carves quota out of the cohort.** The cohort shrinks by exactly the reserved amount and a ClusterQueue for the booked namespace is created with that quota, protected.

```
Cohort: unreserved
├── ClusterQueue: unreserved            (borrows everything, quota 0)
├── ClusterQueue: unreserved-priority   (optional, not created by the plugin)
├── ClusterQueue: user-alice            (her reservation -- protected)
└── ClusterQueue: user-bob              (his reservation -- protected)
```

**Borrowing** is "can I use your unused quota?"; **reclaiming** is "I need my quota back". Reservation queues get `reclaimWithinCohort: Any` and `borrowWithinCohort: Never` — they can preempt any borrower to take their reservation back, but never borrow themselves. That is why a reserved slot is a guarantee, and why preempted workloads simply re-queue.

<div class="alert alert-warning">
  <strong>Quotas are additive.</strong> The shared <code>unreserved</code> ClusterQueue must keep <code>nominalQuota: 0</code>. A non-zero quota there would be added on top of the cohort and silently inflate the total.
</div>

Worked example with 8 total GPUs, alice reserves 1:

| Object | `nvidia.com/gpu` quota |
|--------|------------------------|
| Cohort `unreserved` | **7** |
| ClusterQueue `unreserved` | **0** |
| ClusterQueue `user-alice` | **1** |
| Effective total | **8** |

GPUs held by pods Kueue does not manage are taken off the cohort's GPU quota too (clamped at 0): with a model server holding 2 GPUs outside Kueue, the cohort above gets **5**. Their CPU and memory are not subtracted, and reservation queues are unchanged (an overlap is only logged). A count is applied once two syncs in a row see it, and the last one stays while pods cannot be listed. Known limits (mixed namespaces, flavors outside the cohort) are listed in [Kueue & Auto-Bookings](kueue).

## What a booking creates

When a reservation becomes active, the sync applies three objects. For user `alice` booking 2 full GPUs:

| Object | Name | Details |
|--------|------|---------|
| ClusterQueue | `user-alice` | Cohort `unreserved`, protected quota (2 GPU + share-based CPU/memory), label `gpubooking.openshift.io/until` |
| LocalQueue | `reserved` (in `user-alice`) | Points at `user-alice` |
| HardwareProfiles | `reserved-gpu`, ... (`reserved-<model>-gpu` with several GPU models, e.g. `reserved-nvidia-l40s-gpu`) | One per GPU type (max 0 for those not booked; with several GPU models, one per booked type), wired to the `reserved` LocalQueue |

- The namespace is `user-<username>` (created at the user's first booking if they may create projects) — or the project picked under **Book for** when [booking for a project you administer](making-bookings). There is **one ClusterQueue per namespace, named after it**: all active bookings for that namespace add up in it. (Earlier releases used `system-<namespace>` queues for project bookings; they are drained and removed automatically.)
- The plugin never takes over a ClusterQueue it did not create: booking for a namespace whose name matches an existing unmanaged ClusterQueue (e.g. `unreserved`) is refused.
- CPU/memory for the quota follow each resource type's **share**: its GPU equivalent (e.g. a MIG `1g.18gb` slice ≈ 0.125 GPU) divided by the total GPU equivalents of that model's nodes. Each GPU type of a booked model adds at least 2 CPU / 8Gi, booked or not.
- All three objects carry the `gpubooking.openshift.io/until` label (unix timestamp of the booking end).

## Expiry and cleanup

A cleaner loop runs every 2 minutes:

1. Drops reservations whose end time has passed and returns the quota to the cohort
2. Drains ClusterQueues without bookings: stops admission, removes the `reserved-*` hardware profiles and evicts running workloads (they re-queue and wait)
3. Deletes the ClusterQueue and `reserved` LocalQueue once nothing runs on it (or after a 30-minute timeout)

Cancelling a booking triggers the same sync immediately — the Kueue footprint always tracks the calendar.

## ResourceFlavors

A ResourceFlavor tells Kueue which nodes a quota line applies to — the GPU pool's node label plus a toleration for its taint:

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

With GPU discovery (the default), the app uses the flavor whose node labels match the GPU nodes. With a static GPU configuration it uses the configured `flavorName` (default **`h200`**).

**Several GPU models.** Every NVIDIA model advertises the same `nvidia.com/gpu`, so Kueue tells them apart only by flavor. When the GPU nodes have several `nvidia.com/gpu.product` values, each model gets its own flavor: an existing one whose node labels select exactly that model's nodes, otherwise one named after the product (e.g. `nvidia-l40s`) that the plugin creates on `nvidia.com/gpu.product`. Each model is booked separately (key `<model>/<resource>`, e.g. `nvidia-l40s/nvidia.com/gpu`), and a booking reserves quota on its model's flavor only: a namespace's reservation queue lists only the models it booked, so its workloads run on those. Workloads request `nvidia.com/gpu`, not a model: when a namespace booked two models, Kueue picks between them unless the workload sets a `nvidia.com/gpu.product` node selector. GPU feature discovery's product variants (`-SHARED`, `-MIG-…`) count as separate models. The `unreserved` ClusterQueue must list every flavor too: the plugin keeps the one it created (label `gpubooking.openshift.io/managed: baseline`) in sync and only logs what an unlabeled one lacks.

**Upgrading a cluster with several GPU models:** bookings made before the upgrade cannot be mapped to a model. Their namespaces keep their existing queue until it expires; after that they reserve nothing and users must rebook. Single-model clusters upgrade without action: existing bookings move to the model's key. More generally, bookings whose key matches no current GPU resource are held (their queue is left as it is until it expires), never drained, and the reservation sync waits for the first GPU discovery.

## Static (GitOps) vs dynamic provisioning

- **Dynamic (default):** the plugin creates and deletes all reservation objects itself. Simplest to operate.
- **Static (GitOps):** flavors, the `unreserved` cohort and baseline queues are declared in Git and reconciled by ArgoCD, while the plugin still owns the per-reservation objects (ClusterQueues labeled `gpubooking.openshift.io/until`, `reserved*`).

The two compose cleanly — a common setup manages the baseline in Git and lets the plugin handle reservations. If ArgoCD manages the shared objects, add an `ignoreDifferences` on `/spec/resourceGroups` for ClusterQueue/Cohort so syncs don't revert reservation math. On clusters where Kueue quota (not live node discovery) is the source of truth, set `gpuDiscovery.enabled=false` and supply the resource list in the GPU config.

## Preemption policies

| Queue | Reclaims from cohort | May preempt |
|-------|----------------------|-------------|
| `unreserved` | Never | Nobody |
| `unreserved-priority` | Lower priority | Lower-priority borrowers |
| Reservation queues (named after their namespace) | Any borrower | Whoever borrows its quota |

Preempted workloads appear in the booking page's [preempted workloads banner](kueue) and re-queue automatically.

---

## Next Steps

- [Cluster Prerequisites](cluster-prerequisites) -- installing Kueue and the GPU stack
- [RBAC & Access Control](rbac) -- the permissions behind these operations
- [Kueue & Auto-Bookings](kueue) -- what this means when booking
