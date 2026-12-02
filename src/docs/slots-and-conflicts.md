# Slots & Conflicts

<span class="badge">Topics: Slots, Hours, Conflicts, Rules</span>

---

## Booking Slots

Each booking occupies a slot defined by the combination of resource type, unit index (slot), and date. All bookings use a single "full" slot type -- there are no separate AM/PM slot types.

### Hour ranges

Bookings can optionally specify a start and end hour, in the timezone of the user who books. When no hours are specified, the booking covers the full day (00:00 to 00:00 next day).

| Booking type | Hours | Description |
|-------------|-------------|-------------|
| Full day | 00:00 -- 00:00 +1d | Entire day (default) |
| Custom hours | e.g. 14:00 -- 22:00 | Specific hour range |

Custom hours only decide when the reservation is active. They do not split a unit: the booking holds its unit for the whole date. The grid shows custom hours as entered, with the UTC offset they were entered in, e.g. 14:00 -- 22:00 (UTC+2).

<div class="alert alert-info">
  <strong>Timezone handling</strong>
  <p>The booking modal shows hours in your browser's local timezone with the UTC equivalent displayed below. The backend stores the hours with your UTC offset and uses it to compute when the reservation starts and ends.</p>
</div>

---

## Conflict Rules

The system enforces uniqueness per resource + unit + date to prevent double-booking:

### Database constraint

The underlying database has a UNIQUE constraint on:

- Resource type (e.g., `nvidia-l40s/nvidia.com/gpu`)
- Slot index (unit number)
- Date
- Slot type (always `"full"`)

This guarantees that two users cannot book the exact same unit on the same date, even in the rare case of simultaneous requests.

### Reserved vs. consumed priority

When a conflict exists between a reserved (user) booking and a consumed (Kueue) booking:

- **Reserved always wins** -- the consumed booking is automatically evicted
- Units that are reserved or in use outside Kueue are refused
- The bulk booking endpoint auto-finds available slot indices and handles eviction automatically

### Visual indicators

- **Reserve** button -- the slot is available, click to open the booking dialog for it
- **Your username** -- you have booked this slot (with Edit and Cancel buttons)
- **Another username** -- someone else has booked this slot
- **Lightning bolt + Override** -- consumed auto-booking, can be overridden
- **In use outside Kueue** -- a pod not managed by Kueue holds this GPU; it cannot be booked until the pod stops (see [Kueue & Auto-Bookings](kueue))

![images/slot-states.png](images/slot-states.png)

---

## Booking Expiry

Bookings have hour-aware expiry times based on the `end_hour` field:

| Booking type | Expires at (timezone of the user who booked) |
|-------------|-----------------|
| Full day (end_hour=24) | 00:00 the following day |
| Custom hours (e.g. end_hour=18) | 18:00 on the booking date |

When a namespace has several active bookings, the reservation's `gpubooking.openshift.io/until` label uses the latest end among them.

Once a booking expires, the associated Kubernetes reservation resources (ClusterQueue, LocalQueue, HardwareProfile) are cleaned up automatically by the reservation cleaner (runs every 2 minutes). Workloads still running on the reservation are evicted first; see [Kueue & Quota Model](kueue-quota-model).

---

## Next Steps

- [Making Bookings](making-bookings) -- reserve and cancel slots
- [GPU Resources](gpu-resources) -- available resource types
- [FAQ](faq) -- common questions
