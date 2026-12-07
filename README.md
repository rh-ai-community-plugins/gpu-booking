# GPU Booking Plugin

A community plugin for the **Red Hat OpenShift AI (RHOAI) Dashboard** that provides GPU resource reservation with Kueue integration. Users reserve GPU quota (full GPUs or MIG slices) for a time window; the backend provisions the matching Kueue ClusterQueue/LocalQueue/HardwareProfile resources and cleans them up when the reservation expires.

![GPU Booking page: usage overview and calendar](src/docs/images/overview.png)

![Booking dialog: dates, hours, project and GPUs](src/docs/images/booking-dialog.png)

## Quick Start

**You need:** an OpenShift cluster with OpenShift AI, the Kueue operator and GPU nodes
([prerequisites](docs/setup/PREREQUISITES.md)); `oc` logged in as cluster-admin; `helm`,
`python3` and `jq`.

**1. Install the chart**

```bash
helm install gpu-booking oci://quay.io/rh-ai-community-plugins/gpu-booking-chart \
  --version 0.2.2 --namespace cp-gpu-booking --create-namespace
```

**2. Register the plugin with the dashboard.** Run the script in
[Install on OpenShift, step 2](docs/deployment/OPENSHIFT_DEPLOY.md#2-register-the-plugin-with-the-dashboard).
It adds the plugin to the dashboard's `MODULE_FEDERATION_CONFIG` without dropping other plugins.

**3. Grant access**

```bash
oc create clusterrolebinding gpu-booking-admins --clusterrole=gpu-booking-admin --group=<gpu-admins-group>
oc create clusterrolebinding gpu-booking-users  --clusterrole=gpu-booking-user  --group=<gpu-users-group>
```

**4. Kueue and user namespaces: nothing to do by default.** The plugin creates the GPU
ResourceFlavor and the shared `unreserved` ClusterQueue if they are missing, creates each user's
`user-<username>` namespace at their first booking (as the user), and adds the Kueue labels and
`default` LocalQueue it needs. If users cannot create projects on your cluster, or you manage
Kueue with GitOps, see [Configure GPU queues and user namespaces](docs/setup/CONFIGURE.md).

**5. Use it.** Reload the dashboard after about two minutes: **GPU Booking** is in the sidebar,
under **Community plugins**.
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
on a `vX.Y.Z` tag. It needs the `QUAY_USERNAME` and `QUAY_PASSWORD` repository secrets (a Quay robot
account with write access to `gpu-booking`, `gpu-booking-bff` and `gpu-booking-chart`).

To test a pull request on a cluster, add the `push-images` label to it: CI pushes both images tagged
`pr-<number>` (and again on each new commit). Install the chart from the PR's checkout:

```bash
helm upgrade --install gpu-booking chart/ --namespace cp-gpu-booking --create-namespace \
  --set image.tag=pr-<number> --set bff.image.tag=pr-<number> \
  --set image.pullPolicy=Always --set bff.image.pullPolicy=Always
```

`pr-<number>` is overwritten on each push, hence `Always`. After a new push, pull it with
`oc rollout restart deploy/gpu-booking deploy/gpu-booking-bff -n cp-gpu-booking`.

To cut a release:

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
