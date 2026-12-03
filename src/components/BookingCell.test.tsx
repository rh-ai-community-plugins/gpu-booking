import * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Table, Tbody, Tr } from '@patternfly/react-table';
import BookingCell from './BookingCell';
import { Booking, OVERRIDE_HELP } from '../utils/constants';

const consumed: Booking = {
  id: 'c1', user: 'alice', email: '', resource: 'nvidia.com/gpu', slotIndex: 0, date: '2099-01-01',
  slotType: 'full', createdAt: '', source: 'consumed', description: 'my-ns', startHour: 0, endHour: 24, utcOffset: 0,
};

afterEach(cleanup);

describe('BookingCell consumed booking', () => {
  it('explains the Override button on focus, without a native title on the cell', async () => {
    const { container } = render(
      <Table aria-label="t"><Tbody><Tr>
        <BookingCell
          booking={consumed} resourceType="nvidia.com/gpu" unitIdx={0} date="2099-01-01" past={false}
          activeReservations={{}} currentUser="bob" confirmCancelId={null}
          onReserve={vi.fn()} onCancel={vi.fn()} onEdit={vi.fn()} onConfirmCancel={vi.fn()}
        />
      </Tr></Tbody></Table>,
    );
    fireEvent.focus(screen.getByRole('button', { name: 'Override' }));
    expect(await screen.findByText(OVERRIDE_HELP)).toBeTruthy();
    expect(screen.getByText(/consumed/)).toBeTruthy();
    // The wrapper must not carry a title: it would show a second tooltip over the PatternFly one.
    expect(container.querySelector('td > div[title]')).toBeNull();
    expect(screen.getByText('my-ns').getAttribute('title')).toBe('my-ns');
  });
});
