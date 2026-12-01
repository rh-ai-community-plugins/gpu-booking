# Configure GPU Queues and User Namespaces

Run these steps once after [installing the plugin](../deployment/OPENSHIFT_DEPLOY.md), then
step 3 for every new user. All commands need cluster-admin.

**What you create vs what the plugin creates:**

| You create (once) | You create (per user / shared namespace) | The plugin creates and deletes |
|---|---|---|
| A GPU `ResourceFlavor` | The namespace and its labels | The `unreserved` Cohort (sized from GPU discovery) |
| The `unreserved` ClusterQueue | A `default` LocalQueue | Per-booking ClusterQueue, `reserved` LocalQueue, `reserved-*` HardwareProfiles |

Why it is shaped this way: [Kueue & Quota Model](KUEUE_QUOTA_MODEL.md).

---

## 1. Create the GPU ResourceFlavor

Check your GPU nodes and their taints:

```bash
oc get nodes -l nvidia.com/gpu.present=true \
  -o custom-columns=NAME:.metadata.name,TAINTS:.spec.taints
```

Create the flavor. It targets every node with a GPU; add the `tolerations` block only if the
command above showed a GPU taint (match its key, value and effect):

```bash
oc apply -f - <<'EOF'
apiVersion: kueue.x-k8s.io/v1beta1
kind: ResourceFlavor
metadata:
  name: gpu
spec:
  nodeLabels:
    nvidia.com/gpu.present: "true"
  # tolerations:
  #   - key: nvidia.com/gpu
  #     operator: Exists
  #     effect: NoSchedule
EOF
```

> **Flavor name:** with GPU discovery (the default) any name works; the plugin picks the flavor
> whose `nodeLabels` match the GPU nodes. With a static GPU config (`gpuDiscovery.enabled=false`)
> the plugin uses `gpuConfig.flavorName` from the chart values (default `h200`): install with
> `--set gpuConfig.flavorName=gpu`.

## 2. Create the `unreserved` ClusterQueue

This is the shared queue for work without a booking. It has zero quota of its own and borrows
whatever nobody has reserved. It must cover CPU, memory and every GPU/MIG resource your nodes
advertise; this generates it from the nodes:

```bash
FLAVOR=gpu
RESOURCES=$(oc get nodes -l nvidia.com/gpu.present=true -o json | jq -r \
  '[.items[].status.allocatable | keys[] | select(. == "nvidia.com/gpu" or startswith("nvidia.com/mig-"))] | unique | .[]')

{
cat <<EOF
apiVersion: kueue.x-k8s.io/v1beta1
kind: ClusterQueue
metadata:
  name: unreserved
spec:
  cohort: unreserved
  namespaceSelector: {}
  preemption:
    reclaimWithinCohort: Never
  queueingStrategy: BestEffortFIFO
  resourceGroups:
    - coveredResources: [cpu, memory$(printf ', %s' $RESOURCES)]
      flavors:
        - name: $FLAVOR
          resources:
            - {name: cpu, nominalQuota: "0"}
            - {name: memory, nominalQuota: "0"}
EOF
for r in $RESOURCES; do echo "            - {name: $r, nominalQuota: \"0\"}"; done
} | oc apply -f -
```

Do not create the `unreserved` Cohort yourself: the plugin creates it on its first sync and keeps
its quota equal to the discovered capacity minus active reservations. Check it with
`oc get cohort unreserved -o yaml`.

## 3. Onboard a user

Bookings go to the namespace **`user-<username>`**: the OpenShift username, lowercased, with
any `@domain` removed and other characters replaced by `-` (`Alice.Smith@example.com` →
`user-alice.smith`). The plugin does not create it: a booking for a user without this namespace
is saved, but nobody can run workloads against it.

```bash
USERNAME=alice
NS=user-alice

oc create namespace "$NS"
oc label namespace "$NS" opendatahub.io/dashboard=true kueue.openshift.io/managed=true
oc adm policy add-role-to-user admin "$USERNAME" -n "$NS"

oc apply -n "$NS" -f - <<'EOF'
apiVersion: kueue.x-k8s.io/v1beta1
kind: LocalQueue
metadata:
  name: default
spec:
  clusterQueue: unreserved
EOF
```

| Label | Why |
|---|---|
| `opendatahub.io/dashboard=true` | The namespace shows up as a project in the dashboard |
| `kueue.openshift.io/managed=true` | Kueue manages workloads submitted in it |
| `gpubooking.openshift.io/owner=<name>` | Optional. Owner shown on Kueue auto-bookings. Defaults to the `openshift.io/requester` annotation, then the namespace name. Label values allow letters, digits, `-`, `_` and `.` only |

Several users at once:

```bash
for USERNAME in alice bob carol; do
  NS="user-$USERNAME"
  oc create namespace "$NS"
  oc label namespace "$NS" opendatahub.io/dashboard=true kueue.openshift.io/managed=true
  oc adm policy add-role-to-user admin "$USERNAME" -n "$NS"
  oc apply -n "$NS" -f - <<'EOF'
apiVersion: kueue.x-k8s.io/v1beta1
kind: LocalQueue
metadata:
  name: default
spec:
  clusterQueue: unreserved
EOF
done
```

## 4. Shared namespaces (system bookings)

A team or model-serving namespace can hold *system bookings*, made by a cluster admin or by any
admin of that namespace. Prepare it like a user namespace, keeping its existing name:

```bash
NS=shared-models
oc label namespace "$NS" opendatahub.io/dashboard=true kueue.openshift.io/managed=true --overwrite
oc apply -n "$NS" -f - <<'EOF'
apiVersion: kueue.x-k8s.io/v1beta1
kind: LocalQueue
metadata:
  name: default
spec:
  clusterQueue: unreserved
EOF
```

## 5. Optional: a hardware profile for unreserved GPU work

Each booking gets its own `Reserved …` hardware profile. To also let users start GPU workbenches
**without** a booking (preemptible), add a global profile that targets the `default` LocalQueue:

```bash
oc apply -f - <<'EOF'
apiVersion: infrastructure.opendatahub.io/v1
kind: HardwareProfile
metadata:
  name: gpu-shared
  namespace: redhat-ods-applications
  annotations:
    opendatahub.io/display-name: "GPU (shared, may be preempted)"
    opendatahub.io/disabled: "false"
spec:
  identifiers:
    - {identifier: cpu, displayName: CPU, resourceType: CPU, minCount: "1", maxCount: "8", defaultCount: "2"}
    - {identifier: memory, displayName: Memory, resourceType: Memory, minCount: 2Gi, maxCount: 64Gi, defaultCount: 16Gi}
    - {identifier: nvidia.com/gpu, displayName: GPU, resourceType: Accelerator, minCount: 1, maxCount: 1, defaultCount: 1}
  scheduling:
    type: Queue
    kueue:
      localQueueName: default
      priorityClass: None
EOF
```

## 6. Verify

```bash
oc get resourceflavors                         # your GPU flavor
oc get clusterqueue unreserved                 # shared queue
oc get cohort unreserved                       # created by the plugin after its first sync
oc -n user-alice get localqueue default        # per-user queue
```

Then, as `alice`, book a GPU for the current hour in **GPU Booking** and check that the plugin
created her reservation within a minute:

```bash
oc get clusterqueue user-alice
oc -n user-alice get localqueue reserved
oc -n user-alice get hardwareprofiles
```

If nothing appears, check the backend logs:
`oc logs -n cp-gpu-booking deploy/gpu-booking-bff | grep -i reservation`.

---

## More detail

- [Kueue & Quota Model](KUEUE_QUOTA_MODEL.md) — the cohort design, preemption, expiry and
  draining, GitOps vs plugin-managed objects
- [RBAC & Access Control](RBAC.md) — supporting roles for users, guardrails on queue edits
- [Cluster Prerequisites](PREREQUISITES.md) — installing Kueue and the GPU stack
