import * as React from 'react';
import {
  PageSection,
  Title,
  Button,
  Alert,
  Spinner,
  Bullseye,
  Toolbar,
  ToolbarContent,
  ToolbarItem,
  EmptyState,
  EmptyStateBody,
  ToggleGroup,
  ToggleGroupItem,
} from '@patternfly/react-core';
import { SyncIcon, UserIcon, OutlinedQuestionCircleIcon, MicrochipIcon } from '@patternfly/react-icons';
import { Link } from 'react-router-dom';
import { ROUTES } from '~/app/routes';
import { useAuth } from '../utils/AuthContext';
import {
  createBulkBooking,
  cancelBooking,
  bulkCancelBookings,
} from '../utils/api';
import {
  Booking,
  todayStr,
  gpuModelSummary,
  formatGpuMemory,
  isCancellable,
} from '../utils/constants';
import { useBookings, useConfig, useClock, usePreemptedWorkloads } from '../utils/hooks';
import CalendarGrid from './CalendarGrid';
import GpuUsagePanel from './GpuUsagePanel';
import BookingGrid from './BookingGrid';
import BookingModal from './BookingModal';
import PreemptionBanner from './PreemptionBanner';

const BookingPage: React.FC = () => {
  useAuth();
  const { bookings, activeReservations, currentUser, loading: bookingsLoading, fetchBookings } = useBookings();
  const { gpuResources, bookingWindowDays } = useConfig();
  const { preemptedWorkloads } = usePreemptedWorkloads();
  const utcNow = useClock();

  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  // What the last booking could not get
  const [notBooked, setNotBooked] = React.useState<string[]>([]);
  const [selectedResources, setSelectedResources] = React.useState<string[]>([]);
  const [confirmCancelId, setConfirmCancelId] = React.useState<string | null>(null);
  const [showBookingModal, setShowBookingModal] = React.useState(false);
  const [reserveInit, setReserveInit] = React.useState<{ resource: string; slotIndex: number; date: string } | null>(null);
  const [editBooking, setEditBooking] = React.useState<Booking | null>(null);
  const [contextMenu, setContextMenu] = React.useState<{ x: number; y: number } | null>(null);
  const [showingMyBookings, setShowingMyBookings] = React.useState(false);
  const [confirmCancelAll, setConfirmCancelAll] = React.useState(false);
  const [cancellingAll, setCancellingAll] = React.useState(false);

  const now = new Date();
  const [viewYear, setViewYear] = React.useState(now.getFullYear());
  const [viewMonth, setViewMonth] = React.useState(now.getMonth());
  const [selectedDates, setSelectedDates] = React.useState<string[]>([todayStr()]);

  // Keep the selection on known resource types: the fallback config is
  // replaced by the backend's once it loads, with different type keys.
  React.useEffect(() => {
    if (gpuResources.length === 0) return;
    setSelectedResources((prev) => {
      const kept = prev.filter((t) => gpuResources.some((r) => r.type === t));
      if (kept.length === prev.length && kept.length > 0) return prev;
      return kept.length > 0 ? kept : [gpuResources[0].type];
    });
  }, [gpuResources]);

  // Sync loading state from bookings hook
  React.useEffect(() => {
    if (!bookingsLoading) setLoading(false);
  }, [bookingsLoading]);

  const selectedResourceObjects = gpuResources.filter((r) => selectedResources.includes(r.type));
  const gridDates = React.useMemo(() => [...selectedDates].sort(), [selectedDates]);
  // Selected dates the booking dialog can start from (past days are skipped;
  // YYYY-MM-DD strings sort in date order).
  const bookableDates = gridDates.filter((d) => d >= todayStr());

  // When resource selection changes while "My Bookings" is active, re-filter dates
  React.useEffect(() => {
    if (!showingMyBookings || !currentUser) return;
    const myBookings = bookings.filter(
      (b) => (b.user === currentUser || b.email === currentUser) && b.source === 'reserved' && selectedResources.includes(b.resource),
    );
    const myDates = Array.from(new Set(myBookings.map((b) => b.date))).sort();
    if (myDates.length === 0) {
      setShowingMyBookings(false);
      setSelectedDates([todayStr()]);
      return;
    }
    setSelectedDates(myDates);
  }, [selectedResources, showingMyBookings, currentUser, bookings]);

  React.useEffect(() => {
    if (!contextMenu) return;
    const close = () => setContextMenu(null);
    window.addEventListener('click', close);
    return () => window.removeEventListener('click', close);
  }, [contextMenu]);

  // Navigation limits
  const maxDate = new Date();
  maxDate.setDate(maxDate.getDate() + bookingWindowDays);
  const earliestBooking = bookings.length > 0
    ? bookings.reduce((min, b) => (b.date < min ? b.date : min), bookings[0].date)
    : null;
  const earliestDate = earliestBooking
    ? (() => { const [ey, em] = earliestBooking.split('-').map(Number); return new Date(ey, em - 1, 1); })()
    : now;
  const canGoBack = viewYear > earliestDate.getFullYear() || (viewYear === earliestDate.getFullYear() && viewMonth > earliestDate.getMonth());
  const canGoForward = viewYear < maxDate.getFullYear() || (viewYear === maxDate.getFullYear() && viewMonth < maxDate.getMonth());

  // Reserve (and Override) open the booking dialog prefilled with that day and
  // one unit of that resource, so the project, hours and count can be chosen.
  const handleReserve = (resource: string, slotIndex: number, date: string) => {
    setReserveInit({ resource, slotIndex, date });
    setShowBookingModal(true);
  };

  const closeBookingModal = () => {
    setShowBookingModal(false);
    setEditBooking(null);
    setReserveInit(null);
  };

  // Multi-select toggle; at least one GPU type stays selected.
  const toggleResource = (type: string, selected: boolean) => {
    setSelectedResources((prev) => {
      if (selected) return prev.includes(type) ? prev : [...prev, type];
      const known = prev.filter((t) => gpuResources.some((r) => r.type === t));
      return known.length > 1 ? prev.filter((t) => t !== type) : prev;
    });
  };

  const handleCancel = async (id: string) => {
    setError(null);
    try {
      await cancelBooking(id);
      setConfirmCancelId(null);
      await fetchBookings();
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to cancel');
    }
  };

  const handleBulkBooking = async (
    resources: Record<string, number>,
    startDate: string,
    endDate: string,
    description: string,
    startHour: number,
    endHour: number,
    utcOffset: number,
    targetNamespace?: string,
  ) => {
    setNotBooked([]);
    // Book the clicked unit first (e.g. the consumed slot being overridden).
    const preferredSlots =
      reserveInit && resources[reserveInit.resource] ? { [reserveInit.resource]: reserveInit.slotIndex } : undefined;
    const { errors } = await createBulkBooking({ resources, startDate, endDate, description, startHour, endHour, utcOffset, targetNamespace, preferredSlots, replaceId: editBooking?.id });
    setNotBooked(errors ?? []);
    closeBookingModal();
    await fetchBookings();
  };

  const navigateMonth = (delta: number) => {
    let newMonth = viewMonth + delta;
    let newYear = viewYear;
    if (newMonth > 11) { newMonth = 0; newYear++; }
    else if (newMonth < 0) { newMonth = 11; newYear--; }
    setViewMonth(newMonth);
    setViewYear(newYear);
    setSelectedDates([]);
  };

  const handleShowMyBookings = () => {
    if (!currentUser) return;
    if (showingMyBookings) {
      setShowingMyBookings(false);
      setSelectedResources([gpuResources[0].type]);
      setViewMonth(now.getMonth());
      setViewYear(now.getFullYear());
      setSelectedDates([todayStr()]);
      return;
    }
    const myBookings = bookings.filter((b) => (b.user === currentUser || b.email === currentUser) && b.source === 'reserved');
    const myDates = Array.from(new Set(myBookings.map((b) => b.date))).sort();
    if (myDates.length === 0) return;
    const myResourceTypes = Array.from(new Set(myBookings.map((b) => b.resource)))
      .filter((t) => gpuResources.some((r) => r.type === t));
    if (myResourceTypes.length === 0) return;
    setSelectedResources(myResourceTypes);
    const [fy, fm] = myDates[0].split('-').map(Number);
    setViewYear(fy);
    setViewMonth(fm - 1);
    setSelectedDates(myDates);
    setShowingMyBookings(true);
  };

  const handleCancelAll = async () => {
    if (!currentUser) return;
    const ids = bookings
      .filter((b) => isCancellable(b, currentUser) && selectedResources.includes(b.resource))
      .map((b) => b.id);
    if (ids.length === 0) return;
    setCancellingAll(true);
    setError(null);
    try {
      await bulkCancelBookings(ids);
      setConfirmCancelAll(false);
      await fetchBookings();
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to cancel bookings');
    }
    setCancellingAll(false);
  };

  const cancelAllCount = React.useMemo(() => {
    if (!currentUser) return 0;
    return bookings.filter((b) => isCancellable(b, currentUser) && selectedResources.includes(b.resource)).length;
  }, [bookings, currentUser, selectedResources]);

  const handleContextMenu = (dateStr: string, e: React.MouseEvent) => {
    e.preventDefault();
    if (!selectedDates.includes(dateStr)) {
      setSelectedDates([dateStr]);
    }
    setContextMenu({ x: e.clientX, y: e.clientY });
  };

  if (loading) {
    return (
      <Bullseye>
        <Spinner size="xl" />
      </Bullseye>
    );
  }

  return (
    <>
      <>
        <PageSection style={{ paddingBottom: '24px' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
            <div>
              <Title headingLevel="h1" size="2xl">
                GPU Resource Booking
              </Title>
              <div style={{ color: 'var(--pf-t--global--text--color--subtle)', marginTop: '8px' }}>
                Reserve GPU resources
                {gpuModelSummary(gpuResources) && ` — ${gpuModelSummary(gpuResources)}`}
              </div>
              <div style={{ fontFamily: 'monospace', color: 'var(--pf-t--global--text--color--subtle)', fontSize: '13px', marginTop: '4px' }}>
                {utcNow}
              </div>
            </div>
            <Toolbar>
              <ToolbarContent>
                {currentUser && (
                  <ToolbarItem>
                    <Button
                      variant={showingMyBookings ? 'primary' : 'secondary'}
                      onClick={handleShowMyBookings}
                      icon={<UserIcon />}
                    >
                      My Bookings
                    </Button>
                  </ToolbarItem>
                )}
                {showingMyBookings && cancelAllCount > 0 && (
                  <ToolbarItem>
                    {confirmCancelAll ? (
                      <>
                        <span style={{ marginRight: '8px', fontSize: '14px' }}>
                          Cancel {cancelAllCount} booking{cancelAllCount !== 1 ? 's' : ''}?
                        </span>
                        <Button
                          variant="danger"
                          onClick={handleCancelAll}
                          isDisabled={cancellingAll}
                          isLoading={cancellingAll}
                          size="sm"
                        >
                          Confirm
                        </Button>{' '}
                        <Button
                          variant="secondary"
                          onClick={() => setConfirmCancelAll(false)}
                          size="sm"
                        >
                          No
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="danger"
                        onClick={() => setConfirmCancelAll(true)}
                      >
                        Cancel All ({cancelAllCount})
                      </Button>
                    )}
                  </ToolbarItem>
                )}
                <ToolbarItem>
                  <Button
                    variant="secondary"
                    onClick={() => fetchBookings()}
                    icon={<SyncIcon />}
                  >
                    Refresh
                  </Button>
                </ToolbarItem>
                <ToolbarItem>
                  <Link to={`${ROUTES.HELP}/getting-started`} style={{ textDecoration: 'none' }}>
                    <Button
                      variant="secondary"
                      icon={<OutlinedQuestionCircleIcon />}
                    >
                      Help
                    </Button>
                  </Link>
                </ToolbarItem>
              </ToolbarContent>
            </Toolbar>
          </div>
        </PageSection>

        <PageSection>
          {error && (
            <Alert
              variant="danger"
              title={error}
              isInline
              actionClose={<Button variant="plain" onClick={() => setError(null)}>&times;</Button>}
              style={{ marginBottom: '16px' }}
            />
          )}

          {notBooked.length > 0 && (
            <Alert
              variant="warning"
              title="Some of the GPUs you requested could not be booked"
              isInline
              isLiveRegion
              actionClose={<Button variant="plain" aria-label="Close" onClick={() => setNotBooked([])}>&times;</Button>}
              style={{ marginBottom: '16px' }}
            >
              {notBooked.map((line) => <div key={line}>{line}</div>)}
            </Alert>
          )}

          <GpuUsagePanel
            bookings={bookings}
            resources={gpuResources}
            selectedDate={selectedDates[0] || todayStr()}
          />

          <PreemptionBanner workloads={preemptedWorkloads} />

          <CalendarGrid
            viewYear={viewYear}
            viewMonth={viewMonth}
            selectedDates={selectedDates}
            bookings={bookings}
            bookingWindowDays={bookingWindowDays}
            gpuResources={gpuResources}
            canGoBack={canGoBack}
            canGoForward={canGoForward}
            onNavigateMonth={navigateMonth}
            onSelectDates={(dates) => { setSelectedDates(dates); setShowingMyBookings(false); }}
            onContextMenu={handleContextMenu}
            onGoToToday={() => {
              setViewMonth(now.getMonth());
              setViewYear(now.getFullYear());
              setSelectedDates([todayStr()]);
            }}
          />

          <div style={{ margin: '16px 0', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <div style={{ fontSize: '14px', color: 'var(--pf-t--global--text--color--regular)' }}>
              {selectedDates.length === 0
                ? 'Click a date to view'
                : `${selectedDates.length} date${selectedDates.length > 1 ? 's' : ''} selected`}
              <span style={{ marginLeft: '4px', color: 'var(--pf-t--global--text--color--subtle)' }}>(Ctrl+click to multi-select, Shift+click for range)</span>
            </div>
            <Button
              variant="primary"
              onClick={() => setShowBookingModal(true)}
              isDisabled={bookableDates.length === 0}
            >
              Book GPU
            </Button>
          </div>

          <div style={{ marginBottom: '24px', border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: '8px', overflow: 'hidden' }}>
            <div style={{
              padding: '12px 16px',
              backgroundColor: 'var(--pf-t--global--background--color--secondary--default)',
              display: 'flex',
              flexWrap: 'wrap',
              alignItems: 'center',
              gap: '8px 16px',
            }}>
              <ToggleGroup aria-label="GPU types to show" style={{ flexWrap: 'wrap' }}>
                {gpuResources.map((r) => {
                  const mem = formatGpuMemory(r);
                  return (
                    <ToggleGroupItem
                      key={r.type}
                      icon={<MicrochipIcon />}
                      text={`${r.name}${mem ? ` · ${mem}` : ''} (${r.count} unit${r.count !== 1 ? 's' : ''})`}
                      buttonId={`gpu-type-${r.type.toLowerCase().replace(/[^a-z0-9-]/g, '-')}`}
                      isSelected={selectedResources.includes(r.type)}
                      onChange={(_e, selected) => toggleResource(r.type, selected)}
                    />
                  );
                })}
              </ToggleGroup>
            </div>

            {gridDates.length === 0 ? (
              <EmptyState>
                <EmptyStateBody>
                  Click a date in the calendar above to view bookings.
                </EmptyStateBody>
              </EmptyState>
            ) : (
              selectedResourceObjects.map((resource) => (
                <BookingGrid
                  key={resource.type}
                  resource={resource}
                  showTypeName={selectedResourceObjects.length > 1}
                  dates={gridDates}
                  bookings={bookings}
                  activeReservations={activeReservations}
                  currentUser={currentUser}
                  confirmCancelId={confirmCancelId}
                  onReserve={handleReserve}
                  onCancel={handleCancel}
                  onEdit={(b) => { setEditBooking(b); setShowBookingModal(true); }}
                  onConfirmCancel={setConfirmCancelId}
                />
              ))
            )}
          </div>
        </PageSection>

        {/* Context menu */}
        {contextMenu && (
          <div
            style={{
              position: 'fixed',
              left: contextMenu.x,
              top: contextMenu.y,
              zIndex: 1000,
              backgroundColor: 'var(--pf-t--global--background--color--primary--default)',
              borderRadius: '8px',
              boxShadow: '0 4px 16px rgba(0,0,0,0.3)',
              border: '1px solid var(--pf-t--global--border--color--default)',
              padding: '4px 0',
              minWidth: '160px',
            }}
          >
            <button
              onClick={() => {
                setContextMenu(null);
                setShowBookingModal(true);
              }}
              style={{
                width: '100%',
                textAlign: 'left',
                padding: '8px 16px',
                border: 'none',
                background: 'none',
                color: 'var(--pf-t--global--text--color--regular)',
                cursor: 'pointer',
                fontSize: '14px',
              }}
            >
              Book GPU
            </button>
          </div>
        )}

        {/* Booking modal */}
        {(showBookingModal && (selectedDates.length > 0 || editBooking || reserveInit)) && (
          <BookingModal
            isOpen={showBookingModal}
            startDate={editBooking?.date || reserveInit?.date || bookableDates[0] || todayStr()}
            endDate={editBooking?.date || reserveInit?.date || bookableDates[bookableDates.length - 1] || todayStr()}
            bookings={bookings}
            editBooking={editBooking || undefined}
            initialResources={reserveInit ? { [reserveInit.resource]: 1 } : undefined}
            gpuResources={gpuResources}
            onClose={closeBookingModal}
            onSubmit={handleBulkBooking}
          />
        )}
      </>
    </>
  );
};

export default BookingPage;
