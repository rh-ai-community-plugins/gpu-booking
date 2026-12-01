# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- The plugin sets up Kueue and user namespaces itself, so admins only install and register it:
  - creates the GPU ResourceFlavor and the `unreserved` ClusterQueue when missing
    (`kueue.manageBaseline`, default on; existing objects are never modified);
  - creates a missing user namespace at the first booking through an OpenShift
    `ProjectRequest` made with the user's own token, and refuses the booking with
    `user_namespace_missing` when the user may not create projects;
  - adds the `kueue.openshift.io/managed` / `opendatahub.io/dashboard` labels and a `default`
    LocalQueue to namespaces it books into (`userNamespaces.provision`, default on).
  The backend ServiceAccount gains `patch` on namespaces and `get`/`create` on
  ResourceFlavors; a ValidatingAdmissionPolicy (`bff.namespaceGuard.enabled`) restricts the
  namespace patch to adding those two labels.
- `userNamespaces.template` chart value (default `user-{username}`) to name user booking
  namespaces.

- `flavorName` in the static GPU config (`gpuConfig.flavorName` chart value, default `h200`):
  the Kueue ResourceFlavor used when GPU discovery is off. It was hard-coded to `h200` before.
- Book for any project you administer: the booking dialog has a **Book for** selector listing
  your own namespace (the default) and the dashboard projects you administer (all dashboard
  projects for cluster admins). It replaces the free-text "System namespace" field. Backed by
  a new `GET /api/namespaces` endpoint, which lists projects with the user's own token and
  checks at most 50 of them per request (`"truncated": true` and a note in the dialog beyond
  that).

### Changed

- One Kueue ClusterQueue per booked namespace, named after the namespace: the user bookings and
  system bookings for the same namespace are summed into one reservation instead of two
  ClusterQueues fighting over the namespace's `reserved` LocalQueue. System booking queues are
  renamed from `system-<namespace>` to `<namespace>`. On upgrade the old `system-*` queues are
  drained automatically: workloads on them are evicted and re-queued, the old queue is deleted
  once empty, and the next sync creates the new queue and moves the namespace's `reserved`
  LocalQueue to it (the namespace's reserved quota is unavailable for a sync cycle or two).
- A booking whose `targetNamespace` is the user's own namespace is a normal user booking.
- Bookings for a namespace whose name is already used by a ClusterQueue the plugin did not
  create (for example a namespace named `unreserved`) are refused with a conflict error, and
  the reservation sync never applies over such a queue. Reservations the sync could not apply
  are no longer subtracted from the `unreserved` cohort.

- Labels on plugin-managed Kueue ClusterQueues, LocalQueues and HardwareProfiles now use the
  `gpubooking.openshift.io/` prefix instead of `rhai-tmm.dev/` (`until`, `namespace`,
  `draining`, `drain-start`). Active reservations are relabeled on the next sync; objects
  with the old labels are still found and cleaned up.
- The booking owner of a namespace now comes from the `gpubooking.openshift.io/owner` label,
  then the `openshift.io/requester` annotation, then the namespace name. The legacy
  `rhai-tmm.dev/owner` label is still read.
- Go module path is now `github.com/rh-ai-community-plugins/gpu-booking`.
- Documentation drops the site-specific `kueue-managed` namespace label and no longer claims
  the plugin creates user namespaces.
- Installation docs rewritten as step-by-step commands: a README quick start, a reworked
  install guide (registration script that keeps other plugins, upgrade, uninstall), a new
  [Configure GPU Queues and User Namespaces](docs/setup/CONFIGURE.md) guide, and a check-first
  prerequisites page. Site-specific group names and examples removed from the RBAC guide.

### Fixed

- Expired or cancelled reservations now actually evict their running workloads. The drain used to
  delete the namespace's `reserved` LocalQueue at once; Kueue finds an admitted workload's
  ClusterQueue through that LocalQueue, so `HoldAndDrain` never evicted anything and the queue
  was force-deleted after 30 minutes while the workloads kept running on quota already returned
  to the cohort. The LocalQueue is now kept until nothing is admitted on the queue; only the
  `reserved-*` HardwareProfiles are removed at drain start. Evicted workloads wait as pending
  until the namespace is booked again (or are resubmitted to the `default` LocalQueue). The
  sync and the expiry cleaner no longer run concurrently, the cleaner is skipped when the sync
  before it failed, and a failed queue status read no longer counts as "no workloads".
- Usernames containing dots now map to valid namespace names (`alice.smith` →
  `user-alice-smith`); they produced invalid `user-alice.smith` names before.
- The active-reservation marker in the booking grid now uses the same sanitized queue name as
  the reservation sync (it showed `user-<raw username>` for usernames with uppercase letters
  or an email domain).
- Every plugin-created ClusterQueue now records its namespace in a label, so cleanup finds the
  right namespace with any namespace name template.

### Removed

- `SKILLS_DATA_DIR` environment variable (use `DB_PATH`).
- Argo CD annotations on plugin-created LocalQueues, and the
  `gpu-config-plugin.openshift.io/managed` ResourceFlavor preference in GPU discovery.

## [0.2.0] - 2026-12-01

### Added

- GitHub Actions CI: validates pull requests, pushes `latest` images to Quay from `main`,
  and publishes versioned images and the Helm chart on `vX.Y.Z` tags. Labeling a pull request
  `push-images` pushes its images tagged `pr-<number>` for testing on a cluster.
- Namespace administrators (users who can create RoleBindings in a namespace) can now
  create system bookings for that namespace, not only cluster administrators. The backend
  checks this with a SubjectAccessReview that honors group memberships. Creators see their
  system bookings under **My Bookings** and can cancel them; any administrator of the
  target namespace and cluster administrators can delete them too.
  ([#3](https://github.com/rh-ai-community-plugins/gpu-booking/pull/3))
- Cluster prerequisites, RBAC and Kueue quota model documentation, in `docs/setup/` and
  in the in-app help.
  ([#2](https://github.com/rh-ai-community-plugins/gpu-booking/pull/2))

### Fixed

- The backend ServiceAccount now has `create` permission on
  `infrastructure.opendatahub.io/hardwareprofiles`, which it needs to create reserved
  HardwareProfiles (Helm chart ClusterRole and `plugin.yaml` RBAC).
  ([#1](https://github.com/rh-ai-community-plugins/gpu-booking/pull/1))

## [0.1.0] - 2026-10-03

### Added

- Initial release: GPU booking plugin for the RHOAI Dashboard (Module Federation
  frontend), Go backend with SQLite persistence and Kueue integration, and Helm chart.

[Unreleased]: https://github.com/rh-ai-community-plugins/gpu-booking/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/rh-ai-community-plugins/gpu-booking/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/rh-ai-community-plugins/gpu-booking/releases/tag/v0.1.0
