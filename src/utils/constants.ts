export interface GPUResource {
  name: string;
  /** Bookable key: "<model>/<resource>", e.g. nvidia-l40s/nvidia.com/gpu (static configs may set their own). */
  type: string;
  /** Kubernetes extended resource, e.g. nvidia.com/gpu (absent from old backends). */
  resource?: string;
  /** Kueue ResourceFlavor backing this resource. */
  flavor?: string;
  count: number;
  share: number;
  gpuEquivalent: number;
  /** GPU memory of one unit in GB (absent from old backends, static configs without it, and before GPU feature discovery labels the node). */
  memoryGB?: number;
}

export interface Booking {
  id: string;
  user: string;
  email: string;
  resource: string;
  slotIndex: number;
  date: string;
  slotType: string;
  createdAt: string;
  source: string;
  description: string;
  startHour: number;
  endHour: number;
  utcOffset: number;
  bookingType?: string;
}

export function isSystemBooking(b: Booking): boolean {
  return b.bookingType === 'system';
}

/** Source of the rows the backend writes for GPUs held by pods Kueue does not manage. */
export const EXTERNAL_SOURCE = 'external';

/** Display names of the booking sources (the API and database keep the raw values). */
export const SOURCE_LABELS: Record<string, string> = {
  reserved: 'Reserved',
  consumed: 'Consumed',
  [EXTERNAL_SOURCE]: 'Outside Kueue',
};

export const sourceLabel = (source: string): string => SOURCE_LABELS[source] ?? source;

/** One-line explanations of the booking sources and the Free state (tooltips, popovers; same wording as the help pages). */
export const SOURCE_HELP: Record<string, string> = {
  reserved: 'Booked by a user or an admin.',
  consumed: 'In use by a running Kueue workload. It can be overridden.',
  [EXTERNAL_SOURCE]: 'In use by a pod Kueue does not manage. It cannot be booked until the pod stops.',
  free: 'Neither booked nor in use. It can be booked.',
};

export const OVERRIDE_HELP = 'Book this unit over the auto-booking. The running workload may be preempted.';
export const CONSUMED_MARKER_HELP = "Automatic booking created from a Kueue workload's GPU usage.";

/** Explains the GPU memory shown next to a resource: MIG slices (resource key contains "/mig-") differ from full GPUs. */
export const gpuMemoryHelp = (r: Pick<GPUResource, 'type' | 'resource'>): string =>
  (r.resource ?? r.type).includes('/mig-')
    ? 'Memory of this MIG slice.'
    : 'GPU memory reported by the NVIDIA driver (usable memory, slightly below the nominal size).';

/** Tooltip of one GPU cell held outside Kueue: same text as the source explanation. */
export const EXTERNAL_TITLE = SOURCE_HELP[EXTERNAL_SOURCE];

/** A unit that cannot be booked: reserved, or in use outside Kueue. Consumed units can be overridden. */
export function blocksBooking(b: Pick<Booking, 'source'>): boolean {
  return b.source === 'reserved' || b.source === EXTERNAL_SOURCE;
}

/**
 * Units of a resource bookable on every one of the dates: its count minus the units blocked
 * (reserved or in use outside Kueue) on the busiest date. excludeId leaves out the booking
 * being edited.
 */
export function maxAvailable(
  bookings: Booking[],
  resource: Pick<GPUResource, 'type' | 'count'> | undefined,
  dates: string[],
  excludeId?: string,
): number {
  if (!resource) return 0;
  let min = resource.count;
  for (const date of dates) {
    const blocked = bookings.filter(
      (b) => b.resource === resource.type && b.date === date && b.slotType === 'full' && b.id !== excludeId && blocksBooking(b),
    ).length;
    min = Math.min(min, resource.count - blocked);
  }
  return Math.max(0, min);
}

/** "48 GB", or "" when the memory is unknown. */
export function formatGpuMemory(r: Pick<GPUResource, 'memoryGB'>): string {
  return r.memoryGB && r.memoryGB > 0 ? `${r.memoryGB} GB` : '';
}

/** Text of a GPU type toggle: "L40S · 45 GB (4 units)". */
export function gpuToggleText(r: Pick<GPUResource, 'name' | 'count' | 'memoryGB'>): string {
  const mem = formatGpuMemory(r);
  return `${r.name}${mem ? ` · ${mem}` : ''} (${r.count} unit${r.count !== 1 ? 's' : ''})`;
}

export const FALLBACK_GPU_RESOURCES: GPUResource[] = [
  { name: 'Full GPU', type: 'nvidia.com/gpu', count: 8, share: 1.0, gpuEquivalent: 1.0 },
];

export function buildGpuEquivalentMap(resources: GPUResource[]): Record<string, number> {
  const m: Record<string, number> = {};
  for (const r of resources) m[r.type] = r.gpuEquivalent;
  return m;
}

/** Page subtitle detail: the GPU models (from the full-GPU resource names) and MIG partitioning. */
export function gpuModelSummary(resources: GPUResource[]): string {
  const models = resources
    .filter((r) => r.name.endsWith(' Full GPU'))
    .map((r) => r.name.replace(/ Full GPU$/, ''));
  const hasMig = resources.some((r) => (r.resource ?? r.type).includes('/mig-'));
  const parts = [];
  if (models.length > 0) parts.push(models.join(', '));
  if (hasMig) parts.push(models.length > 0 ? 'with MIG partitioning' : 'MIG partitions');
  return parts.join(' ');
}

export function totalGpuEquivalents(resources: GPUResource[]): number {
  return resources.reduce((sum, r) => sum + r.count * r.gpuEquivalent, 0);
}

export const SLOT_TYPE = 'full';

// Data colours for the resource dots: mid-tones kept at 3:1 or more (WCAG non-text) against
// both the light (#fff/#f2f2f2) and dark (#292929/#151515) PatternFly page backgrounds.
const KNOWN_RESOURCE_COLORS: Record<string, string> = {
  'nvidia.com/gpu': '#2F7FD6',
  'nvidia.com/mig-3g.71gb': '#8A6FE0',
  'nvidia.com/mig-2g.35gb': '#009596',
  'nvidia.com/mig-1g.18gb': '#B07F00',
};

const COLOR_PALETTE = [
  '#2F7FD6', '#8A6FE0', '#009596', '#B07F00',
  '#D4503F', '#4A9A3A', '#B0703A', '#2E8FB0',
  '#C0509A', '#7A8A99',
];

const dynamicColorCache: Record<string, string> = {};

export function getResourceColor(resourceType: string): string {
  if (KNOWN_RESOURCE_COLORS[resourceType]) return KNOWN_RESOURCE_COLORS[resourceType];
  if (dynamicColorCache[resourceType]) return dynamicColorCache[resourceType];
  const used = new Set([...Object.values(KNOWN_RESOURCE_COLORS), ...Object.values(dynamicColorCache)]);
  const color = COLOR_PALETTE.find((c) => !used.has(c))
    || COLOR_PALETTE[Object.keys(dynamicColorCache).length % COLOR_PALETTE.length];
  dynamicColorCache[resourceType] = color;
  return color;
}

export const RESOURCE_COLORS = KNOWN_RESOURCE_COLORS;

// Booking-state fills. The CSS variables are defined in components/styles.css from PatternFly
// tokens that differ per theme; --gpu-on-<state> is the readable text colour to draw on a fill.
export const FREE_COLOR = 'var(--gpu-free)';
export const CONSUMED_COLOR = 'var(--gpu-consumed)';
export const RESERVED_COLOR = 'var(--gpu-reserved)';
export const EXTERNAL_COLOR = 'var(--gpu-external)';

export const MONTH_NAMES = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

export const DAY_HEADERS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

export const DEFAULT_BOOKING_WINDOW_DAYS = 30;

export const HOUR_OPTIONS = Array.from({ length: 25 }, (_, i) => i);

export function formatDate(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, '0');
  const d = String(date.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

export function todayStr(): string {
  return formatDate(new Date());
}

export function isWeekend(dateStr: string): boolean {
  const [y, m, d] = dateStr.split('-').map(Number);
  const day = new Date(y, m - 1, d).getDay();
  return day === 0 || day === 6;
}

export function getMonthDates(year: number, month: number): string[] {
  const dates: string[] = [];
  const daysInMonth = new Date(year, month + 1, 0).getDate();
  for (let d = 1; d <= daysInMonth; d++) {
    dates.push(formatDate(new Date(year, month, d)));
  }
  return dates;
}

export function getMonthStartOffset(year: number, month: number): number {
  return new Date(year, month, 1).getDay();
}

export function isInBookingWindow(dateStr: string, windowDays: number): boolean {
  const now = new Date();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const [y, m, d] = dateStr.split('-').map(Number);
  const date = new Date(y, m - 1, d);
  const maxDate = new Date(today);
  maxDate.setDate(maxDate.getDate() + windowDays);
  return date >= today && date < maxDate;
}

export function isPastDate(dateStr: string): boolean {
  const now = new Date();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const [y, m, d] = dateStr.split('-').map(Number);
  const date = new Date(y, m - 1, d);
  return date < today;
}

/** A reserved booking of the user, or created by them for a project, that is not over (past dates are read-only). */
export function isCancellable(b: Pick<Booking, 'user' | 'email' | 'source' | 'date'>, currentUser: string): boolean {
  return (b.user === currentUser || b.email === currentUser) && b.source === 'reserved' && !isPastDate(b.date);
}

export function getUtcOffsetHours(dateStr: string): number {
  const [y, m, d] = dateStr.split('-').map(Number);
  return -new Date(y, m - 1, d).getTimezoneOffset() / 60;
}

export function formatHour(h: number): string {
  if (h === 24) return '00:00 +1d';
  return `${String(h).padStart(2, '0')}:00`;
}

export function getDateRange(a: string, b: string): string[] {
  const [startStr, endStr] = a < b ? [a, b] : [b, a];
  const [sy, sm, sd] = startStr.split('-').map(Number);
  const [ey, em, ed] = endStr.split('-').map(Number);
  const start = new Date(sy, sm - 1, sd);
  const end = new Date(ey, em - 1, ed);
  const dates: string[] = [];
  for (const cur = new Date(start); cur <= end; cur.setDate(cur.getDate() + 1)) {
    dates.push(formatDate(cur));
  }
  return dates;
}
