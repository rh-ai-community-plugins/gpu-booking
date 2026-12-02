# Documentation

Start with the steps, read the background when you need it.

## Install and configure

1. [Cluster Prerequisites](setup/PREREQUISITES.md) — check the cluster, install what is missing
   (OpenShift AI, Kueue, NFD, GPU operator)
2. [Install on OpenShift](deployment/OPENSHIFT_DEPLOY.md) — Helm install, dashboard registration,
   access, verification, upgrade, uninstall, chart values
3. [Configure GPU Queues and User Namespaces](setup/CONFIGURE.md) — ResourceFlavor, `unreserved`
   ClusterQueue, user and shared namespace onboarding

## Background

- [Kueue & Quota Model](setup/KUEUE_QUOTA_MODEL.md) — the `unreserved` cohort design, what the
  plugin creates per booking, expiry and draining, GitOps vs plugin-managed objects
- [RBAC & Access Control](setup/RBAC.md) — how users are authenticated, the backend's
  permissions, supporting roles and guardrails
