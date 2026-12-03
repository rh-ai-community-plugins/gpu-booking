import { describe, it, expect } from 'vitest';
import {
  formatDate,
  todayStr,
  isWeekend,
  getMonthDates,
  getMonthStartOffset,
  getDateRange,
  formatHour,
  formatGpuMemory,
  gpuMemoryHelp,
  gpuToggleText,
  getUtcOffsetHours,
  isPastDate,
  isCancellable,
  buildGpuEquivalentMap,
  totalGpuEquivalents,
  gpuModelSummary,
  sourceLabel,
  getResourceColor,
  isSystemBooking,
  blocksBooking,
  maxAvailable,
  FALLBACK_GPU_RESOURCES,
} from './constants';
import type { Booking } from './constants';

describe('maxAvailable', () => {
  const gpu = { type: 'nvidia-l4/nvidia.com/gpu', count: 3 };
  const row = (id: string, slotIndex: number, date: string, source: string): Booking =>
    ({ id, resource: gpu.type, slotIndex, date, slotType: 'full', source }) as Booking;

  it('is 0 when every unit is in use outside Kueue', () => {
    const bookings = [0, 1, 2].map((i) => row(`e${i}`, i, '2026-12-02', 'external'));
    expect(maxAvailable(bookings, gpu, ['2026-12-02'])).toBe(0);
  });

  it('subtracts reserved and external units on the busiest date, not consumed ones', () => {
    const bookings = [
      row('r0', 0, '2026-12-02', 'reserved'),
      row('c1', 1, '2026-12-02', 'consumed'),
      row('e1', 1, '2026-12-03', 'external'),
      row('e2', 2, '2026-12-03', 'external'),
      row('x', 0, '2026-12-02', 'reserved'), // another resource below
    ];
    bookings[4] = { ...bookings[4], resource: 'other' };
    expect(maxAvailable(bookings, gpu, ['2026-12-02'])).toBe(2);
    expect(maxAvailable(bookings, gpu, ['2026-12-02', '2026-12-03'])).toBe(1);
  });

  it('leaves out the booking being edited, and is 0 for an unknown resource', () => {
    const bookings = [0, 1, 2].map((i) => row(`r${i}`, i, '2026-12-02', 'reserved'));
    expect(maxAvailable(bookings, gpu, ['2026-12-02'], 'r1')).toBe(1);
    expect(maxAvailable(bookings, undefined, ['2026-12-02'])).toBe(0);
  });
});

describe('blocksBooking', () => {
  it('blocks reserved units and units in use outside Kueue, not consumed ones', () => {
    expect(blocksBooking({ source: 'reserved' })).toBe(true);
    expect(blocksBooking({ source: 'external' })).toBe(true);
    expect(blocksBooking({ source: 'consumed' })).toBe(false);
  });
});

describe('isSystemBooking', () => {
  it('returns true only for system bookings', () => {
    expect(isSystemBooking({ id: 'b1', bookingType: 'system' } as never)).toBe(true);
    expect(isSystemBooking({ id: 'b2', bookingType: 'user' } as never)).toBe(false);
    expect(isSystemBooking({ id: 'b3' } as never)).toBe(false);
  });
});

describe('formatDate', () => {
  it('formats date as YYYY-MM-DD', () => {
    expect(formatDate(new Date(2025, 0, 5))).toBe('2025-01-05');
  });

  it('pads single-digit month and day', () => {
    expect(formatDate(new Date(2025, 2, 3))).toBe('2025-03-03');
  });

  it('handles December 31', () => {
    expect(formatDate(new Date(2025, 11, 31))).toBe('2025-12-31');
  });
});

describe('todayStr', () => {
  it('returns a YYYY-MM-DD string', () => {
    expect(todayStr()).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  });
});

describe('isWeekend', () => {
  it('returns true for Saturday', () => {
    // 2025-04-26 is Saturday
    expect(isWeekend('2025-04-26')).toBe(true);
  });

  it('returns true for Sunday', () => {
    // 2025-04-27 is Sunday
    expect(isWeekend('2025-04-27')).toBe(true);
  });

  it('returns false for weekday', () => {
    // 2025-04-24 is Thursday
    expect(isWeekend('2025-04-24')).toBe(false);
  });
});

describe('getMonthDates', () => {
  it('returns 30 dates for April', () => {
    const dates = getMonthDates(2025, 3); // month is 0-indexed
    expect(dates).toHaveLength(30);
    expect(dates[0]).toBe('2025-04-01');
    expect(dates[29]).toBe('2025-04-30');
  });

  it('returns 28 dates for Feb non-leap year', () => {
    const dates = getMonthDates(2025, 1);
    expect(dates).toHaveLength(28);
  });

  it('returns 29 dates for Feb leap year', () => {
    const dates = getMonthDates(2024, 1);
    expect(dates).toHaveLength(29);
  });

  it('returns 31 dates for January', () => {
    const dates = getMonthDates(2025, 0);
    expect(dates).toHaveLength(31);
  });
});

describe('getMonthStartOffset', () => {
  it('returns day-of-week for first of month', () => {
    // April 2025 starts on Tuesday (2)
    expect(getMonthStartOffset(2025, 3)).toBe(2);
  });

  it('returns 0 for month starting on Sunday', () => {
    // June 2025 starts on Sunday
    expect(getMonthStartOffset(2025, 5)).toBe(0);
  });
});

describe('getDateRange', () => {
  it('returns inclusive range between two dates', () => {
    const range = getDateRange('2025-04-01', '2025-04-03');
    expect(range).toEqual(['2025-04-01', '2025-04-02', '2025-04-03']);
  });

  it('handles reversed order', () => {
    const range = getDateRange('2025-04-03', '2025-04-01');
    expect(range).toEqual(['2025-04-01', '2025-04-02', '2025-04-03']);
  });

  it('returns single date when start equals end', () => {
    const range = getDateRange('2025-04-15', '2025-04-15');
    expect(range).toEqual(['2025-04-15']);
  });

  it('spans month boundaries', () => {
    const range = getDateRange('2025-03-30', '2025-04-02');
    expect(range).toEqual(['2025-03-30', '2025-03-31', '2025-04-01', '2025-04-02']);
  });
});

describe('formatHour', () => {
  it('formats 0 as 00:00', () => {
    expect(formatHour(0)).toBe('00:00');
  });

  it('formats 9 as 09:00', () => {
    expect(formatHour(9)).toBe('09:00');
  });

  it('formats 14 as 14:00', () => {
    expect(formatHour(14)).toBe('14:00');
  });

  it('formats 24 as 00:00 +1d', () => {
    expect(formatHour(24)).toBe('00:00 +1d');
  });
});

describe('buildGpuEquivalentMap', () => {
  it('maps resource type to GPU equivalent', () => {
    const map = buildGpuEquivalentMap(FALLBACK_GPU_RESOURCES);
    expect(map['nvidia.com/gpu']).toBe(1.0);
  });

  it('returns empty map for empty input', () => {
    const map = buildGpuEquivalentMap([]);
    expect(Object.keys(map)).toHaveLength(0);
  });
});

describe('gpuModelSummary', () => {
  const gpu = (name: string, type: string, resource?: string) => ({ name, type, resource, count: 1, share: 1, gpuEquivalent: 1 });

  it('names the single model and MIG partitioning', () => {
    expect(gpuModelSummary([gpu('NVIDIA H200 Full GPU', 'nvidia.com/gpu'), gpu('MIG 1g.18gb', 'nvidia.com/mig-1g.18gb')])).toBe(
      'NVIDIA H200 with MIG partitioning',
    );
  });

  it('lists every model on a mixed cluster', () => {
    expect(
      gpuModelSummary([
        gpu('NVIDIA L4 Full GPU', 'nvidia-l4/nvidia.com/gpu', 'nvidia.com/gpu'),
        gpu('NVIDIA L40S Full GPU', 'nvidia-l40s/nvidia.com/gpu', 'nvidia.com/gpu'),
        gpu('Tesla T4 Full GPU', 'tesla-t4/nvidia.com/gpu', 'nvidia.com/gpu'),
      ]),
    ).toBe('NVIDIA L4, NVIDIA L40S, Tesla T4');
  });

  it('is empty without resources', () => {
    expect(gpuModelSummary([])).toBe('');
  });
});

describe('totalGpuEquivalents', () => {
  it('sums count * gpuEquivalent for all resources', () => {
    // 8*1.0 = 8
    expect(totalGpuEquivalents(FALLBACK_GPU_RESOURCES)).toBe(8);
  });

  it('returns 0 for empty input', () => {
    expect(totalGpuEquivalents([])).toBe(0);
  });

  it('calculates for single resource', () => {
    expect(totalGpuEquivalents([{ name: 'X', type: 'x', count: 4, share: 0.1, gpuEquivalent: 0.5 }])).toBe(2);
  });
});

describe('getResourceColor', () => {
  it('returns known color for nvidia.com/gpu', () => {
    expect(getResourceColor('nvidia.com/gpu')).toBe('#2F7FD6');
  });

  it('returns consistent color for unknown resource type', () => {
    const color1 = getResourceColor('custom.io/accelerator');
    const color2 = getResourceColor('custom.io/accelerator');
    expect(color1).toBe(color2);
  });

  it('returns different colors for different unknown types', () => {
    const a = getResourceColor('vendor.io/gpu-a');
    const b = getResourceColor('vendor.io/gpu-b');
    expect(a).not.toBe(b);
  });

  it('returns a valid hex color string', () => {
    const color = getResourceColor('some.new/resource');
    expect(color).toMatch(/^#[0-9A-Fa-f]{6}$/);
  });
});

describe('getUtcOffsetHours', () => {
  it('returns a number for a valid date', () => {
    const offset = getUtcOffsetHours('2025-06-15');
    expect(typeof offset).toBe('number');
  });

  it('returns consistent offset for the same date', () => {
    const a = getUtcOffsetHours('2025-01-15');
    const b = getUtcOffsetHours('2025-01-15');
    expect(a).toBe(b);
  });

  it('offset is within valid range (-12 to +14)', () => {
    const offset = getUtcOffsetHours('2025-06-15');
    expect(offset).toBeGreaterThanOrEqual(-12);
    expect(offset).toBeLessThanOrEqual(14);
  });

  it('is the inverse of getTimezoneOffset', () => {
    const date = new Date(2025, 5, 15);
    const expected = -date.getTimezoneOffset() / 60;
    expect(getUtcOffsetHours('2025-06-15')).toBe(expected);
  });
});

describe('isCancellable', () => {
  const own = { user: 'alice', email: '', source: 'reserved', date: todayStr() };
  it('keeps own bookings and project bookings the user created, from today on', () => {
    expect(isCancellable(own, 'alice')).toBe(true);
    expect(isCancellable({ ...own, user: 'team-a', email: 'alice' }, 'alice')).toBe(true);
  });
  it('leaves out past dates, other users and consumed bookings', () => {
    expect(isCancellable({ ...own, date: '2020-01-01' }, 'alice')).toBe(false);
    expect(isCancellable({ ...own, user: 'bob' }, 'alice')).toBe(false);
    expect(isCancellable({ ...own, source: 'consumed' }, 'alice')).toBe(false);
  });
});

describe('isPastDate', () => {
  it('returns true for a date well in the past', () => {
    expect(isPastDate('2020-01-01')).toBe(true);
  });

  it('returns false for a date well in the future', () => {
    expect(isPastDate('2099-12-31')).toBe(false);
  });

  it('returns false for today', () => {
    expect(isPastDate(todayStr())).toBe(false);
  });
});

describe('sourceLabel', () => {
  it('maps sources to display names and falls back to the raw value', () => {
    expect(sourceLabel('external')).toBe('Outside Kueue');
    expect(sourceLabel('reserved')).toBe('Reserved');
    expect(sourceLabel('consumed')).toBe('Consumed');
    expect(sourceLabel('other')).toBe('other');
  });
});

describe('formatGpuMemory', () => {
  it('formats the memory in GB', () => {
    expect(formatGpuMemory({ memoryGB: 48 })).toBe('48 GB');
  });
  it('is empty when unknown', () => {
    expect(formatGpuMemory({})).toBe('');
    expect(formatGpuMemory({ memoryGB: 0 })).toBe('');
  });
});

describe('gpuMemoryHelp', () => {
  it('tells MIG slices from full GPUs', () => {
    expect(gpuMemoryHelp({ type: 'nvidia-a100/nvidia.com/mig-1g.10gb' })).toBe('Memory of this MIG slice.');
    expect(gpuMemoryHelp({ type: 'nvidia-l40s/nvidia.com/gpu', resource: 'nvidia.com/gpu' })).toBe(
      'GPU memory reported by the NVIDIA driver (usable memory, slightly below the nominal size).',
    );
  });
});

describe('gpuToggleText', () => {
  it('joins name, memory and units', () => {
    expect(gpuToggleText({ name: 'L40S', count: 4, memoryGB: 45 })).toBe('L40S · 45 GB (4 units)');
    expect(gpuToggleText({ name: 'Old', count: 1 })).toBe('Old (1 unit)');
  });
});
