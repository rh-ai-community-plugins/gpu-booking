# Cluster Prerequisites

What the cluster needs before you [install the plugin](../deployment/OPENSHIFT_DEPLOY.md). Run
the checks first and only install what is missing.

## Check what you already have

| # | Component | Check | If it fails |
|---|---|---|---|
| 1 | OpenShift AI (or ODH) with the dashboard | `oc get deployment rhods-dashboard -n redhat-ods-applications` | [Install OpenShift AI](#1-openshift-ai) |
| 2 | Kueue managed outside RHOAI | `oc get datasciencecluster -o jsonpath='{.items[0].spec.components.kueue.managementState}'` prints `Unmanaged` | [Set Kueue to Unmanaged](#1-openshift-ai) |
| 3 | Kueue operator and instance | `oc get kueue cluster` and `oc get crd cohorts.kueue.x-k8s.io` | [Install Kueue](#2-kueue-operator) |
| 4 | Node Feature Discovery | `oc get nodefeaturediscovery -n openshift-nfd` | [Install NFD](#3-node-feature-discovery) |
| 5 | GPU nodes advertising GPUs | `oc get nodes -l nvidia.com/gpu.present=true -o json \| jq '.items[].status.allocatable \| with_entries(select(.key \| startswith("nvidia.com/")))'` | [Install the GPU operator](#4-gpu-operator) |

When all five pass, install the plugin, then
[configure GPU queues and user namespaces](CONFIGURE.md).

> **ODH instead of RHOAI?** Use `opendatahub` and `odh-dashboard` instead of
> `redhat-ods-applications` and `rhods-dashboard`.

---

## 1. OpenShift AI

Install the RHOAI operator (`rhods-operator`, namespace `redhat-ods-operator`) and create a
`DataScienceCluster`, following the
[OpenShift AI documentation](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed).

Then hand Kueue over to the standalone Kueue operator, so nothing reconciles away the queues the
plugin creates:

```bash
DSC=$(oc get datasciencecluster -o jsonpath='{.items[0].metadata.name}')
oc patch datasciencecluster "$DSC" --type merge \
  -p '{"spec":{"components":{"kueue":{"managementState":"Unmanaged"}}}}'
```

Keep the dashboard's Kueue UI enabled (do not set `disableKueue: true` in the
`OdhDashboardConfig`) so users see their workloads and queues.

## 2. Kueue operator

```bash
oc create namespace openshift-kueue-operator
oc apply -f - <<'EOF'
apiVersion: operators.coreos.com/v1
kind: OperatorGroup
metadata:
  name: kueue-operator
  namespace: openshift-kueue-operator
spec: {}
---
apiVersion: operators.coreos.com/v1alpha1
kind: Subscription
metadata:
  name: kueue-operator
  namespace: openshift-kueue-operator
spec:
  channel: stable-v1.4
  installPlanApproval: Automatic
  name: kueue-operator
  source: redhat-operators
  sourceNamespace: openshift-marketplace
EOF
```

Once the operator pod runs (`oc get pods -n openshift-kueue-operator`), create the Kueue instance
with the workload types your users submit:

```bash
oc apply -f - <<'EOF'
apiVersion: kueue.openshift.io/v1
kind: Kueue
metadata:
  name: cluster
spec:
  managementState: Managed
  config:
    integrations:
      frameworks:
        - Pod
        - PyTorchJob
        - RayCluster
        - RayJob
        - StatefulSet
        - TrainJob
EOF
```

Distributed training may also need the **leader-worker-set** and **job-set** operators; the plugin
itself does not.

## 3. Node Feature Discovery

Install the **Node Feature Discovery** operator from OperatorHub (namespace `openshift-nfd`,
channel `stable`), then create the instance:

```bash
oc apply -f - <<'EOF'
apiVersion: nfd.openshift.io/v1
kind: NodeFeatureDiscovery
metadata:
  name: nfd-instance
  namespace: openshift-nfd
spec:
  workerConfig:
    configData: |
      sources:
        pci:
          deviceClassWhitelist: ["0200", "03", "12"]
EOF
```

NFD and the GPU operator label GPU nodes with `nvidia.com/gpu.present=true`, which is how the
plugin finds them.

## 4. GPU operator

Install the **NVIDIA GPU Operator** from OperatorHub (`certified-operators`, namespace
`nvidia-gpu-operator`) and create a `ClusterPolicy`. To offer MIG slices as bookable resources,
enable the MIG manager with the `mixed` strategy:

```yaml
apiVersion: nvidia.com/v1
kind: ClusterPolicy
metadata:
  name: gpu-cluster-policy
spec:
  migManager:
    enabled: true
    config:
      name: default-mig-parted-config
      default: all-disabled        # switch MIG layouts per node with the nvidia.com/mig.config label
  mig:
    strategy: mixed
  driver:
    enabled: true
  toolkit:
    enabled: true
  dcgmExporter:
    enabled: true
  gfd:
    enabled: true
```

Every resource the nodes advertise (`nvidia.com/gpu`, `nvidia.com/mig-1g.18gb`, ...) becomes a
bookable resource in the plugin. If you taint GPU nodes, remember the taint: the Kueue
ResourceFlavor must tolerate it ([Configure, step 1](CONFIGURE.md#1-create-the-gpu-resourceflavor)).

**No physical GPUs?** For labs and demos, the
[fake-gpu-operator](https://github.com/run-ai/fake-gpu-operator) simulates GPUs and MIG resources;
the plugin works the same against it.

---

## Related pages

- [Install the plugin](../deployment/OPENSHIFT_DEPLOY.md)
- [Configure GPU queues and user namespaces](CONFIGURE.md)
- [Kueue & Quota Model](KUEUE_QUOTA_MODEL.md) — how the plugin models GPU quota in Kueue
