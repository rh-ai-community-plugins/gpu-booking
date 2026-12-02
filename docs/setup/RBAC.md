# RBAC & Access Control

The plugin touches the Kubernetes API on two fronts, and each has its own RBAC story:

1. **The backend's ServiceAccount** — performs all Kueue/HardwareProfile/node operations on
   behalf of the app. Created automatically by the Helm chart.
2. **The end user's identity** — forwarded as a Bearer token and verified per-request to decide
   *who* the user is and *whether they are an admin*. Controlled by ClusterRoles you bind to
   your users and groups.

---

## How user authentication works

Every `/api/*` request arrives through the RHOAI dashboard's proxy with the user's OpenShift
Bearer token (`authorize: True` in the `proxyService` entry). The backend's auth middleware
then:

1. **TokenReview** — exchanges the Bearer token for the authenticated user's name and groups
   (`authentication.k8s.io/tokenreviews`, verb `create`)
2. **SubjectAccessReview** — asks the API server whether that user has the **`admin` verb** on
   `gpubooking.openshift.io/bookings` (`authorization.k8s.io/subjectaccessreviews`, verb
   `create`). This is what the `gpu-booking-admin` ClusterRole grants.
3. **Cache** — the resulting identity is cached for 5 minutes (keyed by a hash of the token);
   `/health` bypasses auth entirely.

The result (`username`, `groups`, `is_admin`) is attached to the request context. Requests
without a valid token get `401`.

> **Note:** the middleware does not check a `use` verb — any authenticated dashboard user can
> view the calendar and create bookings. Access to the plugin's *route* is governed by the
> dashboard's `allowedGroups` configuration; the admin verb only gates privileged operations
> (admin dashboard, system bookings for any namespace, deleting any booking). Administrators
> of a namespace (users who can create RoleBindings in it) can book for it and cancel its bookings
> without it.

## Backend ServiceAccount permissions

The Helm chart creates a `gpu-booking-bff` ClusterRole + ClusterRoleBinding
([`chart/templates/bff-rbac.yaml`](../../chart/templates/bff-rbac.yaml)):

| API group | Resources | Verbs | Why |
|---|---|---|---|
| `authentication.k8s.io` | `tokenreviews` | `create` | Verify user Bearer tokens |
| `authorization.k8s.io` | `subjectaccessreviews` | `create` | Determine admin users, the projects a user administers, and whether they may create projects |
| `kueue.x-k8s.io` | `clusterqueues` | `get, list, create, patch, delete` | Reservation queues + shared pool |
| `kueue.x-k8s.io` | `localqueues` | `get, list, create, patch, delete` | `reserved` and `default` LocalQueues per namespace; auto-bookings from live usage |
| `kueue.x-k8s.io` | `cohorts` | `get, create, patch` | Shrink/restore the `unreserved` cohort |
| `kueue.x-k8s.io` | `workloads` | `list` | Preemption banner |
| `kueue.x-k8s.io` | `resourceflavors` | `get, list, create` | Resolve the flavor used in quotas; create it if missing (`kueue.manageBaseline`) |
| `infrastructure.opendatahub.io` | `hardwareprofiles` | `get, list, create, patch, delete` | `reserved-*` profiles for workbench launches |
| `""` (core) | `nodes` | `list` | GPU/MIG discovery from node allocatable |
| `""` (core) | `pods` | `list` | GPUs held by pods outside Kueue: shown as not bookable, taken off the `unreserved` cohort (listed per GPU node) |
| `""` (core) | `namespaces` | `get, patch` | Check namespaces exist; read the owner label; add the Kueue/dashboard labels (`userNamespaces.provision`) |

Notes:

- **`create` on ClusterQueues/LocalQueues/Cohorts/HardwareProfiles is required for server-side apply** — the
  sync uses `PATCH apply-patch+yaml`, which needs create rights for objects that do not exist
  yet.
- **`patch` on namespaces is limited by a ValidatingAdmissionPolicy** shipped with the chart
  (`bff.namespaceGuard.enabled`): the backend may only add the `kueue.openshift.io/managed` and
  `opendatahub.io/dashboard` labels; any other label or annotation change is denied.
- **`list` on pods is cluster-wide and exposes full pod specs** (environment variables included)
  to the backend's ServiceAccount, although the backend only lists the pods of GPU nodes and
  reads their GPU requests. Drop the rule if that is not acceptable: GPUs in use outside Kueue
  are then not detected (a warning is logged each sync).
- **Missing user namespaces are created with the user's own token** (an OpenShift
  `ProjectRequest`), not the ServiceAccount's, so your self-provisioning policy decides.
- **Cluster-scoped is inherent**: ClusterQueues, Cohorts and ResourceFlavors are cluster-scoped
  API objects, and GPU discovery needs to read all nodes. The chart cannot scope these to a
  namespace. The only namespaced objects the backend manages (LocalQueues, HardwareProfiles)
  are still reached through the ClusterRole for simplicity.
- If you *must* restrict further, the HardwareProfile rules can be converted to a `Role` in each
  booked namespace (where the `reserved-*` profiles live) — at the cost of more bindings to
  maintain.

## Granting users and admins access

The chart also ships two ClusterRoles for *people*:

```yaml
# gpu-booking-user — marks regular users of the plugin
rules:
  - apiGroups: ["gpubooking.openshift.io"]
    resources: ["bookings"]
    verbs: ["use"]

# gpu-booking-admin — enables admin features
rules:
  - apiGroups: ["gpubooking.openshift.io"]
    resources: ["bookings"]
    verbs: ["use", "admin"]
```

Bind them to your OpenShift groups (the backend's SubjectAccessReview sees group memberships
from the TokenReview, so group bindings are the idiomatic path):

```bash
# Admins: full admin dashboard, system bookings for any namespace, delete-any
oc create clusterrolebinding gpu-booking-admins \
  --clusterrole=gpu-booking-admin \
  --group=<gpu-admins-group>

# Regular users
oc create clusterrolebinding gpu-booking-users \
  --clusterrole=gpu-booking-user \
  --group=<gpu-users-group>
```

Without an `admin` binding only cluster admins can use the Admin Dashboard: the
SubjectAccessReview returns `false` for every other user.

The **Admin** menu entry is separate: the RHOAI dashboard shows it to its own administrators
(the `adminGroups` of the `auth` resource, and cluster admins). An OpenShift AI administrator
without the `gpu-booking-admin` role sees the entry but the page answers "Access Denied", so bind
the role to your OpenShift AI admin groups too. A user with the role who is not an OpenShift AI
administrator does not see the entry; `/gpu-booking/admin` still works for them.

## Recommended supporting roles

Users interacting with workloads and queues benefit from read access to Kueue state. These roles
are independent of the plugin and useful on any Kueue cluster:

**`kueue-cluster-visibility`** — cluster-wide read-only view of queues, bound to the user group:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: kueue-cluster-visibility
rules:
  - apiGroups: ["kueue.x-k8s.io"]
    resources: [cohorts, clusterqueues, localqueues, workloads, resourceflavors, workloadpriorityclasses]
    verbs: [get, list, watch]
  - apiGroups: ["kueue.x-k8s.io"]
    resources: ["clusterqueues/status", "localqueues/status", "workloads/status"]
    verbs: [get]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: kueue-cluster-visibility
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: kueue-cluster-visibility
subjects:
  - kind: Group
    name: <gpu-users-group>
    apiGroup: rbac.authorization.k8s.io
```

**`kueue-user-ns`** — namespace-scoped variant (LocalQueues/Workloads + pending-workload
visibility), bound via `RoleBinding` in each user namespace, for example when you
[onboard a user](CONFIGURE.md#3-onboard-a-user).

Do **not** grant end users write access to ClusterQueues or Cohorts — the plugin's ServiceAccount
is the only writer, which keeps the cohort math consistent.

## Limits of hiding names

The admin page can hide namespaces, users and descriptions from non-admins (**Hide namespaces**,
**Hide users**, **Hide descriptions**). The backend then leaves them out of its answers.

- Only the plugin's own pages and API are covered. Anyone with read access to the cluster still
  sees the rest: with the `kueue-cluster-visibility` role above, users can list the ClusterQueues,
  which are named after namespaces. Do not bind it to users who must not see these names.
- Project administrators do not see their colleagues' bookings of their project in full.
- Users with the `admin` verb see everything.
- The settings are stored in the database. Importing a database replaces them.

## Optional guardrail: block manual queue mutation

If users have broad edit rights in their namespaces (e.g. `admin`), a
ValidatingAdmissionPolicy can stop them from mutating the shared Kueue objects:

```yaml
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: gpu-booking-protect-clusterqueues
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
      - apiGroups: ["kueue.x-k8s.io"]
        apiVersions: ["*"]
        operations: ["CREATE", "UPDATE", "DELETE"]
        resources: ["clusterqueues"]
  validations:
    - expression: |
        !request.userInfo.groups.exists(g, g == '<gpu-users-group>')
      message: "ClusterQueues are managed by the GPU Booking plugin."
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: gpu-booking-protect-clusterqueues
spec:
  policyName: gpu-booking-protect-clusterqueues
  validationActions: [Deny]
```

Adjust the group and resource list (add `cohorts`, `resourceflavors`) to your environment.

## Related pages

- [Cluster Prerequisites](PREREQUISITES.md) — the components these permissions operate on
- [Kueue & Quota Model](KUEUE_QUOTA_MODEL.md) — what the ServiceAccount does with them
- [Deploying the Plugin on OpenShift](../deployment/OPENSHIFT_DEPLOY.md) — `bff.rbac.create`
  chart value and the registration step
