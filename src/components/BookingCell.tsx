import * as React from 'react';
import { Button, Label, Tooltip } from '@patternfly/react-core';
import { Td } from '@patternfly/react-table';
import { Booking, EXTERNAL_SOURCE, EXTERNAL_TITLE, CONSUMED_MARKER_HELP, OVERRIDE_HELP, formatHour, isSystemBooking } from '../utils/constants';

interface BookingCellProps {
  booking: Booking | undefined;
  resourceType: string;
  unitIdx: number;
  date: string;
  past: boolean;
  activeReservations: Record<string, string>;
  currentUser: string;
  confirmCancelId: string | null;
  onReserve: (resource: string, slotIndex: number, date: string) => void;
  onCancel: (id: string) => void;
  onEdit: (booking: Booking) => void;
  onConfirmCancel: (id: string | null) => void;
}

// Past cells have no Override button, so the marker itself carries the explanation (focusable).
// Future cells put it in the Override tooltip instead, to keep one tab stop.
const ConsumedMarker: React.FC<{ explain?: boolean }> = ({ explain }) => {
  const marker = (
    <span tabIndex={explain ? 0 : undefined}>
      <span aria-hidden="true">{'\u26A1'}</span> consumed
    </span>
  );
  return explain ? <Tooltip content={CONSUMED_MARKER_HELP}>{marker}</Tooltip> : marker;
};

const BookingCell: React.FC<BookingCellProps> = ({
  booking,
  resourceType,
  unitIdx,
  date,
  past,
  activeReservations,
  currentUser,
  confirmCancelId,
  onReserve,
  onCancel,
  onEdit,
  onConfirmCancel,
}) => {
  if (!booking) {
    if (past) {
      return (
        <Td style={{ textAlign: 'center' }}>
          <span style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>&mdash;</span>
        </Td>
      );
    }
    return (
      <Td style={{ textAlign: 'center' }}>
        <Button
          variant="primary"
          size="sm"
          onClick={() => onReserve(resourceType, unitIdx, date)}
        >
          Reserve
        </Button>
      </Td>
    );
  }

  const confirmButtons = (
    <div style={{ display: 'flex', gap: '4px', marginTop: '4px', justifyContent: 'center' }}>
      <Button variant="danger" size="sm" onClick={() => onCancel(booking.id)}>
        Confirm
      </Button>
      <Button variant="secondary" size="sm" onClick={() => onConfirmCancel(null)}>
        No
      </Button>
    </div>
  );

  const external = booking.source === EXTERNAL_SOURCE;

  const renderActions = () => {
    if (external) {
      return (
        <Tooltip content={`${EXTERNAL_TITLE}${booking.description ? ` Namespace: ${booking.description}` : ''}`}>
          <span tabIndex={0}>
            <Label color="orange" isCompact>
              <span aria-hidden="true">{'\u26D4'}</span> in use outside Kueue
            </Label>
          </span>
        </Tooltip>
      );
    }

    if (past) {
      return (
        <span style={{ fontSize: '10px', color: 'var(--pf-t--global--text--color--subtle)' }}>
          {booking.source === 'consumed' ? <ConsumedMarker explain /> : activeReservations[booking.user] ? `\uD83D\uDC0D ${activeReservations[booking.user]}` : ''}
        </span>
      );
    }

    if (booking.source === 'consumed') {
      return (
        <div>
          <div style={{ fontSize: '11px', color: 'var(--pf-t--global--text--color--brand--default)', fontWeight: 500 }}>
            <ConsumedMarker />
          </div>
          <Tooltip content={`${CONSUMED_MARKER_HELP} ${OVERRIDE_HELP}`}>
            <Button
              variant="warning"
              size="sm"
              onClick={() => onReserve(resourceType, unitIdx, date)}
              style={{ marginTop: '4px' }}
            >
              Override
            </Button>
          </Tooltip>
        </div>
      );
    }

    if (booking.user === currentUser || booking.email === currentUser || activeReservations[booking.user]) {
      return (
        <div>
          {activeReservations[booking.user] && (
            <div style={{ fontSize: '11px', color: 'var(--pf-t--global--text--color--status--success--default)', fontWeight: 500 }}>
              {'\uD83D\uDC0D'} {activeReservations[booking.user]}
            </div>
          )}
          {confirmCancelId === booking.id ? (
            confirmButtons
          ) : booking.user === currentUser ? (
            <div style={{ display: 'flex', gap: '4px', marginTop: '4px', justifyContent: 'center' }}>
              <Button variant="link" size="sm" onClick={() => onEdit(booking)}>
                Edit
              </Button>
              <Button variant="link" size="sm" isDanger onClick={() => onConfirmCancel(booking.id)}>
                Cancel
              </Button>
            </div>
          ) : booking.email === currentUser ? (
            <div style={{ display: 'flex', gap: '4px', marginTop: '4px', justifyContent: 'center' }}>
              <Button variant="link" size="sm" isDanger onClick={() => onConfirmCancel(booking.id)}>
                Cancel
              </Button>
            </div>
          ) : null}
        </div>
      );
    }

    if (confirmCancelId === booking.id) {
      return confirmButtons;
    }

    return null;
  };

  return (
    <Td style={{ textAlign: 'center' }}>
      <div>
        <div style={{ fontSize: '13px', fontWeight: 500 }}>
          {booking.user}
          {isSystemBooking(booking) && (
            <Label color="blue" isCompact style={{ marginLeft: '4px', fontSize: '9px' }}>
              system
            </Label>
          )}
        </div>
        {booking.description && (
          <div title={external ? undefined : booking.description} style={{ fontSize: '10px', color: 'var(--pf-t--global--text--color--subtle)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: '100px', margin: '0 auto' }}>
            {booking.description}
          </div>
        )}
        {(booking.startHour !== 0 || booking.endHour !== 24) && (
          <div style={{ fontSize: '10px', color: 'var(--pf-t--global--text--color--subtle)' }}>
            {formatHour(booking.startHour)}&mdash;{booking.endHour === 24 ? '00:00' : formatHour(booking.endHour)}{' '}
            (UTC{booking.utcOffset >= 0 ? '+' : ''}{booking.utcOffset})
          </div>
        )}
        {renderActions()}
      </div>
    </Td>
  );
};

export default BookingCell;
