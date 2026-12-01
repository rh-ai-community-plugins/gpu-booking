# GPU Booking Plugin

A community plugin for the **Red Hat OpenShift AI (RHOAI) Dashboard** that provides GPU resource reservation with Kueue integration. Users reserve GPU quota (full GPUs or MIG slices) for a time window; the backend provisions the matching Kueue ClusterQueue/LocalQueue/HardwareProfile resources and cleans them up when the reservation expires.

## Quick Start

**You need:** an OpenShift cluster with OpenShift AI, the Kueue operator and GPU nodes
([prerequisites](docs/setup/PREREQUISITES.md)); `oc` logged in as cluster-admin; `helm`,
`python3` and `jq`.

**1. Install the chart**

```bash
helm install gpu-booking oci://quay.io/rh-ai-community-plugins/gpu-booking-chart \
  --version 0.2.0 --namespace cp-gpu-booking --create-namespace
```

**2. Register the plugin with the dashboard.** Run the script in
[Install on OpenShift, step 2](docs/deployment/OPENSHIFT_DEPLOY.md#2-register-the-plugin-with-the-dashboard).
It adds the plugin to the dashboard's `MODULE_FEDERATION_CONFIG` without dropping other plugins.

**3. Grant access**

```bash
oc create clusterrolebinding gpu-booking-admins --clusterrole=gpu-booking-admin --group=<gpu-admins-group>
oc create clusterrolebinding gpu-booking-users  --clusterrole=gpu-booking-user  --group=<gpu-users-group>
```

**4. Prepare Kueue (once).** Create a GPU ResourceFlavor and the shared `unreserved`
ClusterQueue: [Configure, steps 1–2](docs/setup/CONFIGURE.md#1-create-the-gpu-resourceflavor).

**5. Onboard each user.** Bookings go to the namespace `user-<username>`, which you create:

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

**6. Use it.** Reload the dashboard after about two minutes: **GPU Booking** is in the sidebar.
Book a GPU as `alice`, then check that `oc get clusterqueue user-alice` exists. Troubleshooting
and the full checks: [Configure, step 6](docs/setup/CONFIGURE.md#6-verify).

## What it is

- **Frontend** — Webpack 5 Module Federation plugin (Module Federation name `gpuBooking`, route `/gpu-booking`) served by Nginx, loaded by the RHOAI Dashboard host at runtime.
- **Backend** (`cmd/backend/`, `pkg/`) — Go API server on port 3000. Verifies users via TokenReview/SubjectAccessReview, persists bookings in SQLite on a PVC, manages Kueue resources with its ServiceAccount, and auto-discovers GPU nodes/MIG slices.

## Repository layout

```text
chart/                  Helm chart (frontend Deployment/Service + backend Deployment/Service + RBAC + PVC)
cmd/backend/            Go backend entry point
pkg/                    Go packages (api, database, kube)
src/                    Frontend source
config/                 Webpack configs
plugin.yaml             Charter registry + Module Federation plugin manifest
Containerfile           Frontend image (UBI9 node → UBI9 nginx, port 8080)
Containerfile.bff       Backend image (UBI9 go-toolset 1.25 → UBI9 minimal, port 3000)
scripts/                Build tooling (chart version sync)
```

## Build

```bash
make build          # frontend production build to dist/
make test           # frontend (vitest) + Go tests
make lint-chart     # helm lint chart/
make image          # build both container images (podman/docker)
```

See `make help` for all targets.

## Release

CI ([.github/workflows/ci.yaml](.github/workflows/ci.yaml)) validates every pull request, pushes
`latest` images to Quay on each merge to `main`, and publishes versioned images plus the Helm chart
on a `vX.Y.Z` tag. To cut a release:

```bash
npm version X.Y.Z --no-git-tag-version && node scripts/sync-chart-version.js
# update CHANGELOG.md, merge, then tag the merge commit:
git tag vX.Y.Z && git push origin vX.Y.Z
```

## Documentation

- [Install on OpenShift](docs/deployment/OPENSHIFT_DEPLOY.md) — install, register, grant access,
  verify, upgrade, uninstall, chart values
- [Configure GPU queues and user namespaces](docs/setup/CONFIGURE.md) — Kueue setup and user
  onboarding, step by step
- [Cluster prerequisites](docs/setup/PREREQUISITES.md) — installing OpenShift AI, Kueue and the
  GPU stack
- Background: [Kueue & quota model](docs/setup/KUEUE_QUOTA_MODEL.md),
  [RBAC & access control](docs/setup/RBAC.md)

## Support

- Repo: https://github.com/rh-ai-community-plugins/gpu-booking
- Issues: https://github.com/rh-ai-community-plugins/gpu-booking/issues
