# FAQ

<span class="badge">Topics: Questions, Troubleshooting</span>

---

## General

### How far ahead can I book?

The booking window is configurable (default: 30 days from today). You can see available dates in the calendar -- greyed-out dates are outside the booking window.

### Can I book weekends?

Yes. Weekend dates are shown with a shaded background in the calendar but are fully bookable.

### Can I book specific hours instead of a full day?

Yes. Open the booking dialog (click **Reserve** in the grid, or **Book GPU** under the calendar) and adjust the start and end hours. Hours are shown in your local timezone; the grid shows them with your UTC offset. The default is full day.

### Can I book multiple resource types at once?

Yes. In the booking modal, use the +/- buttons to add multiple GPU and MIG resource types in a single booking. Each resource type will have its own slot indices allocated automatically.

### How do I see multiple resource types at once?

Use the GPU type toggle bar under the calendar: click a type to add it to or remove it from the view (at least one stays selected). A separate booking grid is shown for each selected type, and each row names its type.

### I can't see a colleague's booking for today

Bookings are stored as date strings (e.g. `2026-04-07`). If your colleague is in a different timezone, their "today" may be a different calendar date to yours. The GPU Usage Overview automatically combines both your local date and the UTC date when they differ, so you should see all current bookings there. You can also click the adjacent date in the calendar to check.

### Why do I see "Hidden user" or "Hidden namespace"?

An administrator chose to hide the names of other users or their projects. Two cells with the same label are not necessarily the same person. Your own bookings are always shown in full. Your own namespace is never hidden from you. Bookings of a project you administer made by someone else are hidden too. Descriptions can also be hidden.

### Can I see past bookings?

Yes, those of the last 7 days: click a past date in the calendar (use the arrows to go back a month if needed). Past dates show as read-only with a **HISTORY** badge.

### Where can I find all my bookings?

Click the **My Bookings** button in the header. It selects all dates with your reserved bookings and navigates to the earliest month. Click it again to return to today.

---

## Booking Issues

### I got a "slot_taken" error

The booking page does not return this error: the dialog picks another free unit. Only API clients calling `POST /api/bookings` get it, when the unit is reserved or in use outside Kueue on that date.

### I got a "no_slots_available" error

There is no free unit for the resource types and dates you requested. Try choosing different dates, or using a different resource type.

### I cannot cancel a booking

There are a few reasons this can happen:

- **Past booking** -- bookings on past dates have no **Cancel** button in the grid (**Cancel All** still removes yours of the last 7 days)
- **Not your booking** -- you can only cancel bookings you created; a project's administrators can also cancel its bookings through the API
- **Consumed booking** -- auto-bookings from Kueue cannot be cancelled by normal users. Use the **Override** button to replace it with your own reserved booking, or ask an administrator
- **In use outside Kueue** -- the GPU frees up when the pod holding it stops

### How do I cancel all my bookings at once?

Click **My Bookings**, then click the **Cancel All (N)** button that appears. To cancel only specific resource types, deselect the ones you want to keep from the GPU type toggle bar before clicking Cancel All. See [Making Bookings](making-bookings) for details.

### Can I edit a booking?

Yes. Click **Edit** on your booking in the grid (bookings for a project cannot be edited: cancel and book again). The booking modal opens pre-filled with the existing booking details. After saving, the old booking is cancelled, then a new one is created with the updated settings.

### My booking disappeared

If a consumed auto-booking you were looking at disappeared, the underlying workload likely completed and the sync process removed the booking. Reserved bookings are never removed automatically.

---

## Kueue

### What does the lightning bolt mean?

The lightning bolt indicates a consumed auto-booking -- a slot that was automatically reserved because a GPU workload is actively running in that namespace.

### Can I override a consumed booking?

Yes. Click the amber **Override** button: the booking dialog opens for that day and resource, and confirming it replaces the consumed booking with your reserved booking. Your reservation will take priority and the Kueue workload may be preempted.

### Will overriding a consumed booking stop someone's job?

It may. When you override, Kueue reduces the shared pool quota and may preempt the lowest-priority borrowing workload. The job will be re-queued and can restart when resources free up.

### How do I see which workloads have been preempted?

A collapsible banner appears between the GPU Usage Overview and the calendar whenever any workloads have been preempted or wait for quota. Click it to expand and see the owner, workload name, preemption reason, and timestamp for each one (some of it can be hidden by an administrator). It updates every 30 seconds and hides when there are none. See [Kueue & Auto-Bookings](kueue) for more details.

### Why do consumed bookings keep reappearing after an admin deletes them?

The sync process runs every 30 seconds by default. If the underlying workload is still active, the booking will be recreated. To permanently remove it, the workload itself needs to be stopped.

---

## Resources & Reservations

### What happens when I book a slot?

Two things happen:

1. A booking record is created in the database (with optional description and hour range)
2. When the booking starts, Kubernetes resources (ClusterQueue, LocalQueue, HardwareProfile) are created to reserve GPU quota for your namespace, or for the project you booked for

Your workloads submitted to the `reserved` LocalQueue are protected from preemption.

### How do I use my reservation?

In the dashboard, pick a **Reserved ...** hardware profile, or submit your workloads to the `reserved` LocalQueue in the namespace. Kueue will schedule them using your reserved quota, which is protected from preemption by unreserved workloads.

### When does my reservation expire?

Reservations expire based on the booking's end hour, in the timezone of the user who booked:
- **Full day** bookings expire at midnight (00:00 next day)
- **Custom hour** bookings expire at the specified end hour

When a namespace has several active bookings, the reservation lasts until the latest end among them. Expired Kubernetes resources are automatically cleaned up: workloads still running on the reservation are evicted and wait until the namespace is booked again, or until you resubmit them to the `default` LocalQueue.

### What is the difference between MIG sizes?

See [GPU Resources](gpu-resources) for a detailed breakdown of the available MIG partition sizes and guidance on choosing the right one for your workload.

### The resource types changed after a cluster update

The app auto-discovers GPU resources from the cluster every 10 minutes by default. If the cluster's GPU hardware or MIG configuration changes (e.g., switching from H100 to L40S, or enabling/disabling MIG), the GPU type toggles update when you reload the page. An administrator can also trigger immediate re-discovery from the admin dashboard using the **Discover GPUs** button.

### My booking no longer reserves anything after an upgrade

On a cluster with several GPU models, bookings made before the upgrade to per-model GPU types cannot be matched to a model. Cancel them and book again.

### What is a system booking? Why is there a namespace instead of a username?

GPU Booking administrators and **namespace administrators** (users who can create RoleBindings in the target namespace) can create **system bookings** -- reservations for a namespace rather than for themselves, such as shared model-serving capacity (e.g. the `shared-maas` namespace hosting MaaS models). The booking shows the namespace name with a blue **system** badge instead of a username. System bookings reserve capacity for workloads in that namespace and follow the same conflict, preemption, and expiry rules as user reservations. See [Making Bookings](making-bookings) for details.

---

## Next Steps

- [Getting Started](getting-started) -- back to basics
- [GPU Resources](gpu-resources) -- resource type details
- [Cluster Prerequisites](cluster-prerequisites) / [RBAC & Access Control](rbac) -- for cluster administrators
