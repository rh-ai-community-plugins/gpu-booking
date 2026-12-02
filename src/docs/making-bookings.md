# Making Bookings

<span class="badge">Topics: Book GPU, Edit, Cancel, Bulk Cancel, Override</span>

## Creating a Booking

You can book GPU resources directly from the calendar. You can book multiple resources across multiple days.

To book GPU resources, click **Reserve** on a free slot in the booking grid. The booking dialog opens with that day and one unit of that resource already filled in: pick the project, hours or more units if needed, then confirm.

To book several days at once, select them in the calendar, then click **Book GPU** under the calendar.

![images/make-booking.png](images/make-booking.png)

<div class="alert alert-info">
  <strong>Tip</strong>
  <p>Select multiple dates first (Ctrl+click or Shift+click in the calendar), then click <strong>Book GPU</strong> under the calendar: the dialog books the continuous range from the first to the last selected date.</p>
</div>

### Booking dialog fields

![images/booking-dialog.png](images/booking-dialog.png)

| Field | Description |
|-------|-------------|
| **Date Range** | Start and end dates for the booking. Pre-filled from your calendar selection or the **Reserve** button, can be overridden. |
| **Hours** | Start and end hours in your local timezone. Defaults to full day (00:00 to 00:00 +1d). The UTC equivalent is shown below when not a full day. |
| **Book for** | The namespace the GPUs are reserved for: your own namespace (default) or a project you administer. Not shown when editing. |
| **Resources** | +/- selectors for each GPU/MIG resource type. Shows available units and GPU equivalent weight per type. |
| **Description** | Free text field (max 160 characters) for noting the purpose of the booking (e.g., model training, inference testing). |

### GPU equivalents

The dialog shows a running total of GPU equivalents for your selection. A full GPU = 1.0 equivalent. MIG partitions are fractional, calculated from their memory relative to the full GPU.

![images/gpu-equivalents.png](images/gpu-equivalents.png)

### Availability

Each resource type shows how many units are available across your selected date range. Reserved bookings and GPUs **in use outside Kueue** count against availability — consumed (Kueue) bookings are shown but can be overridden and do not block your booking. The count in the grid is lower when there are consumed bookings: it leaves those units out too.

### Submitting

Click **Book N resources** to create all bookings at once. The system auto-finds available slot indices for each resource and date, starting with the unit you clicked **Reserve** or **Override** on. Consumed bookings are automatically evicted to make room.

---

## Booking for a Project You Administer

By default a booking reserves GPUs for **your own namespace** (by default `user-<username>`, created at your first booking if you may create projects). You can also book for any **data science project you administer** (you can create RoleBindings in it, e.g. you have the `admin` role), such as a team project or a shared model-serving project like `shared-maas`. GPU Booking administrators can book for any dashboard project they can see.

### Choosing the project

1. Open the booking dialog (click **Reserve** in the grid, or **Book GPU** under the calendar)
2. In **Book for**, pick the project. Your own namespace is selected by default. If it does not exist and you are not allowed to create projects, the dialog says so and you must pick a project you administer; with none, ask an administrator to create your namespace or to make you an administrator of a project
3. Choose the date range, hours, and resources as usual
4. Click **Book N resources for &lt;project&gt;**

<div class="alert alert-info">
  <strong>Tip</strong>
  <p>The list shows the dashboard projects you can see and administer. The project is checked again when you book: if you are no longer an administrator of it, the booking is rejected with a <em>you are not an admin of namespace &lt;name&gt;</em> error. If you can see a very large number of projects, only the first 50 are checked and the dialog says the list may be incomplete. If the list cannot be loaded, the dialog says so and the booking goes to your own namespace.</p>
</div>

### How project bookings appear

A booking for a project other than your own namespace is recorded as a **system booking** owned by the project:

- The booking shows the **project name** in place of a username, with a blue **system** badge
- It blocks other reservations exactly like any other reserved booking -- attempting to reserve a held slot returns a conflict
- Like user reservations, it automatically evicts consumed (Kueue) bookings when created
- Project bookings created by you are shown under **My Bookings** (with a Cancel button), even though they are owned by the project
- Cancelling a project booking is done by its creator, any administrator of the project (via the booking API), or a GPU Booking administrator via the [Admin Dashboard](admin)

### Quota and expiry

Project bookings behave identically to your own reservations for cluster capacity: when active, the project gets a ClusterQueue named after it, a `reserved` LocalQueue and `reserved-*` hardware profiles, and the shared Cohort quota is reduced. All active bookings for the same project (yours, your colleagues', and bookings for your own namespace made by a project admin) add up in that one queue. When the bookings expire, the reservation is drained and removed like any other.

<div class="alert alert-warning">
  <strong>Projects not yet in Kueue</strong>
  <p>When a reservation for a project starts, the plugin adds the <code>kueue.openshift.io/managed</code> label and a <code>default</code> LocalQueue to it if they are missing (unless your administrator turned namespace provisioning off). Pods created in that project afterwards wait in a Kueue queue and can be preempted when they run beyond a reservation; pods already running are not affected. The dialog warns you before you book for such a project, including your own namespace.</p>
</div>

---

## Editing a Booking

To modify an existing reservation:

1. Find your booking in the grid
2. Click its **Edit** button to open the booking dialog pre-filled with the existing booking details
3. Adjust the dates, hours, resources, or description as needed
4. Click **Save Changes**

You can change any aspect of the booking including the resource type, dates, and hours. The original booking is replaced only if everything you ask for can be booked; otherwise it stays as it was.

Bookings for a project have no **Edit** button: cancel and book again.

![images/edit-button.png](images/edit-button.png)

---

## Cancelling a Booking

To cancel one of your bookings:

1. Find your booking in the grid
2. Click its **Cancel** button, then click **Confirm** to proceed

![images/cancel-button.png](images/cancel-button.png)

You can only cancel your own reserved bookings, including those you made for a project. If you need to cancel someone else's booking, contact an administrator.

<div class="alert alert-warning">
  <strong>Note</strong>
  <p>Bookings on past dates are read-only in the grid: they have no Edit or Cancel button.</p>
</div>

---

## Bulk Cancel (Cancel All)

When you have many bookings across multiple dates and resource types, you can cancel them all at once using the **Cancel All** button.

### How to use

1. Click **My Bookings** in the toolbar — this shows all your reserved bookings and auto-selects the resource types you have bookings for

![images/my-bookings-cancel-all.png](images/my-bookings-cancel-all.png)

2. The **Cancel All (N)** button appears showing the total count of your reserved bookings from today on, across all selected resource types

### Filtering by resource type

If you only want to cancel bookings for specific resource types, use the **GPU type toggle bar** to deselect the types you want to keep. The Cancel All count updates automatically to reflect only the selected resources.

For example, if you booked both full GPU and MIG resources but only want to cancel the MIG bookings, deselect the full GPU type in the toggle bar.

*(The screenshot below predates the toggle bar and is not current.)*

![images/cancel-all-filtered.png](images/cancel-all-filtered.png)

### Confirmation

Clicking **Cancel All** shows a confirmation prompt. Click **Confirm** to proceed or **No** to go back.

![images/cancel-all-confirm.png](images/cancel-all-confirm.png)

<div class="alert alert-info">
  <strong>Tip</strong>
  <p>Bulk cancel only affects your own reserved bookings, including those you made for a project. Consumed (Kueue) bookings and other users' bookings are not affected.</p>
</div>

---

## Overriding Kueue Bookings

When Kueue auto-creates bookings based on active GPU workloads, those slots show a lightning bolt label and an amber **Override** button.

![images/kueue-override.png](images/kueue-override.png)

Clicking **Override** opens the booking dialog for that day and resource. Confirming it will:

1. Remove the Kueue auto-booking
2. Create a reserved booking in its place for the chosen namespace
3. The Kueue workload may be preempted to free up the resource for you (this happens once you use the resource you booked)

Reserved bookings always take priority over consumed bookings. This is useful when you need guaranteed access to a resource that is currently in use by an unreserved workload.

<div class="alert alert-info">
  <strong>How preemption works</strong>
  <p>Your reservation reduces the Cohort's available quota. Kueue will preempt the lowest-priority borrowing workload to honour your reservation. The workload will be re-queued and can resume when resources become available. Any preempted workloads will appear in the collapsible banner below the GPU Usage Overview.</p>
</div>

---

## Active Reservations

When your booking has an active Kubernetes reservation (ClusterQueue + LocalQueue created for your quota), the booking cell shows a snake indicator with your namespace, e.g. `user-jsmith`.

This means your reserved quota is live in the cluster and Kueue will protect your workloads from preemption within that allocation.

---

## Auto-Refresh

The booking grid automatically refreshes every 30 seconds to show the latest bookings. You can also click the **Refresh** button in the header at any time.

---

## Error Handling

If a booking operation fails, the error appears in the booking dialog, or in a banner at the top of the page (cancellations). Common errors:

| Error | Meaning |
|-------|---------|
| `slot_taken` | Returned by the single-booking API when the unit is reserved or in use outside Kueue on that date. The booking dialog uses another free unit instead. |
| `no_slots_available` | No free unit for the requested resources and dates. Try different dates or another resource. When only some units are free, a new booking gets those and the page shows a warning listing what is missing; an edit is refused and the original booking is kept. |
| `invalid_date`, `invalid_date_range` | A date is in the past or beyond the booking window, or the end date is before the start date. |
| `consumed_booking` | You tried to cancel a Kueue auto-booking. Use the Override button instead, or contact an admin. |
| `external_booking` | You tried to cancel a GPU in use outside Kueue. It frees up when the pod holding it stops. |
| `admin_required` | You called an admin function without admin permissions. |
| `you are not an admin of namespace <name>` | You tried to book for a project you are not an administrator of (or that does not exist, when its name would be hidden from you). Ask a project or cluster admin to make the booking. |
| `invalid_namespace` | The target project is not a valid Kubernetes namespace name (lowercase letters, numbers, and dashes, max 63 characters). |
| `a ClusterQueue named <name> exists and is not managed by the plugin` | The reservation queue of that namespace would be named `<name>`, but a ClusterQueue with that name already exists. Ask a cluster admin to rename or remove it. |
| `namespace_not_found` | The target project does not exist in the cluster (it may have been deleted). |
| Your namespace does not exist and cannot be created for you (`user_namespace_missing`) | Your booking namespace does not exist and you are not allowed to create projects, or the plugin is configured not to create it. Ask a cluster admin to create it. |
| `namespace_check_failed` | The namespace could not be checked. Try again, or ask a cluster admin to check the backend logs. |
| `namespace_create_failed` | Creating your booking namespace failed. Try again, or ask a cluster admin to check the backend logs. |
| Network error | The server may be temporarily unavailable. Try refreshing the page. |

---

## Next Steps

- [GPU Resources](gpu-resources) -- understand the different resource types and MIG partitions
- [Slots & Conflicts](slots-and-conflicts) -- learn how booking conflicts work
