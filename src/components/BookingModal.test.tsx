import * as React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import BookingModal from './BookingModal';
import { getNamespaces } from '../utils/api';

vi.mock('../utils/api', () => ({ getNamespaces: vi.fn() }));

const openDialog = (startDate = '2026-12-02', endDate = '2026-12-02') =>
  render(
    <BookingModal
      isOpen
      startDate={startDate}
      endDate={endDate}
      bookings={[]}
      gpuResources={[]}
      onClose={vi.fn()}
      onSubmit={vi.fn()}
    />,
  );

afterEach(cleanup);

beforeEach(() => {
  vi.mocked(getNamespaces).mockResolvedValue({ namespaces: [] });
});

const dateValue = (label: string) => (screen.getByLabelText(label) as HTMLInputElement).value;

describe('BookingModal date range', () => {
  it('sets the end date to a start date moved past it', () => {
    openDialog('2026-12-02', '2026-12-07');
    fireEvent.change(screen.getByLabelText('Start date'), { target: { value: '2026-12-18' } });
    expect(dateValue('Start date')).toBe('2026-12-18');
    expect(dateValue('End date')).toBe('2026-12-18');
  });

  it('sets the start date to an end date moved before it', () => {
    openDialog('2026-12-18', '2026-12-18');
    fireEvent.change(screen.getByLabelText('End date'), { target: { value: '2026-12-07' } });
    expect(dateValue('Start date')).toBe('2026-12-07');
    expect(dateValue('End date')).toBe('2026-12-07');
  });

  it('leaves a valid range alone', () => {
    openDialog('2026-12-07', '2026-12-18');
    fireEvent.change(screen.getByLabelText('Start date'), { target: { value: '2026-12-02' } });
    fireEvent.change(screen.getByLabelText('End date'), { target: { value: '2026-12-24' } });
    expect(dateValue('Start date')).toBe('2026-12-02');
    expect(dateValue('End date')).toBe('2026-12-24');
  });

  it('does not clamp when a date is cleared', () => {
    openDialog('2026-12-07', '2026-12-18');
    fireEvent.change(screen.getByLabelText('Start date'), { target: { value: '' } });
    expect(dateValue('End date')).toBe('2026-12-18');
  });
});

describe('BookingModal "Book for"', () => {
  it('opens for a user whose namespace exists', async () => {
    vi.mocked(getNamespaces).mockResolvedValue({
      namespaces: [{ name: 'user1', default: true, needsKueueLabel: false }],
    });
    openDialog();
    expect(await screen.findByText('user1 (my namespace)')).toBeTruthy();
  });

  it('asks for a project when the namespace is missing', async () => {
    vi.mocked(getNamespaces).mockResolvedValue({
      namespaces: [{ name: 'team-a', default: false, needsKueueLabel: false }],
      missingNamespace: 'user4',
    });
    openDialog();
    expect(await screen.findByText('Select a project')).toBeTruthy();
    expect(screen.getByText('user4')).toBeTruthy();
  });
});

describe('BookingModal GPU memory', () => {
  it('shows the memory of a resource that has it', async () => {
    vi.mocked(getNamespaces).mockResolvedValue({
      namespaces: [{ name: 'user1', default: true, needsKueueLabel: false }],
    });
    render(
      <BookingModal
        isOpen
        startDate="2026-12-02"
        endDate="2026-12-02"
        bookings={[]}
        gpuResources={[
          { name: 'L40S Full GPU', type: 'a', count: 4, share: 1, gpuEquivalent: 1, memoryGB: 45 },
          { name: 'Legacy GPU', type: 'b', count: 2, share: 1, gpuEquivalent: 1 },
        ]}
        onClose={vi.fn()}
        onSubmit={vi.fn()}
      />,
    );
    expect(await screen.findByText(/45 GB/)).toBeTruthy();
    expect(screen.getAllByText(/ GB/)).toHaveLength(1);
  });
});
