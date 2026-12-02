import * as React from 'react';
import { Label } from '@patternfly/react-core';
import { MicrochipIcon } from '@patternfly/react-icons';
import {
  Table,
  Thead,
  Tr,
  Th,
  Tbody,
  Td,
} from '@patternfly/react-table';
import {
  Booking,
  GPUResource,
  SLOT_TYPE,
  isPastDate,
  isWeekend,
  todayStr,
} from '../utils/constants';
import BookingCell from './BookingCell';

interface BookingGridProps {
  resource: GPUResource;
  /** Name the GPU type in each availability cell (several types shown at once). */
  showTypeName?: boolean;
  dates: string[];
  bookings: Booking[];
  activeReservations: Record<string, string>;
  currentUser: string;
  confirmCancelId: string | null;
  onReserve: (resource: string, slotIndex: number, date: string) => void;
  onCancel: (id: string) => void;
  onEdit: (booking: Booking) => void;
  onConfirmCancel: (id: string | null) => void;
}

const BookingGrid: React.FC<BookingGridProps> = ({
  resource,
  showTypeName,
  dates,
  bookings,
  activeReservations,
  currentUser,
  confirmCancelId,
  onReserve,
  onCancel,
  onEdit,
  onConfirmCancel,
}) => {
  const getBooking = (unitIdx: number, date: string): Booking | undefined => {
    return bookings.find(
      (b) => b.resource === resource.type && b.slotIndex === unitIdx && b.date === date && b.slotType === SLOT_TYPE,
    );
  };

  return (
    <div style={{ borderTop: '1px solid var(--pf-t--global--border--color--default)' }}>
      <div style={{ overflowX: 'auto' }}>
        <Table aria-label={`${resource.name} booking grid`} variant="compact">
          <Thead>
            <Tr>
              <Th style={{ minWidth: showTypeName ? '260px' : '180px' }}>Date / Slot</Th>
              {Array.from({ length: resource.count }, (_, i) => (
                <Th key={i} style={{ minWidth: '120px', textAlign: 'center' }}>
                  Unit {i + 1}
                </Th>
              ))}
            </Tr>
          </Thead>
          <Tbody>
            {dates.map((date) => {
              const dateObj = new Date(date + 'T00:00:00');
              const today = date === todayStr();
              const weekend = isWeekend(date);
              const past = isPastDate(date);
              const fullDisplay = dateObj.toLocaleDateString('en-GB', {
                weekday: 'long',
                day: 'numeric',
                month: 'long',
              });

              const dateBookingCount = bookings.filter(
                (b) => b.resource === resource.type && b.date === date && b.slotType === SLOT_TYPE,
              ).length;

              const available = Math.max(0, resource.count - dateBookingCount);
              const fullyBooked = available === 0;

              // Tints keep the regular text colour readable in both themes.
              let headerBg = 'var(--pf-t--global--background--color--secondary--default)';
              if (fullyBooked) headerBg = 'color-mix(in srgb, var(--pf-t--global--color--status--danger--default) 12%, var(--pf-t--global--background--color--primary--default))';
              else if (today) headerBg = 'var(--pf-t--global--color--brand--subtle--default)';
              else if (past || weekend) headerBg = 'var(--pf-t--global--background--color--tertiary--default)';

              return (
                <React.Fragment key={date}>
                  <Tr style={{ backgroundColor: headerBg }}>
                    <Td colSpan={resource.count + 1} style={{ padding: '8px 16px' }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
                        <span style={{ color: 'var(--pf-t--global--text--color--regular)', fontWeight: 'bold', fontSize: '14px' }}>
                          {fullDisplay}
                        </span>
                        {today && (
                          <Label color="blue" isCompact>TODAY</Label>
                        )}
                        {fullyBooked && (
                          <Label status="danger" isCompact>FULLY BOOKED</Label>
                        )}
                        {past && (
                          <Label color="grey" isCompact>HISTORY</Label>
                        )}
                        {!past && weekend && (
                          <Label color="grey" isCompact>WEEKEND</Label>
                        )}
                      </div>
                    </Td>
                  </Tr>
                  <Tr style={{ backgroundColor: weekend ? 'var(--pf-t--global--background--color--secondary--default)' : undefined }}>
                    <Td>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '4px', fontSize: '12px', color: 'var(--pf-t--global--text--color--regular)' }}>
                        <MicrochipIcon />
                        {showTypeName && <span style={{ fontWeight: 600 }}>{resource.name}:</span>}
                        <span style={{
                          fontWeight: 600,
                          color: fullyBooked
                            ? 'var(--pf-t--global--text--color--status--danger--default)'
                            : 'var(--pf-t--global--text--color--status--success--default)',
                        }}>
                          {available}
                        </span>
                        <span>/ {resource.count} available</span>
                      </div>
                    </Td>
                    {Array.from({ length: resource.count }, (_, unitIdx) => (
                      <BookingCell
                        key={unitIdx}
                        booking={getBooking(unitIdx, date)}
                        resourceType={resource.type}
                        unitIdx={unitIdx}
                        date={date}
                        past={past}
                        activeReservations={activeReservations}
                        currentUser={currentUser}
                        confirmCancelId={confirmCancelId}
                        onReserve={onReserve}
                        onCancel={onCancel}
                        onEdit={onEdit}
                        onConfirmCancel={onConfirmCancel}
                      />
                    ))}
                  </Tr>
                </React.Fragment>
              );
            })}
          </Tbody>
        </Table>
      </div>
    </div>
  );
};

export default BookingGrid;
