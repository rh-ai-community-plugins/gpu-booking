# Configure GPU Queues and User Namespaces

## With the default settings: nothing to do

The plugin sets up Kueue and user namespaces itself:

| What | When | Chart value to turn it off |
|---|---|---|
| GPU `ResourceFlavor`s (one per GPU model) and `unreserved` ClusterQueue (steps 1–2 below) | First sync after install, only if missing; the `unreserved` queue it created is kept in sync with the flavors | `kueue.manageBaseline=false` |
| The user's namespace `user-<username>` | At the user's first booking, created **as the user** (OpenShift project request) | `userNamespaces.provision=false` |
| Kueue/dashboard labels and a `default` LocalQueue on any namespace it books into (steps 3–4) | At each reservation sync, only what is missing | `userNamespaces.provision=false` |
| The `unreserved` Cohort, per-booking queues and hardware profiles | Always | — |

The user namespace is only the **default** booking target: in the booking dialog, users can
also book for any dashboard project they administer ([step 4](#4-project-namespaces)).

The plugin never modifies objects that already exist: your own flavors, queues and labels win.
The one exception is an `unreserved` ClusterQueue labeled `gpubooking.openshift.io/managed:
baseline` (the plugin created it): its `resourceGroups` belong to the plugin, which keeps them
listing every GPU flavor. Remove the label to take the queue over.

> **`unreserved` from a pre-release build:** builds before this label existed created the
> queue without it, so the plugin leaves it alone and logs the flavors it lacks. Either label it
> (`oc label clusterqueue unreserved gpubooking.openshift.io/managed=baseline`) or add the
> flavors yourself ([step 2](#2-create-the-unreserved-clusterqueue)).

A ValidatingAdmissionPolicy (`bff.namespaceGuard.enabled`, on by default) restricts the
backend to adding the two labels to namespaces.

Do the steps below yourself when:

- users cannot create projects on your cluster (self-provisioning disabled): create their
  namespaces with [step 3](#3-onboard-a-user), or make them admins of a dashboard project
  ([step 4](#4-project-namespaces)); otherwise they cannot book (`user_namespace_missing`);
- you manage Kueue objects with GitOps: set `kueue.manageBaseline=false` and declare steps 1–2
  in Git;
- you want a different namespace name: set `userNamespaces.template`, e.g. `{username}` or
  `{username}-gpu`.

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

**Several GPU models** (e.g. L40S, L4 and T4 nodes): create one flavor per model instead,
selecting only that model's nodes, or bookings of one model can run on another:

```bash
oc get nodes -l nvidia.com/gpu.present=true -L nvidia.com/gpu.product   # the models

for PRODUCT in NVIDIA-L40S NVIDIA-L4 Tesla-T4; do
oc apply -f - <<EOF
apiVersion: kueue.x-k8s.io/v1beta1
kind: ResourceFlavor
metadata:
  name: $(echo "$PRODUCT" | tr 'A-Z_' 'a-z-')
spec:
  nodeLabels:
    nvidia.com/gpu.product: $PRODUCT
EOF
done
```

Add each model's GPU taint as `tolerations`, as above. Discovery picks these flavors by their
node labels; a flavor on `nvidia.com/gpu.present` selects every model and is ignored on such
a cluster. With a static GPU config, set each resource's `flavor` (see the chart reference in
[OPENSHIFT_DEPLOY.md](../deployment/OPENSHIFT_DEPLOY.md)).

## 2. Create the `unreserved` ClusterQueue

This is the shared queue for work without a booking. It has zero quota of its own and borrows
whatever nobody has reserved. It must cover CPU, memory and every GPU/MIG resource your nodes
advertise, on every GPU flavor (with several models, repeat the `flavors[]` entry for each); this
generates it from the nodes for one flavor:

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

Bookings go to the namespace **`user-<username>`** (`userNamespaces.template`): the OpenShift
username, lowercased, with any `@domain` removed and other characters replaced by `-`
(`Alice.Smith@example.com` → `user-alice-smith`). With `userNamespaces.provision=true` the
plugin creates it at the first booking when the user is allowed to create projects; otherwise
create it as below. Until then the booking dialog tells the user their namespace is missing and
only lets them book for a project they administer ([step 4](#4-project-namespaces)); the API
refuses the booking with `user_namespace_missing`.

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

## 4. Project namespaces

Users can book GPUs for any **dashboard project** they administer (they can create RoleBindings
in it, e.g. the OpenShift `admin` role) — a team project or a shared model-serving namespace —
by picking it under **Book for** in the booking dialog. Cluster admins (the `admin` verb on
`bookings.gpubooking.openshift.io`) can pick any dashboard project. Such bookings are recorded as
*system bookings* owned by the project, and the project's reservations (from every user who
books for it) share one ClusterQueue named after it.

The selector lists the projects labeled `opendatahub.io/dashboard=true` that the user can see
(it lists them with the user's own token, so no extra backend RBAC is involved). With
`userNamespaces.provision=true` the plugin adds the Kueue label and the `default` LocalQueue when
the first reservation starts. To prepare a namespace yourself:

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
