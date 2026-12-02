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

Every GPU and MIG resource the nodes advertise (e.g. `nvidia.com/gpu`, `nvidia.com/mig-1g.18gb`) becomes a bookable resource, once per GPU model (`nvidia.com/gpu.product`) when the cluster mixes models.

<div class="alert alert-info">
  <strong>No physical GPUs?</strong> The fake-gpu-operator simulates the GPU stack for labs and demos. Everything in the booking app works the same against simulated GPUs.
</div>

## After installing

With the default chart values there is nothing to set up. The plugin:

- creates the GPU `ResourceFlavor` (one per GPU model) and the `unreserved` ClusterQueue if they are missing (`kueue.manageBaseline`);
- creates a user's `user-<username>` namespace at their first booking, as the user, when they may create projects (`userNamespaces.provision`);
- adds the Kueue/dashboard labels and a `default` LocalQueue to every namespace it books into;
- manages the `unreserved` Cohort and the per-booking queues and hardware profiles.

It never modifies existing flavors, queues or labels, except the `unreserved` ClusterQueue it created (label `gpubooking.openshift.io/managed: baseline`), which it keeps listing every GPU flavor. With `kueue.manageBaseline=false` on a cluster with several GPU models, create one flavor per model with `nodeLabels: {nvidia.com/gpu.product: <product>}`; the backend logs the missing ones. If users cannot create projects on your cluster, make them administrators of a dashboard project to book for, or create their namespaces yourself:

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

The namespace name follows `userNamespaces.template` (default `user-{username}`): the OpenShift username, lowercased, with any `@domain` removed and other characters replaced by `-`.

| Namespace label | Purpose |
|-----------------|---------|
| `opendatahub.io/dashboard: "true"` | Namespace appears in the RHOAI/ODH dashboard |
| `kueue.openshift.io/managed: "true"` | Kueue manages its workloads |
| `gpubooking.openshift.io/owner` | Optional -- owner shown on auto-bookings (defaults to the `openshift.io/requester` annotation, then the namespace name) |

Shared namespaces used for [system bookings](making-bookings) must exist; the plugin adds the labels and `default` LocalQueue when it books into them.

---

## Next Steps

- [Kueue & Quota Model](kueue-quota-model) -- how bookings become Kueue objects
- [RBAC & Access Control](rbac) -- granting users and admins access
