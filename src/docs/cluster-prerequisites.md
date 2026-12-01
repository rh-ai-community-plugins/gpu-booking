# Cluster Prerequisites

<span class="badge">Topics: Setup, Kueue, GPUs, Namespaces</span>

---

This page is for **cluster administrators**. It sums up what the cluster needs and what you set up after installing the plugin. The step-by-step guides with every command live in the repository:

- [Cluster Prerequisites](https://github.com/rh-ai-community-plugins/gpu-booking/blob/main/docs/setup/PREREQUISITES.md) -- installing OpenShift AI, Kueue and the GPU stack
- [Install on OpenShift](https://github.com/rh-ai-community-plugins/gpu-booking/blob/main/docs/deployment/OPENSHIFT_DEPLOY.md) -- Helm install, dashboard registration, access
- [Configure GPU Queues and User Namespaces](https://github.com/rh-ai-community-plugins/gpu-booking/blob/main/docs/setup/CONFIGURE.md) -- Kueue setup and user onboarding

## Before installing

| Component | Check |
|-----------|-------|
| OpenShift AI (or ODH) with the dashboard | `oc get deployment rhods-dashboard -n redhat-ods-applications` |
| Kueue set to `Unmanaged` in the DataScienceCluster | `oc get datasciencecluster -o jsonpath='{.items[0].spec.components.kueue.managementState}'` |
| Kueue operator and instance | `oc get kueue cluster` |
| GPU nodes (NFD + NVIDIA GPU Operator) | `oc get nodes -l nvidia.com/gpu.present=true` |

Every GPU and MIG resource the nodes advertise (e.g. `nvidia.com/gpu`, `nvidia.com/mig-1g.18gb`) becomes a bookable resource.

<div class="alert alert-info">
  <strong>No physical GPUs?</strong> The fake-gpu-operator simulates the GPU stack for labs and demos. Everything in the booking app works the same against simulated GPUs.
</div>

## After installing

| You create once | You create per user | The plugin manages |
|-----------------|---------------------|--------------------|
| A GPU `ResourceFlavor` | Namespace `user-<username>` with its labels | The `unreserved` Cohort |
| The `unreserved` ClusterQueue (quota 0, cohort `unreserved`) | A `default` LocalQueue pointing at `unreserved` | Per-booking ClusterQueues, `reserved` LocalQueues and `reserved-*` HardwareProfiles |

Onboarding a user:

```bash
oc create namespace user-alice
oc label namespace user-alice opendatahub.io/dashboard=true kueue.openshift.io/managed=true
oc adm policy add-role-to-user admin alice -n user-alice
oc apply -n user-alice -f - <<'EOF'
apiVersion: kueue.x-k8s.io/v1beta1
kind: LocalQueue
metadata:
  name: default
spec:
  clusterQueue: unreserved
EOF
```

The namespace name is the OpenShift username, lowercased, with any `@domain` removed. The plugin does not create namespaces: a booking for a user without one cannot be used.

| Namespace label | Purpose |
|-----------------|---------|
| `opendatahub.io/dashboard: "true"` | Namespace appears in the RHOAI/ODH dashboard |
| `kueue.openshift.io/managed: "true"` | Kueue manages its workloads |
| `gpubooking.openshift.io/owner` | Optional -- owner shown on auto-bookings (defaults to the `openshift.io/requester` annotation, then the namespace name) |

Shared namespaces used for [system bookings](making-bookings) need the same labels and `default` LocalQueue.

---

## Next Steps

- [Kueue & Quota Model](kueue-quota-model) -- how bookings become Kueue objects
- [RBAC & Access Control](rbac) -- granting users and admins access
