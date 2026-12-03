# Admin Dashboard

<span class="badge">Topics: Bookings Management, Source Filter, Database Export/Import, Reservation Sync, Privacy</span>

---

## Overview

The admin dashboard provides a centralised view of all bookings across the cluster, with tools to manage bookings, control Kueue reservation sync, and export or import the database.

Admin access is determined by OpenShift RBAC -- the **Admin** menu entry is shown to OpenShift AI administrators (cluster admins included), and using the page requires the `admin` permission on `gpubooking.openshift.io/bookings` (the `gpu-booking-admin` role); without it the page shows **Access Denied**. See [RBAC & Access Control](rbac). No separate login is required.

![images/admin-overview.png](images/admin-overview.png)

---

## Admin Controls

The controls card at the top of the page provides:

- **Reservation Sync toggle** -- ON/OFF switch to enable or disable the reservation sync at runtime without redeploying
- **Hide namespaces**, **Hide users**, **Hide descriptions** -- what non-admins do not see in the booking pages (see **Privacy** below)
- **Discover GPUs** -- trigger an immediate GPU auto-discovery from the cluster, updating resource types, counts, and capacity without restarting the pod. Refused when GPU discovery is turned off in the chart (`gpuDiscovery.enabled=false`)
- **Export DB** -- download the current SQLite database as a backup
- **Choose DB** -- upload a replacement database file (choose the file, then click **Import**)
- **Delete All Old** -- remove all bookings before today's date with confirmation
- **Delete All** -- remove all bookings with confirmation

---

## Resource Filter

The GPU type toggles filter the bookings table by resource. Each toggle shows the resource name, its GPU memory and its number of units, and works from the keyboard (Tab to reach it, Space or Enter to switch it) as well as the mouse. Toggles are independent: select one to show only that resource, several to show those, and with no toggle pressed (the default), all resources are shown.

The booking count shows how many bookings the page lists out of all those found by the server, e.g. "18 of 129 bookings".

---

## Source Filter

The source filter buttons let you narrow bookings by their origin:

- **All** -- show all bookings (default)
- **Reserved** -- show only user-created bookings
- **Consumed** -- show only Kueue auto-bookings
- **Outside Kueue** -- show only GPUs in use outside Kueue

The source filter works in combination with the resource filter and text filter.

---

## Text Filter

The search box in the toolbar filters by user, date, resource, source, or description. Filtering is case-insensitive and matches substrings. This works in combination with the resource selector and source filter above.

---

## Database Export / Import

### Export

Click **Export DB** to download the current `bookings.db` file. The server flushes the WAL (Write-Ahead Log) before streaming the file, ensuring a consistent snapshot.

### Import

Click **Choose DB** to select a replacement SQLite database file (max 100MB), then click **Import**.

<div class="alert alert-warning">
  <strong>Warning</strong>
  <p>Importing a database replaces all existing bookings and the privacy settings: a database from an earlier release has none, so everything is visible. Export a backup first if you want to preserve the current data.</p>
</div>

---

## Bookings Table

The main table lists all bookings with sortable columns:

| Column | Description |
|--------|-------------|
| **ID** | Unique booking identifier (deterministic for auto-bookings, time-based for user bookings) |
| **User** | The booking owner (OpenShift username, owner of the namespace for auto-bookings, or target project for system bookings) |
| **Resource** | Booking key of the GPU type (e.g. `nvidia-l40s/nvidia.com/gpu`) |
| **Slot** | Slot index (0-based) |
| **Date** | Booking date (YYYY-MM-DD) |
| **Source** | **Reserved** (user), **Consumed** (Kueue) or **Outside Kueue** (GPU in use by a pod Kueue does not manage; `external` in the API), colour-coded. The help icon in the header explains each one |
| **Created** | Timestamp when the booking was created |
| **Actions** | Delete button with confirmation (none on Outside Kueue bookings) |

Click any sortable column header to sort; click again to reverse. The table shows 100 bookings per page by default.

![images/admin-bookings-table.png](images/admin-bookings-table.png)

---

## System Bookings

A booking made for a project other than the creator's own namespace is a **system booking**. Any user can make one from the **Book for** selector of the booking dialog for a dashboard project they administer (they can create RoleBindings in it); GPU Booking administrators can pick any dashboard project they can see (e.g. `demo-maas` for shared MaaS model-serving capacity). See [Making Bookings](making-bookings) for details.

In the bookings table, system bookings show the **target namespace** in the User column with a blue **system** badge. The creating user is recorded in the audit log and in the booking's email field.

To delete a system booking, use the table's **Delete** button like any other booking. The creator, any administrator of the target namespace, and GPU Booking administrators may delete it. System bookings are not shown under **My Bookings** unless you created them -- use the table's text filter with the namespace name to find them quickly.

---

## Deleting Bookings

### Single Booking

Click the **Delete** button on any row. A confirmation prompt appears with **Confirm** and **Cancel** buttons. Admin can delete any booking, including consumed Kueue bookings, except GPUs in use outside Kueue.

### Delete All Old

Click **Delete All Old** in the controls card to remove all bookings with a date before today. A confirmation modal appears before deletion proceeds. This is useful for cleaning up expired bookings without affecting today's or future bookings.

### Delete All

Click **Delete All** in the controls card. A confirmation modal appears before deletion proceeds. After deletion, consumed bookings and GPUs in use outside Kueue will be repopulated on the next Kueue sync cycle.

---

## Reservation Sync Toggle

The **Reservation Sync** switch in the controls card controls whether the server manages the reservation ClusterQueues at runtime.

- **ON** -- the server creates, updates and cleans up reservation ClusterQueues
- **OFF** -- reservation management is paused; existing bookings and ClusterQueues are not affected, and auto-bookings from Kueue are still synced

The switch is ON again when the backend restarts.

This is useful for maintenance windows or debugging without needing to redeploy.

---

## Privacy

![images/admin-privacy.png](images/admin-privacy.png)

Three switches in the controls card hide information from non-admins in the booking pages. All are off by default.

| Switch | What non-admins see |
|--------|---------------------|
| **Hide namespaces** | "Hidden namespace" in place of project names |
| **Hide users** | "Hidden user" in place of usernames. Namespaces named like a user namespace are hidden too, because their name is the username |
| **Hide descriptions** | No description on other people's bookings |

With **Hide users** or **Hide namespaces**, the preemption banner also leaves out the workload name and message (for a user's own workloads, only the message). A booking does not show the active reservation marker when its owner or its namespace is hidden.

- Users still see in full their own bookings, the bookings they created for a project, and what runs in their own namespace. Their own namespace is never hidden from them.
- Project administrators do not see their colleagues' bookings of the project in full.
- Users with the `gpu-booking-admin` role, and this page, are not affected.
- The settings are stored in the database.
- Descriptions are free text: hide them too if users write names in them.

The switches only affect the plugin's own pages and API. Users with read access to the cluster can still see the ClusterQueues named after namespaces: see [RBAC & Access Control](rbac).

---

## Auto-Refresh

The admin dashboard automatically refreshes every 30 seconds to show the latest bookings and sync state. You can also click **Refresh** at any time.

---

## Next Steps

- [RBAC & Access Control](rbac) -- how admins are determined and how to grant access
- [Kueue & Quota Model](kueue-quota-model) -- what the reservation sync creates
- [Cluster Prerequisites](cluster-prerequisites) -- what must exist before install
