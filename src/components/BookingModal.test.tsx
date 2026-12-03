import * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import BookingModal from './BookingModal';
import { getNamespaces } from '../utils/api';

vi.mock('../utils/api', () => ({ getNamespaces: vi.fn() }));

const openDialog = () =>
  render(
    <BookingModal
      isOpen
      startDate="2026-12-02"
      endDate="2026-12-02"
      bookings={[]}
      gpuResources={[]}
      onClose={vi.fn()}
      onSubmit={vi.fn()}
    />,
  );

afterEach(cleanup);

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
