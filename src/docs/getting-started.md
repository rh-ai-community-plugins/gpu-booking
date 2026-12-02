# Getting Started

<span class="badge">Topics: Overview, Login, Navigation</span>

---

## Introduction

The GPU Booking app lets you reserve GPU resources for your AI/ML workloads on OpenShift. The app automatically discovers available GPUs in the cluster -- you can book full GPUs or smaller MIG (Multi-Instance GPU) partitions for specific hours, full days, or multiple days ahead.

### What you can do

- Browse a calendar view of GPU availability across all resource types
- Reserve GPU slots with flexible date ranges and hour windows, for yourself or for a project you administer
- Multi-select GPU resource types to view multiple grids at once
- See who has booked what and when
- Edit or cancel your existing reservations
- View GPU usage from Kueue workloads, and GPUs in use outside Kueue
- Override auto-bookings from Kueue when you need guaranteed access
- Quickly find all your bookings with the **My Bookings** button

![images/overview.png](images/overview.png)

---

## Logging In

The booking app is part of the OpenShift AI dashboard. Log in to the dashboard with your OpenShift credentials, then open **GPU Booking** under **Community plugins** in the sidebar. **Bookings** is the main page.

Once authenticated, your username is automatically used for all bookings you create -- no additional sign-up required.

---

## Page Layout

The main page has a header and a main content area:

### Header

The header at the top shows:

- **App title** and description
- **Local clock** -- live datetime in your browser's timezone, updated every second
- **My Bookings button** -- toggles to show all dates with your reservations
- **Refresh button** -- manually reload booking data
- **Help button** -- opens this documentation

![images/header.png](images/header.png)

### Main Content Area

Below the header you will find, from top to bottom:

1. **GPU Usage Overview** -- visual bar chart of resource utilisation for the selected day
2. **Preempted Workloads** -- collapsible banner showing any workloads that have been preempted by Kueue or wait for quota (hidden when none)
3. **Mini calendar** -- month view with navigation, today indicator, and GPU usage badges, with the **Book GPU** button under it
4. **GPU type toggle bar** -- the GPU types to show in the grid
5. **Booking grid(s)** -- detailed table of all slots with Reserve/Override/Edit/Cancel buttons, one grid per selected resource type

![images/main-content.png](images/main-content.png)

### GPU type toggle bar

The toggle bar lists the GPU types discovered in the cluster, each with its unit count. Click a type to add it to or remove it from the view; at least one type always stays selected. When several types are selected, a separate booking grid is shown for each, and each availability cell names its type.

*(The screenshots in this help were taken before the toggle bar replaced the resource cards in the header and are not current.)*

---

## Next Steps

- [Calendar & Navigation](calendar) -- learn how to navigate dates and months
- [Making Bookings](making-bookings) -- reserve your first GPU slot
- [GPU Resources](gpu-resources) -- understand the different GPU types available

<div class="alert alert-info">
  <strong>Cluster administrator?</strong> See <a href="cluster-prerequisites">Cluster Prerequisites</a>, <a href="kueue-quota-model">Kueue &amp; Quota Model</a> and <a href="rbac">RBAC &amp; Access Control</a> under Cluster Setup in the sidebar.
</div>
