# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.2] - 2026-12-07

### Fixed

- In the booking dialog, moving the From date past the To date moves To to the same day, and
  moving To before From moves From to the same day, so the range is always valid and an
  inverted range becomes a one-day reservation.

## [0.2.1] - 2026-12-03

### Added

- The GPU memory of each resource shows next to its name in the admin page's GPU type toggles,
  the booking dialog, the booking page's GPU type toggles and the usage panel (e.g. "45 GB").
  Full GPUs take it from the `nvidia.com/gpu.memory` node label, MIG slices from the profile name;
  `GET /api/config` returns it as `memoryGB`, left out when unknown. Static configs need the new
  optional chart value `gpuConfig.resources[].memoryGB` (whole number) to show it (#13).
- Short explanations in place: a help popover on the admin Source column, tooltips on the usage
  legend, the calendar's Override button and consumed marker, and the GPU memory (#14).

### Changed

- The admin table's Source column now reads Reserved, Consumed or Outside Kueue, like the filter
  buttons and the usage legend, instead of the raw API value `external` (#12).

### Fixed

- MIG profiles with a suffix, such as the media-extensions `1g.10gb+me` or any `+me.all` variant
  (advertised as `nvidia.com/mig-1g.10gb.me`), are now discovered with their memory instead of
  being dropped. MIG profiles that share a memory size (3g.20gb and 4g.20gb) no longer share one
  `reserved-...` HardwareProfile: they get `reserved-mig-<N>g-<M>gb[-<suffix>]`, while names that
  were already unambiguous (`reserved-mig-<M>gb`) stay the same. A workbench that used a renamed
  reservation profile (the formerly shared `reserved-mig-<M>gb`) must pick the new one after the
  upgrade. The old profile is removed on the next reservation sync (#18).
- The admin page's resource filter is now a row of toggle buttons like the booking page's GPU
  type toggles: reachable and switchable from the keyboard, with their state announced, and
  several resources can be selected without Ctrl/Cmd+click. Nothing selected still shows all
  resources (#16).
- A calendar cell for a GPU in use outside Kueue now explains itself in a tooltip on its
  "in use outside Kueue" label, reachable from the keyboard, instead of a mouse-only native
  title; the namespace is included unless the privacy settings hide it (#17).

## [0.2.0] - 2026-12-02

### Added

- Three admin switches hide namespaces, users or descriptions from non-admins in the booking
  pages (all visible by default; `POST /api/admin/privacy`, `privacy` in `GET /api/admin`). The
  backend removes them from its answers; users still see their own bookings in full. With
  namespaces hidden, or with users hidden for a name that matches the user namespace template,
  booking for a project that does not exist answers like a project the user does not
  administer. Importing a database replaces these settings. See
  [RBAC & Access Control](docs/setup/RBAC.md#limits-of-hiding-names) for the limits.
- GPUs held by pods Kueue does not manage (model servers, unmanaged namespaces, other teams'
  workloads) show in the grid as **in use outside Kueue** (`source: "external"`) and are not
  bookable: bookings skip them, cancelling returns `external_booking`. The kueue sync finds them
  from the pods on the GPU nodes (their GPU requests beyond the namespace's Kueue usage) and
  takes them off the `unreserved` Cohort's GPU quota. A count shows once two syncs in a row
  see it, and stays while pods cannot be listed. The backend now needs `list` on pods (chart
  RBAC updated).
- One bookable resource per GPU model: GPU discovery groups nodes by `nvidia.com/gpu.product`
  and gives each model (and its MIG profiles) its own Kueue ResourceFlavor. It reuses a flavor
  selecting exactly that model's nodes, else creates one named after the model (`nvidia-l40s`)
  on `nvidia.com/gpu.product`. A namespace's reservation queue lists only the models it booked,
  so its workloads run on those; the `unreserved` Cohort lists every model, with CPU/memory from
  that model's nodes. Workloads still request `nvidia.com/gpu`: when a namespace booked two
  models, Kueue picks between them unless the workload sets a `nvidia.com/gpu.product` node
  selector. The static `gpuConfig` accepts per-resource `resource` and `flavor`;
  `/api/config` returns both.
- The plugin keeps the `unreserved` ClusterQueue it created (now labeled
  `gpubooking.openshift.io/managed: baseline`) listing every GPU flavor; an unlabeled one is
  left alone and what it lacks is logged.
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

### Changed

- Booking page order is now usage overview, calendar, GPU type selector, booking grid. The GPU
  type cards at the top are replaced by a toggle bar above the grid (a click toggles a type).
- All text in the booking pages meets WCAG AA contrast in light and dark themes (PatternFly theme
  tokens instead of fixed colours and opacity dimming).
- Clicking a date shows its booking grid, and a **Book GPU** button under the calendar opens the
  booking dialog for the selected dates (right-click still works).
- The **Reserve** and **Override** buttons in the booking grid open the booking dialog, prefilled
  with that day and one unit of that resource, instead of booking at once for your own
  namespace; the clicked unit is booked first (`preferredSlots` in `POST /api/bookings/bulk`).
  The dialog always shows **Book for**, and warns before booking for a project that is not yet
  managed by Kueue (the plugin adds the `kueue.openshift.io/managed` label when the reservation
  starts). `GET /api/namespaces` returns `needsKueueLabel` for such projects.
- The **Admin** menu entry is only shown to OpenShift AI administrators (cluster admins included).
- When the user's own namespace does not exist and they may not create projects, the booking
  dialog says so and only offers the projects they administer. `GET /api/namespaces` then leaves
  it out and returns its name as `missingNamespace`.
- `POST /api/bookings/bulk` now rejects dates outside the booking window (`invalid_date`), like
  single bookings.
- **Breaking on clusters with several GPU models.** Bookings are keyed `<model>/<resource>`
  (`nvidia-l40s/nvidia.com/gpu`) instead of the bare resource. On upgrade, the plugin rewrites
  the keys of existing bookings when a single model has that resource, so single-model clusters
  need no action and keep the same Kueue objects. With several models, bookings made before the
  upgrade cannot be mapped to a model: their namespaces keep their existing queue until it
  expires, then they reserve nothing and users must rebook. Static `gpuConfig` resources keep
  their explicit `type` as their key.
- Bookings whose key matches no current GPU resource are held: their namespace's existing queue
  is kept as it is until its end, instead of being drained.
- With GPU discovery on, the reservation sync waits for the first discovery instead of applying
  the built-in fallback config. A GPU node that briefly loses its product label or GPUs keeps
  its model's keys (0 units) until it is gone.
- The admin **Discover GPUs** action is refused (409) when `gpuDiscovery.enabled=false`: its
  result was not persisted and rewrote booking keys.
- Reservation HardwareProfiles of models no longer booked, or under an older name, are deleted
  at the next sync; with several models each is named after its flavor
  (`reserved-nvidia-l40s-gpu`) and capped at that model's CPU/memory.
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
- Documentation drops the site-specific `kueue-managed` namespace label.
- Installation docs rewritten as step-by-step commands: a README quick start, a reworked
  install guide (registration script that keeps other plugins, upgrade, uninstall), a new
  [Configure GPU Queues and User Namespaces](docs/setup/CONFIGURE.md) guide, and a check-first
  prerequisites page. Site-specific group names and examples removed from the RBAC guide.

### Fixed

- Editing a booking no longer loses it when the changes cannot be booked: the original is replaced
  in one transaction, or kept (`replaceId` in `POST /api/bookings/bulk`).
- When only part of a booking could be made, the booking page now lists what is missing.
- **Cancel All** leaves out bookings on past dates.
- Kueue auto-booking IDs no longer collide between GPU models or MIG sizes in one namespace
  (`kueue_<namespace>_<type>_s<slot>_<date>`); existing auto-bookings are renamed on the next
  sync.
- Mixed GPU models (e.g. L40S, L4 and T4 nodes, all advertising `nvidia.com/gpu`) were summed
  into one bookable resource named after one model, and a booking could run on any of them.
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
- The backend ServiceAccount now has `create` permission on
  `infrastructure.opendatahub.io/hardwareprofiles`, which it needs to create reserved
  HardwareProfiles (Helm chart ClusterRole and `plugin.yaml` RBAC).
  ([#1](https://github.com/rh-ai-community-plugins/gpu-booking/pull/1))

### Removed

- `SKILLS_DATA_DIR` environment variable (use `DB_PATH`).
- Argo CD annotations on plugin-created LocalQueues, and the
  `gpu-config-plugin.openshift.io/managed` ResourceFlavor preference in GPU discovery.

## [0.1.0] - 2026-10-03

### Added

- Initial release: GPU booking plugin for the RHOAI Dashboard (Module Federation
  frontend), Go backend with SQLite persistence and Kueue integration, and Helm chart.

[Unreleased]: https://github.com/rh-ai-community-plugins/gpu-booking/compare/v0.2.2...HEAD
[0.2.2]: https://github.com/rh-ai-community-plugins/gpu-booking/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/rh-ai-community-plugins/gpu-booking/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/rh-ai-community-plugins/gpu-booking/releases/tag/v0.2.0
[0.1.0]: https://github.com/rh-ai-community-plugins/gpu-booking/releases/tag/v0.1.0
