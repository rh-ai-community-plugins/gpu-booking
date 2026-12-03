import * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import AdminPage from './AdminPage';
import * as api from '../utils/api';

vi.mock('../utils/api');
vi.mock('../utils/AuthContext', () => ({ useAuth: () => ({ isAdmin: true, loading: false }) }));

const row = (id: string, source: string) => ({
  id, user: 'alice', email: '', resource: 'nvidia.com/gpu', slotIndex: 0, date: '2026-01-01',
  slotType: 'full', createdAt: '', source, description: '', startHour: 0, endHour: 24, utcOffset: 0,
});

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

describe('AdminPage source column', () => {
  it('shows display names, not the raw API value', async () => {
    vi.mocked(api.adminGetBookings).mockResolvedValue({
      bookings: [row('a', 'external'), row('b', 'reserved')],
      total: 2, limit: 100, offset: 0, totalSlots: 2, reservationSyncEnabled: false,
      privacy: { hideNamespaces: false, hideUsers: false, hideDescriptions: false },
      config: { resources: [{ type: 'nvidia.com/gpu', name: 'GPU', count: 2, gpuEquivalent: 1 }], bookingWindowDays: 30 },
    } as never);
    render(<AdminPage />);
    await screen.findByText('Reserved', { selector: '.pf-v6-c-label__text' });
    expect(screen.getByText('Outside Kueue', { selector: '.pf-v6-c-label__text' })).toBeTruthy();
    expect(screen.queryByText('external')).toBeNull();
  });

  it('has a help button on the Source header that lists the three sources', async () => {
    vi.mocked(api.adminGetBookings).mockResolvedValue({
      bookings: [row('a', 'reserved')],
      total: 1, limit: 100, offset: 0, totalSlots: 1, reservationSyncEnabled: false,
      privacy: { hideNamespaces: false, hideUsers: false, hideDescriptions: false },
      config: { resources: [{ type: 'nvidia.com/gpu', name: 'GPU', count: 2, gpuEquivalent: 1 }], bookingWindowDays: 30 },
    } as never);
    render(<AdminPage />);
    fireEvent.click(await screen.findByRole('button', { name: 'About the booking sources' }));
    expect(await screen.findByText(/In use by a pod Kueue does not manage/)).toBeTruthy();
  });
});

describe('AdminPage resource toggles', () => {
  it('load unpressed and pressing one asks the API for that resource', async () => {
    vi.mocked(api.adminGetBookings).mockResolvedValue({
      bookings: [row('a', 'reserved')],
      total: 1, limit: 100, offset: 0, totalSlots: 1, reservationSyncEnabled: false,
      privacy: { hideNamespaces: false, hideUsers: false, hideDescriptions: false },
      config: {
        resources: [
          { type: 'a', name: 'GPU A', count: 2, gpuEquivalent: 1 },
          { type: 'b', name: 'GPU B', count: 2, gpuEquivalent: 1 },
        ],
        bookingWindowDays: 30,
      },
    } as never);
    render(<AdminPage />);
    const a = await screen.findByRole('button', { name: /GPU A/ });
    expect(a.getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByRole('button', { name: /GPU B/ }).getAttribute('aria-pressed')).toBe('false');
    expect(vi.mocked(api.adminGetBookings).mock.calls[0][0]?.resource).toBeUndefined();

    fireEvent.click(a);
    await waitFor(() => {
      const calls = vi.mocked(api.adminGetBookings).mock.calls;
      expect(calls[calls.length - 1][0]?.resource).toBe('a');
    });
    expect(screen.getByRole('button', { name: /GPU A/ }).getAttribute('aria-pressed')).toBe('true');
  });
});
