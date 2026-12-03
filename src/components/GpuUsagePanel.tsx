import * as React from 'react';
import { Card, CardBody, Title, Tooltip } from '@patternfly/react-core';
import {
  Booking,
  GPUResource,
  getResourceColor,
  FREE_COLOR,
  CONSUMED_COLOR,
  RESERVED_COLOR,
  EXTERNAL_COLOR,
  EXTERNAL_SOURCE,
  sourceLabel,
  formatGpuMemory,
  gpuMemoryHelp,
  SOURCE_HELP,
} from '../utils/constants';
import './styles.css';

interface GpuUsagePanelProps {
  bookings: Booking[];
  resources: GPUResource[];
  selectedDate?: string;
}

const STATE_COLOR: Record<string, string> = {
  reserved: RESERVED_COLOR,
  [EXTERNAL_SOURCE]: EXTERNAL_COLOR,
  consumed: CONSUMED_COLOR,
};

// Text colour readable on each state's fill (see styles.css).
const STATE_ON_COLOR: Record<string, string> = {
  reserved: 'var(--gpu-on-reserved)',
  [EXTERNAL_SOURCE]: 'var(--gpu-on-external)',
  consumed: 'var(--gpu-on-consumed)',
};

const STATE_LABEL: Record<string, string> = {
  reserved: 'reserved',
  [EXTERNAL_SOURCE]: 'outside Kueue',
  consumed: 'consumed (Kueue)',
};

// The bookings that decide a unit's state: reserved ones, else those outside Kueue, else
// consumed ones (a reservation evicts consumed rows; external ones overlap it only on over-commit).
function unitState(unitBookings: Booking[]): { source: string; top: Booking[] } {
  for (const source of ['reserved', EXTERNAL_SOURCE, 'consumed']) {
    const top = unitBookings.filter((b) => b.source === source);
    if (top.length > 0) return { source, top };
  }
  return { source: '', top: [] };
}

function ownerLine(b: Booking): string {
  return b.source === EXTERNAL_SOURCE && b.description ? `${b.user} (namespace ${b.description})` : b.user;
}

function localDateStr(): string {
  const n = new Date();
  return `${n.getFullYear()}-${String(n.getMonth() + 1).padStart(2, '0')}-${String(n.getDate()).padStart(2, '0')}`;
}

function utcDateStr(): string {
  const n = new Date();
  return `${n.getUTCFullYear()}-${String(n.getUTCMonth() + 1).padStart(2, '0')}-${String(n.getUTCDate()).padStart(2, '0')}`;
}

const GpuUsagePanel: React.FC<GpuUsagePanelProps> = ({ bookings, resources, selectedDate }) => {
  const today = selectedDate || localDateStr();
  const utcToday = utcDateStr();
  const localToday = localDateStr();
  const showAdjacentUtcDate = today === localToday && utcToday !== localToday;
  const displayDates = showAdjacentUtcDate ? [today, utcToday] : [today];

  const usageData = React.useMemo(() => {
    return resources.map((r) => {
      const dayBookings = bookings.filter(
        (b) => b.resource === r.type && displayDates.includes(b.date),
      );
      const bookedUnits = new Set<number>();
      const reservedUnits = new Set<number>();
      const consumedUnits = new Set<number>();
      for (const b of dayBookings) {
        bookedUnits.add(b.slotIndex);
        if (b.source === 'consumed') consumedUnits.add(b.slotIndex);
        else reservedUnits.add(b.slotIndex);
      }
      return {
        resource: r,
        reservedCount: reservedUnits.size,
        consumedCount: consumedUnits.size,
        totalBooked: bookedUnits.size,
        totalSlots: r.count,
      };
    });
  }, [bookings, resources, today, showAdjacentUtcDate]);

  const totalBooked = usageData.reduce((s, u) => s + u.totalBooked, 0);
  const totalSlots = usageData.reduce((s, u) => s + u.totalSlots, 0);

  const formatDisplayDate = (d: string) => {
    const date = new Date(d + 'T00:00:00');
    return date.toLocaleDateString('en-GB', {
      weekday: 'long',
      day: 'numeric',
      month: 'long',
      year: 'numeric',
    });
  };

  return (
    <Card style={{ marginBottom: '16px' }}>
      <CardBody>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: '16px' }}>
          <div>
            <Title headingLevel="h2" size="lg">
              GPU Usage Overview
            </Title>
            <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)', marginTop: '4px' }}>
              {formatDisplayDate(today)}
              {showAdjacentUtcDate && <span> + {formatDisplayDate(utcToday)} (UTC)</span>}
              {' '}&mdash; {totalBooked} of {totalSlots} slots booked
            </div>
          </div>
          <div style={{ display: 'flex', gap: '16px', fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
            {[
              ['consumed', CONSUMED_COLOR, sourceLabel('consumed')],
              [EXTERNAL_SOURCE, EXTERNAL_COLOR, sourceLabel(EXTERNAL_SOURCE)],
              ['reserved', RESERVED_COLOR, sourceLabel('reserved')],
              ['free', FREE_COLOR, 'Free'],
            ].map(([key, color, label]) => (
              <Tooltip key={key} content={SOURCE_HELP[key]}>
                <span tabIndex={0}><span aria-hidden="true" style={{ color }}>&#9679;</span> {label}</span>
              </Tooltip>
            ))}
          </div>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          {usageData.map((usage) => {
            const { resource, totalSlots } = usage;
            const mem = formatGpuMemory(resource);
            return (
              <div key={resource.type}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '4px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                    <span
                      style={{
                        width: '10px',
                        height: '10px',
                        borderRadius: '50%',
                        display: 'inline-block',
                        backgroundColor: getResourceColor(resource.type),
                      }}
                    />
                    <span style={{ fontSize: '14px', fontWeight: 600 }}>{resource.name}</span>
                    <span style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
                      {mem && (
                        <>
                          <Tooltip content={gpuMemoryHelp(resource)}>
                            <span tabIndex={0}><span aria-hidden="true">· </span>{mem}</span>
                          </Tooltip>
                          <span aria-hidden="true"> · </span>
                        </>
                      )}
                      {resource.count} units
                    </span>
                  </div>
                  <span style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
                    {usage.totalBooked} / {totalSlots} booked
                  </span>
                </div>

                <div style={{ display: 'flex', height: '32px', borderRadius: '4px', overflow: 'hidden', backgroundColor: 'var(--pf-t--global--background--color--secondary--default)' }}>
                  {Array.from({ length: totalSlots }, (_, unitIdx) => {
                    const unitBookings = bookings.filter(
                      (b) => b.resource === resource.type && displayDates.includes(b.date) && b.slotIndex === unitIdx,
                    );
                    const { source, top } = unitState(unitBookings);
                    const color = STATE_COLOR[source] ?? FREE_COLOR;
                    const userName = top.length > 0 ? top[0].user : '';

                    return (
                      <Tooltip
                        key={unitIdx}
                        content={
                          <div>
                            Unit {unitIdx + 1}: {STATE_LABEL[source] ?? 'free'}
                            {top.map((b) => (
                              <div key={b.id}>{ownerLine(b)} ({b.date})</div>
                            ))}
                          </div>
                        }
                      >
                        <div
                          className="gpu-usage-bar-segment"
                          style={{
                            width: `${100 / totalSlots}%`,
                            height: '100%',
                            backgroundColor: color,
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            fontSize: '10px',
                            fontWeight: 'bold',
                            color: STATE_ON_COLOR[source],
                            overflow: 'hidden',
                          }}
                        >
                          {userName && <span className="gpu-usage-bar-label">{userName}</span>}
                        </div>
                      </Tooltip>
                    );
                  })}
                </div>

                <div style={{ display: 'flex', gap: '4px', marginTop: '6px' }}>
                  {Array.from({ length: resource.count }, (_, unitIdx) => {
                    const unitBookings = bookings.filter(
                      (b) =>
                        b.resource === resource.type &&
                        displayDates.includes(b.date) &&
                        b.slotIndex === unitIdx,
                    );
                    const { source, top } = unitState(unitBookings);
                    const bgColor = STATE_COLOR[source] ?? FREE_COLOR;

                    return (
                      <Tooltip
                        key={unitIdx}
                        content={
                          <div>
                            Unit {unitIdx + 1}: {STATE_LABEL[source] ?? 'free'}
                            {top.map((b) => (
                              <div key={b.id}>
                                {ownerLine(b)} ({b.date}) {b.source === 'consumed' ? '\u26A1' : ''}
                              </div>
                            ))}
                          </div>
                        }
                      >
                        <div
                          style={{
                            flex: 1,
                            height: '8px',
                            borderRadius: '2px',
                            backgroundColor: bgColor,
                          }}
                        />
                      </Tooltip>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
      </CardBody>
    </Card>
  );
};

export default GpuUsagePanel;
