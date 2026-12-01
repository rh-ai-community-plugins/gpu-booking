# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-01

### Added

- GitHub Actions CI: validates pull requests, pushes `latest` images to Quay from `main`,
  and publishes versioned images and the Helm chart on `vX.Y.Z` tags.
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
