# Install the GPU Booking Plugin on OpenShift

Steps to install the plugin on a cluster that already runs the Red Hat OpenShift AI (RHOAI)
Dashboard. Every step is a command to run; links point to the background for those who want it.

> **ODH instead of RHOAI?** Replace `redhat-ods-applications` with `opendatahub` and
> `rhods-dashboard` with `odh-dashboard` in every command.

## Before you start

You need `helm`, `python3`, `jq`, and `oc` logged in as cluster-admin. Check the cluster:

```bash
oc get deployment rhods-dashboard -n redhat-ods-applications   # RHOAI dashboard
oc get crd clusterqueues.kueue.x-k8s.io cohorts.kueue.x-k8s.io  # Kueue
oc get crd hardwareprofiles.infrastructure.opendatahub.io       # HardwareProfile API
oc get nodes -l nvidia.com/gpu.present=true                     # GPU nodes (NFD + GPU operator)
```

If one of these fails, install the missing piece first: [Cluster Prerequisites](../setup/PREREQUISITES.md).

---

## 1. Install the chart

```bash
helm install gpu-booking oci://quay.io/rh-ai-community-plugins/gpu-booking-chart \
  --version 0.2.2 \
  --namespace cp-gpu-booking \
  --create-namespace
```

From a local checkout, use `chart/` instead of the `oci://` reference (and drop `--version`). Keep the release name
`gpu-booking`: the registration below relies on the service names it produces.

Common overrides (add `--set key=value`; full list in the [chart reference](#helm-chart-reference)):

| Value | Default | When to change it |
|---|---|---|
| `persistence.size` | `2Gi` | More booking history |
| `persistence.storageClass` | cluster default | No default storage class |
| `bookingWindowDays` | `30` | How far ahead users can book |
| `gpuDiscovery.enabled` | `true` | Set `false` to declare GPUs by hand in `gpuConfig` instead of discovering them from nodes |
| `userNamespaces.template` | `user-{username}` | Book into differently named user namespaces, e.g. `{username}` |
| `userNamespaces.provision` | `true` | Set `false` if you create user namespaces, labels and LocalQueues yourself |
| `kueue.manageBaseline` | `true` | Set `false` if the ResourceFlavor and `unreserved` ClusterQueue come from GitOps |

## 2. Register the plugin with the dashboard

This adds the plugin to the dashboard's `MODULE_FEDERATION_CONFIG`, keeping any plugin already
registered there. It is safe to run again (after an upgrade or a namespace change).

```bash
DASHBOARD_NS=redhat-ods-applications
PLUGIN_NS=cp-gpu-booking

CURRENT=$(oc set env deployment/rhods-dashboard -n "$DASHBOARD_NS" --list \
  | sed -n 's/^MODULE_FEDERATION_CONFIG=//p' | head -1)
[ -n "$CURRENT" ] || CURRENT=$(oc get configmap federation-config -n "$DASHBOARD_NS" \
  -o jsonpath='{.data.module-federation-config\.json}')

NEW=$(CURRENT="$CURRENT" PLUGIN_NS="$PLUGIN_NS" python3 - <<'EOF'
import json, os
ns = os.environ["PLUGIN_NS"]
config = [e for e in json.loads(os.environ["CURRENT"] or "[]") if e.get("name") != "gpuBooking"]
config.append({
    "name": "gpuBooking",
    "backend": {
        "remoteEntry": "/remoteEntry.js", "authorize": False, "tls": False,
        "service": {"name": "gpu-booking", "namespace": ns, "port": 8080},
    },
    "proxyService": [{
        "path": "/gpu-booking/api", "pathRewrite": "/api", "authorize": True, "tls": False,
        "service": {"name": "gpu-booking-bff", "namespace": ns, "port": 3000},
    }],
})
print(json.dumps(config))
EOF
)
oc set env deployment/rhods-dashboard -n "$DASHBOARD_NS" "MODULE_FEDERATION_CONFIG=$NEW"
```

The dashboard pods restart; reload the dashboard after about two minutes.

> **Why the environment variable?** The RHOAI operator reverts edits to the `federation-config`
> ConfigMap, but not this variable. The `proxyService` entry forwards `/gpu-booking/api/*` to the
> backend together with the user's token, which the backend verifies
> ([how authentication works](../setup/RBAC.md#how-user-authentication-works)).

## 3. Grant access

The chart creates two ClusterRoles. Bind them to your OpenShift groups:

```bash
oc create clusterrolebinding gpu-booking-admins \
  --clusterrole=gpu-booking-admin --group=<gpu-admins-group>

oc create clusterrolebinding gpu-booking-users \
  --clusterrole=gpu-booking-user --group=<gpu-users-group>
```

Admins get the Admin Dashboard, system bookings for any namespace, and can delete any booking.
Without an admin binding, only cluster admins can use the Admin Dashboard. Optional extras (read-only Kueue
visibility for users, a guardrail against manual queue edits): [RBAC & Access Control](../setup/RBAC.md).

## 4. Verify

```bash
oc get pods -n cp-gpu-booking                       # gpu-booking and gpu-booking-bff Running
oc exec -n cp-gpu-booking deploy/gpu-booking-bff -- \
  curl -s http://localhost:3000/api/health          # backend answers
oc set env deployment/rhods-dashboard -n redhat-ods-applications --list \
  | sed -n 's/^MODULE_FEDERATION_CONFIG=//p' | head -1 | jq -r '.[].name'   # lists gpuBooking
```

Open the dashboard: **GPU Booking** appears in the sidebar, under **Community plugins**.

## 5. Kueue and user namespaces

With the default values the plugin creates the missing Kueue baseline and user namespaces itself.
Check [Configure GPU Queues and User Namespaces](../setup/CONFIGURE.md) if users cannot create
projects on your cluster, if you manage Kueue with GitOps, or to verify a first booking.

---

## Upgrade

```bash
helm upgrade gpu-booking oci://quay.io/rh-ai-community-plugins/gpu-booking-chart \
  --version 0.2.2 --namespace cp-gpu-booking
```

Bookings are kept (they live on the PVC). See [CHANGELOG.md](../../CHANGELOG.md) for changes
between versions.

## Uninstall

Remove the dashboard registration, then the release:

```bash
DASHBOARD_NS=redhat-ods-applications
CURRENT=$(oc set env deployment/rhods-dashboard -n "$DASHBOARD_NS" --list \
  | sed -n 's/^MODULE_FEDERATION_CONFIG=//p' | head -1)
NEW=$(printf '%s' "$CURRENT" | jq -c 'map(select(.name != "gpuBooking"))')
oc set env deployment/rhods-dashboard -n "$DASHBOARD_NS" "MODULE_FEDERATION_CONFIG=$NEW"

helm uninstall gpu-booking -n cp-gpu-booking
```

The booking database PVC is kept on purpose (`helm.sh/resource-policy: keep`). To delete all
booking data as well:

```bash
oc delete pvc gpu-booking-data -n cp-gpu-booking
oc delete namespace cp-gpu-booking
```

Kueue objects created for active bookings (one ClusterQueue per booked namespace, `reserved`
LocalQueues, `reserved-*` HardwareProfiles) are not removed by the uninstall. List them with
`oc get clusterqueues -l gpubooking.openshift.io/until`. Nor are the `unreserved` Cohort and the
ResourceFlavors and `unreserved` ClusterQueue the plugin created (label
`gpubooking.openshift.io/managed`).

---

## Helm chart reference

What the chart creates (in `cp-gpu-booking` unless `namespace` is overridden):

- `gpu-booking` Deployment, Service and ServiceAccount: the frontend (`remoteEntry.js`) on Nginx, port 8080
- `gpu-booking-bff` Deployment + Service: the Go backend, port 3000
- `gpu-booking-bff` ServiceAccount, ClusterRole and ClusterRoleBinding: the backend's
  permissions ([details](../setup/RBAC.md#backend-serviceaccount-permissions))
- `gpu-booking-user` and `gpu-booking-admin` ClusterRoles, for people
- `gpu-booking-data` PVC: the SQLite booking database
- `gpu-booking-gpu-config` ConfigMap, only when `gpuDiscovery.enabled=false`
- `gpu-booking-bff-namespace-guard` ValidatingAdmissionPolicy and binding, unless
  `bff.namespaceGuard.enabled=false`

### Frontend values

| Parameter | Default | Description |
|---|---|---|
| `namespace` | `cp-gpu-booking` | Target namespace for all namespaced resources |
| `image.repository` | `quay.io/rh-ai-community-plugins/gpu-booking` | Frontend container image |
| `image.tag` | `""` (defaults to appVersion) | Frontend image tag |
| `image.pullPolicy` | `IfNotPresent` | Image pull policy |
| `replicaCount` | `1` | Frontend replicas |
| `service.type` | `ClusterIP` | Frontend Service type |
| `service.port` | `8080` | Frontend Service port |
| `resources.requests.cpu` | `50m` | Frontend CPU request |
| `resources.requests.memory` | `64Mi` | Frontend memory request |
| `resources.limits.cpu` | `100m` | Frontend CPU limit |
| `resources.limits.memory` | `128Mi` | Frontend memory limit |

### Backend values

| Parameter | Default | Description |
|---|---|---|
| `bff.enabled` | `true` | Deploy the backend (the plugin does not work without it) |
| `bff.image.repository` | `quay.io/rh-ai-community-plugins/gpu-booking-bff` | Backend container image |
| `bff.image.tag` | `""` (defaults to appVersion) | Backend image tag |
| `bff.service.port` | `3000` | Backend Service port |
| `bff.tls.enabled` | `false` | Use an OpenShift serving cert for backend TLS |
| `bff.rbac.create` | `true` | Create the ClusterRole/ClusterRoleBinding for the backend SA |
| `bff.namespaceGuard.enabled` | `true` | ValidatingAdmissionPolicy limiting the backend to adding the Kueue/dashboard labels to namespaces (OpenShift 4.17+) |
| `bff.resources.requests.cpu` | `100m` | Backend CPU request |
| `bff.resources.requests.memory` | `256Mi` | Backend memory request |
| `bff.resources.limits.cpu` | `500m` | Backend CPU limit |
| `bff.resources.limits.memory` | `512Mi` | Backend memory limit |

### Persistence and backend tuning values

| Parameter | Default | Description |
|---|---|---|
| `persistence.enabled` | `true` | Create the SQLite data PVC |
| `persistence.size` | `2Gi` | PVC size |
| `persistence.storageClass` | `""` (cluster default) | Storage class for the PVC |
| `persistence.mountPath` | `/app/data` | PVC mount path in the backend pod |
| `bookingWindowDays` | `30` | How far ahead users can book |
| `kueue.syncEnabled` | `true` | Sync Kueue usage into the booking grid |
| `kueue.syncIntervalSeconds` | `30` | Kueue sync interval (seconds) |
| `kueue.bookingDays` | `7` | Days ahead, after today, that Kueue auto-bookings cover; `0`: through the coming Sunday |
| `gpuDiscovery.enabled` | `true` | Auto-discover GPU nodes/MIG slices (disable to use the static `gpuConfig`; the admin page's Discover button is then refused) |
| `gpuDiscovery.intervalSeconds` | `600` | Discovery re-scan interval (seconds) |
| `kueue.manageBaseline` | `true` | Create the GPU ResourceFlavor and `unreserved` ClusterQueue when missing |
| `userNamespaces.template` | `user-{username}` | User booking namespace name; `{username}` is the sanitized OpenShift username |
| `userNamespaces.provision` | `true` | Create missing user namespaces (as the user) and add Kueue labels + `default` LocalQueue |
| `gpuConfig` | H200 + MIG example | Static GPU resources, CPU and memory totals; used only when discovery is off |
| `gpuConfig.flavorName` | `h200` | Kueue ResourceFlavor the plugin uses when discovery is off, for resources without their own `flavor` |
| `gpuConfig.resources[].type` | `<flavor>/<resource>` | Booking key. Keep the `type` of an existing install (e.g. `nvidia.com/gpu`) so its bookings stay valid; omit it for new resources. Keys must be unique |
| `gpuConfig.resources[].memoryGB` | none | Optional GPU memory of one unit, as a whole number of GB, shown next to the resource name. Discovery fills it by itself |
| `gpuConfig.resources[].resource` | the resource's `type` | Kubernetes resource, e.g. `nvidia.com/gpu` |
| `gpuConfig.resources[].flavor` | `gpuConfig.flavorName` | ResourceFlavor of this GPU model (one per model). `share` is per flavor; `totalCpu`/`totalMemory` are split evenly between flavors |

For the complete list, see [`chart/values.yaml`](../../chart/values.yaml).
