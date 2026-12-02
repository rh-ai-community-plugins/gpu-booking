# Calendar & Navigation

<span class="badge">Topics: Calendar, Dates, Navigation</span>

---

## Mini Calendar

The mini calendar, below the GPU Usage Overview, shows a full month grid (Sunday to Saturday). It provides a quick overview of booking activity and lets you select dates for the booking grid below.

![images/calendar.png](images/calendar.png)

### Today indicator

Today's date is highlighted with a **TODAY** badge and a red ring. The app always starts on the current month with today selected.

### GPU usage badges

Each day with bookings shows a small badge with the GPU equivalents booked or in use that day across all resource types (e.g. `4/16`). A red badge means every GPU is booked or in use. This gives you an at-a-glance view of how busy each day is.

### Selecting dates

- **Click** a date to select it (replaces any existing selection)
- **Ctrl+click** (or Cmd+click on Mac) to toggle individual dates in a multi-selection
- **Shift+click** to select a range from the last clicked date to this one
- **Shift+Ctrl+click** to add a range to your existing selection

Selected dates are highlighted (today keeps its red ring). The booking grid below shows only the selected dates.

### Booking the selected dates

Click **Book GPU** under the calendar to open the booking dialog pre-filled with your selected date range (past dates are skipped). Right-clicking a current or future date and choosing **Book GPU** does the same.

### Weekend dates

Saturday and Sunday appear with a shaded background. You can still book GPU resources on weekends.

---

## Month Navigation

Use the left and right arrow buttons next to the month/year title to navigate between months. Changing month clears the date selection.

![images/month-nav.png](images/month-nav.png)

### Booking window

You can only navigate forward within the configured booking window (default: 30 days from today). Dates beyond the window appear greyed out in the calendar and cannot be selected.

### Back to today

When viewing a month other than the current one, a **Back to today** link appears. Click it to return to the current month and select today's date.

---

## My Bookings

The **My Bookings** button in the header lets you quickly find all your reservations:

1. Click **My Bookings** to select all dates and GPU types where you have reserved bookings (including those you made for a project) and navigate to the earliest month
2. The button is highlighted while active
3. Click **My Bookings** again to return to today, or click any calendar date to show that date

This is useful when you have bookings spread across multiple dates or months and want to review them all at once.

![images/my-bookings.png](images/my-bookings.png)

---

## GPU Usage Overview

The GPU Usage Overview panel shows a visual breakdown for the selected date (the first one selected when there are several).

![images/gpu-usage-panel.png](images/gpu-usage-panel.png)

### Stacked bars

Each resource type has a horizontal bar showing:

| Colour | Meaning |
|--------|---------|
| Red | Reserved bookings (user-created) |
| Green | Consumed bookings (auto-synced from Kueue workloads) |
| Orange | Outside Kueue: GPUs in use by pods Kueue does not manage (see [Kueue & Auto-Bookings](kueue)) |
| Grey | Free / available |

### Per-unit details

Each bar, and the strip of small segments below it, has one segment per GPU unit. Hover over a segment to see who has booked or uses that unit.

### Selecting a date

Click a date in the mini calendar to update the GPU Usage Overview for that day.

### Timezone-aware "today" view

When your local date differs from the UTC date (e.g. it is April 8 in GMT+10 but still April 7 in UTC), the GPU Usage Overview automatically includes bookings from **both dates**. This ensures you see all relevant bookings, including those created by users in other timezones. The subtitle shows both dates when this is active.

![images/per-unit-hover.png](images/per-unit-hover.png)

---

## Next Steps

- [Making Bookings](making-bookings) -- reserve and cancel GPU slots
- [Slots & Conflicts](slots-and-conflicts) -- understand how booking conflicts work
