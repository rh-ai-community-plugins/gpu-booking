# RBAC & Access Control

<span class="badge">Topics: RBAC, TokenReview, SubjectAccessReview, ClusterRoles</span>

---

The plugin uses Kubernetes RBAC in two places: the **backend's ServiceAccount** (created by the Helm chart, no action needed) and **your users' identities** (you control who is an admin by binding ClusterRoles to groups).

## How your identity is checked

Every API call travels through the RHOAI dashboard's proxy with your OpenShift Bearer token. The backend then:

1. **TokenReview** -- exchanges the token for your username and groups
2. **SubjectAccessReview** -- asks the API server whether you have the **`admin` verb** on `gpubooking.openshift.io/bookings`
3. Caches the result for 5 minutes; requests without a valid token get `401`

<div class="alert alert-info">
  Any authenticated dashboard user can view the calendar and create bookings — the <code>admin</code> verb only gates privileged features: the Admin Dashboard, system bookings for any project, and deleting any booking. Administrators of a project can book for it, and cancel its bookings, without it. Access to the plugin route itself follows the dashboard's <code>allowedGroups</code> configuration.
</div>

## Backend ServiceAccount permissions

The chart creates a `gpu-booking-bff` ClusterRole + ClusterRoleBinding automatically:

| API group | Resources | Verbs |
|-----------|-----------|-------|
| `authentication.k8s.io` | `tokenreviews` | `create` |
| `authorization.k8s.io` | `subjectaccessreviews` | `create` |
| `kueue.x-k8s.io` | `clusterqueues`, `localqueues` | `get, list, create, patch, delete` |
| `kueue.x-k8s.io` | `cohorts` | `get, create, patch` |
| `kueue.x-k8s.io` | `workloads` | `list` |
| `kueue.x-k8s.io` | `resourceflavors` | `get, list, create` |
| `infrastructure.opendatahub.io` | `hardwareprofiles` | `get, list, create, patch, delete` |
| core | `nodes` | `list` |
| core | `pods` | `list` |
| core | `namespaces` | `get, patch` |

Cluster-scoped is inherent here: ClusterQueues, Cohorts and ResourceFlavors are cluster-scoped objects, and GPU discovery reads all nodes. `create` (not just patch) is required because the reservation sync uses server-side apply. A `ValidatingAdmissionPolicy` shipped with the chart limits `patch` on namespaces to adding the Kueue and dashboard labels. Missing user namespaces are created with the user's own token, not the ServiceAccount's.

## Granting users and admins access

The chart ships two ClusterRoles for people — bind them to your OpenShift groups:

```bash
# Admins: full admin dashboard, system bookings for any project, delete-any
oc create clusterrolebinding gpu-booking-admins \
  --clusterrole=gpu-booking-admin \
  --group=my-gpu-cluster-admins

# Regular users
oc create clusterrolebinding gpu-booking-users \
  --clusterrole=gpu-booking-user \
  --group=my-gpu-cluster-users
```

- **`gpu-booking-user`** grants `bookings: use` on `gpubooking.openshift.io`
- **`gpu-booking-admin`** grants `bookings: use, admin`

<div class="alert alert-warning">
  Without an <code>admin</code> binding, only cluster admins can use the Admin Dashboard — the SubjectAccessReview fails for every other user. Bind the admin role to at least one group.
</div>

The **Admin** menu entry is separate: the dashboard shows it to OpenShift AI administrators (cluster admins included). An OpenShift AI administrator without the `gpu-booking-admin` role sees the entry, but the page shows **Access Denied**. A user with the role who is not an OpenShift AI administrator does not see the entry; the page still works for them at `/gpu-booking/admin`.

## Recommended: Kueue visibility for users

Users who submit workloads benefit from read access to queue state. A useful pattern is a `kueue-cluster-visibility` ClusterRole — `get, list, watch` on `clusterqueues`, `localqueues`, `cohorts`, `workloads` and `resourceflavors` (plus status `get`), bound to the user group — and a namespace-scoped `kueue-user-ns` variant for LocalQueue/Workload detail. The YAML of the first one is in the repository: `docs/setup/RBAC.md`.

This role lets users see the ClusterQueues named after namespaces, even when an administrator [hides names](admin) in the booking pages.

Do **not** give end users write access to ClusterQueues or Cohorts — the backend's ServiceAccount is the only writer, keeping the cohort quota math consistent.

## Optional guardrail

If users hold broad edit rights in their namespaces, a `ValidatingAdmissionPolicy` can deny your users' mutations of `clusterqueues` (and `cohorts`/`resourceflavors`), so manual changes can't drift the quota model. See `docs/setup/RBAC.md` for a ready-made policy.

---

## Next Steps

- [Cluster Prerequisites](cluster-prerequisites) -- what must exist before install
- [Kueue & Quota Model](kueue-quota-model) -- what the ServiceAccount creates
- [Admin Dashboard](admin) -- what admins can do once bound
