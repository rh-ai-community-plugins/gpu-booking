import * as React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import BookingPage from './BookingPage';
import * as api from '../utils/api';
import { todayStr } from '../utils/constants';

vi.mock('../utils/api');
vi.mock('../utils/AuthContext', () => ({ useAuth: () => ({}) }));

const booking = {
  id: 'booking-1',
  user: 'alice',
  email: '',
  resource: 'nvidia.com/gpu',
  slotIndex: 0,
  date: todayStr(),
  slotType: 'full',
  createdAt: '',
  source: 'reserved',
  description: '',
  startHour: 0,
  endHour: 24,
  utcOffset: 0,
};

beforeEach(() => {
  vi.mocked(api.getConfig).mockResolvedValue({
    resources: [{ type: 'nvidia.com/gpu', name: 'GPU', count: 2, gpuEquivalent: 1 } as never],
    bookingWindowDays: 30,
    totalCpu: 0,
    totalMemory: 0,
  });
  vi.mocked(api.getBookings).mockResolvedValue({ bookings: [booking], activeReservations: {}, currentUser: 'alice' });
  vi.mocked(api.getPreemptedWorkloads).mockResolvedValue({ workloads: [] } as never);
  vi.mocked(api.getNamespaces).mockResolvedValue({ namespaces: [{ name: 'user-alice', default: true }] });
});

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

const openEdit = async () => {
  render(<MemoryRouter><BookingPage /></MemoryRouter>);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Save Changes' }));
};

describe('BookingPage', () => {
  it('shows the GPU memory in the type toggle, and nothing when unknown', async () => {
    vi.mocked(api.getConfig).mockResolvedValue({
      resources: [
        { type: 'a', name: 'L40S Full GPU', count: 2, gpuEquivalent: 1, memoryGB: 45 },
        { type: 'b', name: 'Legacy GPU', count: 1, gpuEquivalent: 1 },
      ] as never,
      bookingWindowDays: 30,
      totalCpu: 0,
      totalMemory: 0,
    });
    render(<MemoryRouter><BookingPage /></MemoryRouter>);
    expect(await screen.findByText('L40S Full GPU \u00B7 45 GB (2 units)')).toBeTruthy();
    expect(screen.getByText('Legacy GPU (1 unit)')).toBeTruthy();
  });

  it('edits with one request and keeps the dialog open when it is refused', async () => {
    vi.mocked(api.createBulkBooking).mockRejectedValue(new Error('no_slots_available'));
    await openEdit();
    expect(await screen.findByText(/Your reservation is unchanged/)).toBeTruthy();
    expect(vi.mocked(api.createBulkBooking).mock.calls[0][0].replaceId).toBe('booking-1');
    expect(api.cancelBooking).not.toHaveBeenCalled();
  });

  it('lists what could not be booked', async () => {
    vi.mocked(api.createBulkBooking).mockResolvedValue({ bookings: [booking], errors: ['GPU: only 1 of 2 slots available'] });
    render(<MemoryRouter><BookingPage /></MemoryRouter>);
    fireEvent.click((await screen.findAllByRole('button', { name: 'Reserve' }))[0]);
    const book = await screen.findByRole('button', { name: 'Book 1 resource' });
    await waitFor(() => expect(book.hasAttribute('disabled')).toBe(false));
    fireEvent.click(book);
    expect(await screen.findByText('GPU: only 1 of 2 slots available')).toBeTruthy();
    expect(vi.mocked(api.createBulkBooking).mock.calls[0][0].replaceId).toBeUndefined();
  });

  it('closes without a warning when everything was booked', async () => {
    vi.mocked(api.createBulkBooking).mockResolvedValue({ bookings: [booking], errors: null });
    await openEdit();
    await waitFor(() => expect(screen.queryByText('Edit Reservation')).toBeNull());
    expect(screen.queryByText(/could not be booked/)).toBeNull();
  });

  it('leaves past dates out of Cancel All', async () => {
    vi.mocked(api.getBookings).mockResolvedValue({
      bookings: [booking, { ...booking, id: 'booking-0', date: '2020-01-01' }],
      activeReservations: {},
      currentUser: 'alice',
    });
    vi.mocked(api.bulkCancelBookings).mockResolvedValue({ deleted: ['booking-1'], errors: [] });
    render(<MemoryRouter><BookingPage /></MemoryRouter>);
    fireEvent.click(await screen.findByRole('button', { name: 'My Bookings' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel All (1)' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
    await waitFor(() => expect(api.bulkCancelBookings).toHaveBeenCalledWith(['booking-1']));
  });
});
