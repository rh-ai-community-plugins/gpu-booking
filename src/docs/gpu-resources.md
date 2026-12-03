# GPU Resources

<span class="badge">Topics: GPU Types, MIG, Auto-Discovery</span>

---

## Auto-Discovery

The booking app automatically discovers GPU resources from the cluster by querying Kubernetes node labels and allocatable resources. When GPU nodes are present, the app detects:

- **GPU product name** and memory from node labels (`nvidia.com/gpu.product`, `nvidia.com/gpu.memory`)
- **Full GPU count** from node allocatable resources (`nvidia.com/gpu`)
- **MIG slice types and counts** from allocatable MIG resources (`nvidia.com/mig-*`)
- **Kueue ResourceFlavor names** for reservation quota management
- **Total CPU and memory** from GPU node allocatable capacity

The configuration updates automatically every 10 minutes by default (reload the page to see changes). Administrators can also trigger an immediate re-discovery from the [Admin Dashboard](admin) using the **Discover GPUs** button.

---

## Available Resources

The toggle bar under the calendar shows all GPU types discovered in your cluster. The exact types, counts, and names depend on your cluster's GPU hardware and MIG configuration.

Common resource types include:

| Resource Type | Example | Use case |
|---------------|---------|----------|
| **Full GPU** | `nvidia.com/gpu` | Large model training, full GPU inference |
| **Large MIG** | `nvidia.com/mig-3g.40gb` | Medium model fine-tuning, large inference |
| **Medium MIG** | `nvidia.com/mig-2g.20gb` | Small model training, inference workloads |
| **Small MIG** | `nvidia.com/mig-1g.10gb` | Notebooks, small experiments, development |

![images/gpu-resources.png](images/gpu-resources.png)

### GPU memory

The memory of each resource shows next to its name (for example "45 GB"). For a full GPU it is what the NVIDIA driver reports in the `nvidia.com/gpu.memory` node label, rounded to GB, so it can sit slightly below the marketing figure. With discovery, a MIG slice takes the size in its profile name, and a full GPU shows nothing until GPU feature discovery has labelled the node. With a static config, a resource shows its memory only when `memoryGB` is set.

### MIG profiles with a suffix

Profiles with an attribute, such as the media-extensions profile `1g.10gb+me`, are discovered too. The NVIDIA device plugin advertises them as `nvidia.com/mig-1g.10gb.me` (`+` becomes `.`) and the booking page shows them as "MIG 1g.10gb+me".

Reserved quota appears in your workbench's hardware profile list as `reserved-mig-<size>gb`. When several MIG profiles of one GPU model have the same memory (for example 3g.20gb and 4g.20gb) or carry a suffix, the name includes the compute slices, such as `reserved-mig-3g-20gb` or `reserved-mig-1g-10gb-me` (`+me.all` gives `...-me-all`, and a negative profile such as `1g.10gb-me` gives `...-no-me`), so each profile has its own entry. A name can change when the MIG layout changes: the old reservation profile is removed on the next sync, and a workbench that used it then needs the new profile picked.

### Several GPU models

When the cluster has several GPU models, each model is a separate type with its own units, named after the model (e.g. `NVIDIA L40S Full GPU`, `NVIDIA A100 MIG 1g.10gb`). A booking reserves GPUs of that model only.

Workloads still request `nvidia.com/gpu`, not a model. If you booked two models, Kueue picks between them unless the workload sets a `nvidia.com/gpu.product` node selector.

---

## What is MIG?

Multi-Instance GPU (MIG) lets a single physical GPU be partitioned into multiple isolated instances. Each instance has its own compute, memory, and memory bandwidth -- they behave like independent smaller GPUs.

MIG is supported on NVIDIA A100, H100, H200, B200, and GB200 GPUs. GPUs like the L40S and T4 do not support MIG and will only show as full GPU resources.

### GPU equivalents

Each resource type has a GPU equivalent weight used for capacity planning. The weight is calculated automatically based on the ratio of MIG slice memory to full GPU memory:

- **Full GPU** = 1.0
- **MIG slices** = slice_memory / full_gpu_memory

The calendar badges and booking modal show GPU equivalent totals to help you understand the overall capacity impact of your bookings.

### Choosing the right resource

- **Full GPU** -- use when your workload needs the full GPU memory or all compute cores (e.g., training large models, multi-GPU distributed training)
- **Large MIG** -- good for most single-GPU training and large inference workloads
- **Medium MIG** -- suitable for smaller model fine-tuning and inference
- **Small MIG** -- ideal for Jupyter notebooks, development, small experiments, and inference of quantised models

<div class="alert alert-info">
  <strong>Tip</strong>
  <p>Start with the smallest partition that fits your workload. You can always book a larger resource if needed. Smaller partitions leave more capacity available for other users.</p>
</div>

---

## GPU type toggle bar

Switch between resource types using the toggle bar under the calendar.

### Multi-select

You can view multiple resource types simultaneously:

- **Click** a type to add it to or remove it from the selection
- At least one resource type must remain selected

When multiple resources are selected, the booking grid shows a separate table for each resource type, each with its own unit columns and availability counts, and each availability cell names its type.

### Default selection

The app starts with the first discovered GPU type selected. You can click other types in the toggle bar to add them alongside it.

---

## Cluster Resources

Each booking reservation translates into Kueue ClusterQueue resources in the OpenShift cluster. When you have an active booking:

- A **ClusterQueue** is created with your reserved GPU quota (plus proportional CPU and memory)
- A **LocalQueue** in your namespace points to your ClusterQueue
- **HardwareProfile(s)** named `reserved-...` let you pick the reservation in the dashboard (one per model and type you booked; with a single GPU model, one per GPU type, with a maximum of 0 for those you did not book)

Your workloads submitted to the `reserved` LocalQueue are protected from preemption by unreserved workloads.

### Reservation expiry

Reservations use the `gpubooking.openshift.io/until` label with a timestamp derived from the latest end among the active bookings for the namespace. Full day bookings expire at midnight at the end of the day, hourly bookings at their end hour, both in the timezone of the user who booked.

---

## Next Steps

- [Making Bookings](making-bookings) -- reserve GPU slots
- [Kueue & Auto-Bookings](kueue) -- how automatic bookings from workloads work
