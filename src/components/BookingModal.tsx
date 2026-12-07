import * as React from 'react';
import {
  Modal,
  ModalVariant,
  ModalHeader,
  ModalBody,
  ModalFooter,
  Button,
  Form,
  FormGroup,
  TextArea,
  Alert,
  NumberInput,
  FormSelect,
  FormSelectOption,
  FormHelperText,
  HelperText,
  HelperTextItem,
  Split,
  SplitItem,
  Tooltip,
} from '@patternfly/react-core';
import { BookableNamespace, getNamespaces } from '../utils/api';
import {
  Booking,
  GPUResource,
  HOUR_OPTIONS,
  formatHour,
  getDateRange,
  maxAvailable,
  getUtcOffsetHours,
  formatGpuMemory,
  gpuMemoryHelp,
} from '../utils/constants';

interface BookingModalProps {
  isOpen: boolean;
  startDate: string;
  endDate: string;
  bookings: Booking[];
  editBooking?: Booking;
  // Resources preselected when the dialog opens from a Reserve button
  initialResources?: Record<string, number>;
  gpuResources: GPUResource[];
  onClose: () => void;
  onSubmit: (
    resources: Record<string, number>,
    startDate: string,
    endDate: string,
    description: string,
    startHour: number,
    endHour: number,
    utcOffset: number,
    targetNamespace?: string,
  ) => Promise<void>;
}

const BookingModal: React.FC<BookingModalProps> = ({
  isOpen,
  startDate,
  endDate,
  bookings,
  editBooking,
  initialResources,
  gpuResources,
  onClose,
  onSubmit,
}) => {
  const [resources, setResources] = React.useState<Record<string, number>>(
    editBooking ? { [editBooking.resource]: 1 } : initialResources ?? {},
  );
  const [start, setStart] = React.useState(editBooking?.date || startDate);
  const [end, setEnd] = React.useState(editBooking?.date || endDate);
  const [startHourLocal, setStartHourLocal] = React.useState(
    editBooking ? editBooking.startHour : 0,
  );
  const [endHourLocal, setEndHourLocal] = React.useState(
    editBooking ? editBooking.endHour : 24,
  );
  const [description, setDescription] = React.useState(editBooking?.description || '');
  const [namespaces, setNamespaces] = React.useState<BookableNamespace[]>([]);
  const [nsStatus, setNsStatus] = React.useState<'loading' | 'loaded' | 'error'>('loading');
  const [nsTruncated, setNsTruncated] = React.useState(false);
  const [missingNamespace, setMissingNamespace] = React.useState('');
  const [targetNamespace, setTargetNamespace] = React.useState('');
  const [submitting, setSubmitting] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (!isOpen || editBooking) return;
    let cancelled = false;
    setNsStatus('loading');
    getNamespaces()
      .then(({ namespaces: list, truncated, missingNamespace: missing }) => {
        if (cancelled) return;
        setNamespaces(list);
        setNsTruncated(!!truncated);
        setMissingNamespace(missing ?? '');
        setTargetNamespace(list.find((n) => n.default)?.name ?? '');
        setNsStatus('loaded');
      })
      .catch(() => {
        // Without the list the booking goes to the user's own namespace.
        if (cancelled) return;
        setNamespaces([]);
        setMissingNamespace('');
        setTargetNamespace('');
        setNsStatus('error');
      });
    return () => {
      cancelled = true;
    };
  }, [isOpen, editBooking]);

  const defaultNamespace = namespaces.find((n) => n.default)?.name;
  const selectedNamespace = namespaces.find((n) => n.name === targetNamespace);
  // Only a namespace other than the user's own is sent (system booking).
  const selectedTarget =
    targetNamespace && targetNamespace !== defaultNamespace ? targetNamespace : undefined;

  // No namespace of their own: the user has to pick a project first.
  const needsProject = !editBooking && !!missingNamespace && !targetNamespace;

  const utcOffset = getUtcOffsetHours(start);

  const dates = getDateRange(start, end);
  const getMaxAvailable = (resourceType: string): number =>
    maxAvailable(bookings, gpuResources.find((r) => r.type === resourceType), dates, editBooking?.id);

  // The requested counts, capped at what is available (a clicked unit or a changed date range
  // can leave more than that in the state).
  const requested: Record<string, number> = {};
  for (const [type, count] of Object.entries(resources)) {
    const n = Math.min(count, getMaxAvailable(type));
    if (n > 0) requested[type] = n;
  }

  const setCount = (type: string, value: number) => {
    const next = Math.max(0, Math.min(getMaxAvailable(type), value));
    setResources((prev) => {
      if (next === 0) {
        const { [type]: _, ...rest } = prev;
        return rest;
      }
      return { ...prev, [type]: next };
    });
  };

  const totalResources = Object.values(requested).reduce((s, c) => s + c, 0);
  const isFullDay = startHourLocal === 0 && endHourLocal === 24;
  const startHourUtc = ((startHourLocal - utcOffset) % 24 + 24) % 24;
  const endHourUtc = endHourLocal === 24 ? 24 : ((endHourLocal - utcOffset) % 24 + 24) % 24;

  const gpuEquivMap: Record<string, number> = {};
  for (const r of gpuResources) gpuEquivMap[r.type] = r.gpuEquivalent;

  const gpuEquivTotal = Object.entries(requested).reduce(
    (sum, [type, count]) => sum + count * (gpuEquivMap[type] || 0),
    0,
  );

  // Keep the range valid in one day: an inverted range becomes that single day.
  const handleStartChange = (value: string) => {
    setStart(value);
    if (value && end && value > end) setEnd(value);
  };

  const handleEndChange = (value: string) => {
    setEnd(value);
    if (value && start && value < start) setStart(value);
  };

  const handleSubmit = async () => {
    if (totalResources === 0 || needsProject) return;
    setSubmitting(true);
    setError(null);
    try {
      await onSubmit(
        requested,
        start,
        end,
        description,
        startHourLocal,
        endHourLocal,
        utcOffset,
        selectedTarget,
      );
    } catch (e) {
      const message = e instanceof Error ? e.message : 'Failed to create bookings';
      setError(
        message === 'user_namespace_missing'
          ? 'Your namespace does not exist and cannot be created for you. Ask an administrator to create it.'
          : editBooking && message === 'no_slots_available'
            ? 'Not enough free units for these changes. Your reservation is unchanged.'
            : message,
      );
      setSubmitting(false);
    }
  };

  return (
    <Modal
      variant={ModalVariant.medium}
      isOpen={isOpen}
      onClose={onClose}
    >
      <ModalHeader title={editBooking ? 'Edit Reservation' : 'Book GPU Resources'} />
      <ModalBody>
        <Form>
          <FormGroup label="Date Range" fieldId="date-range">
            <Split hasGutter>
              <SplitItem isFilled>
                <input
                  type="date"
                  value={start}
                  aria-label="Start date"
                  onChange={(e) => handleStartChange(e.target.value)}
                  style={{ width: '100%', padding: '6px 12px', border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: '4px' }}
                />
              </SplitItem>
              <SplitItem style={{ display: 'flex', alignItems: 'center' }}>to</SplitItem>
              <SplitItem isFilled>
                <input
                  type="date"
                  value={end}
                  aria-label="End date"
                  onChange={(e) => handleEndChange(e.target.value)}
                  style={{ width: '100%', padding: '6px 12px', border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: '4px' }}
                />
              </SplitItem>
            </Split>
          </FormGroup>

          <FormGroup
            label={`Hours (local time, UTC${utcOffset >= 0 ? '+' : ''}${utcOffset})`}
            fieldId="hours"
          >
            <Split hasGutter>
              <SplitItem isFilled>
                <FormSelect
                  value={startHourLocal}
                  onChange={(_e, val) => setStartHourLocal(Number(val))}
                  aria-label="Start hour"
                >
                  {HOUR_OPTIONS.filter((h) => h < 24).map((h) => (
                    <FormSelectOption key={h} value={h} label={formatHour(h)} />
                  ))}
                </FormSelect>
              </SplitItem>
              <SplitItem style={{ display: 'flex', alignItems: 'center' }}>to</SplitItem>
              <SplitItem isFilled>
                <FormSelect
                  value={endHourLocal}
                  onChange={(_e, val) => setEndHourLocal(Number(val))}
                  aria-label="End hour"
                >
                  {HOUR_OPTIONS.filter((h) => h > startHourLocal).map((h) => (
                    <FormSelectOption key={h} value={h} label={formatHour(h)} />
                  ))}
                </FormSelect>
              </SplitItem>
            </Split>
            {!isFullDay && (
              <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)', marginTop: '4px' }}>
                UTC: {formatHour(startHourUtc)} &mdash; {endHourUtc === 24 ? '00:00 +1d' : formatHour(endHourUtc)}
              </div>
            )}
          </FormGroup>

          {!editBooking && (
            <FormGroup label="Book for" fieldId="book-for">
              {nsStatus === 'loading' && (
                <FormSelect id="book-for" value="" isDisabled aria-label="Book for" style={{ maxWidth: '320px' }}>
                  <FormSelectOption value="" label="Loading your projects…" />
                </FormSelect>
              )}
              {nsStatus === 'loaded' && (
                <FormSelect
                  id="book-for"
                  value={targetNamespace}
                  onChange={(_e, val) => setTargetNamespace(val)}
                  isDisabled={namespaces.length < (missingNamespace ? 1 : 2)}
                  aria-describedby={
                    [
                      missingNamespace && 'book-for-missing-namespace',
                      selectedNamespace?.needsKueueLabel && 'book-for-kueue-warning',
                    ]
                      .filter(Boolean)
                      .join(' ') || undefined
                  }
                  aria-label="Book for"
                  style={{ maxWidth: '320px' }}
                >
                  {/* not `missingNamespace &&`: FormSelect crashes on an empty string child */}
                  {!!missingNamespace && (
                    <FormSelectOption
                      value=""
                      label={namespaces.length > 0 ? 'Select a project' : 'No project available'}
                      isPlaceholder
                      isDisabled
                    />
                  )}
                  {namespaces.map((n) => (
                    <FormSelectOption
                      key={n.name}
                      value={n.name}
                      label={n.default ? `${n.name} (my namespace)` : n.name}
                    />
                  ))}
                </FormSelect>
              )}
              {nsStatus === 'loaded' && missingNamespace && (
                <FormHelperText>
                  <HelperText isLiveRegion>
                    <HelperTextItem variant="warning" id="book-for-missing-namespace">
                      Your namespace <strong>{missingNamespace}</strong> does not exist and cannot be created for you.{' '}
                      {namespaces.length > 0
                        ? 'Select a project you administer, or ask an administrator to create your namespace.'
                        : 'Ask an administrator to create it, or to make you an administrator of a project.'}
                    </HelperTextItem>
                  </HelperText>
                </FormHelperText>
              )}
              {nsStatus === 'loaded' && selectedNamespace?.needsKueueLabel && (
                <FormHelperText>
                  <HelperText isLiveRegion>
                    <HelperTextItem variant="warning" id="book-for-kueue-warning">
                      <strong>{selectedNamespace.name}</strong> is not managed by Kueue yet. When this reservation
                      starts, the plugin adds it to Kueue: pods created in it afterwards wait in a Kueue queue and
                      can be preempted when they run beyond a reservation. Pods already running are not affected.
                    </HelperTextItem>
                  </HelperText>
                </FormHelperText>
              )}
              {nsStatus === 'error' && (
                <FormHelperText>
                  <HelperText>
                    <HelperTextItem variant="warning">
                      Could not load your projects. This booking goes to your own namespace.
                    </HelperTextItem>
                  </HelperText>
                </FormHelperText>
              )}
              {nsStatus === 'loaded' && nsTruncated && (
                <FormHelperText>
                  <HelperText>
                    <HelperTextItem variant="indeterminate">
                      You can see too many projects to check them all: some projects you administer may be missing.
                    </HelperTextItem>
                  </HelperText>
                </FormHelperText>
              )}
            </FormGroup>
          )}

          <FormGroup label="Resources" fieldId="resources">
            {gpuResources.map((r) => {
              const count = requested[r.type] || 0;
              const maxAvail = getMaxAvailable(r.type);
              const equiv = r.gpuEquivalent;
              const mem = formatGpuMemory(r);

              return (
                <div
                  key={r.type}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    padding: '12px',
                    marginBottom: '8px',
                    borderRadius: '8px',
                    border: `1px solid ${count > 0 ? 'var(--pf-t--global--color--brand--default)' : 'var(--pf-t--global--border--color--default)'}`,
                    backgroundColor: count > 0 ? 'var(--pf-t--global--background--color--primary--default)' : undefined,
                  }}
                >
                  <div>
                    <div style={{ fontSize: '14px', fontWeight: 500 }}>
                      {r.name}
                      {mem && (
                        <Tooltip content={gpuMemoryHelp(r)}>
                          <span tabIndex={0} style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>{' '}<span aria-hidden="true">· </span>{mem}</span>
                        </Tooltip>
                      )}
                    </div>
                    <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
                      {maxAvail} of {r.count} available
                      {equiv < 1 && ` \u00B7 ${equiv} GPU equiv each`}
                    </div>
                  </div>
                  <NumberInput
                    value={count}
                    min={0}
                    max={maxAvail}
                    onMinus={() => setCount(r.type, count - 1)}
                    onPlus={() => setCount(r.type, count + 1)}
                    onChange={(e) => {
                      const val = Number((e.target as HTMLInputElement).value);
                      if (!isNaN(val)) setCount(r.type, val);
                    }}
                    plusBtnProps={{ isDisabled: count >= maxAvail }}
                    minusBtnAriaLabel="Decrease"
                    plusBtnAriaLabel="Increase"
                    inputAriaLabel={`${r.name} count`}
                    widthChars={2}
                  />
                </div>
              );
            })}
            {gpuEquivTotal > 0 && (
              <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)', textAlign: 'right', marginTop: '4px' }}>
                Total: {gpuEquivTotal % 1 === 0 ? gpuEquivTotal : gpuEquivTotal.toFixed(2)} GPU equivalents
              </div>
            )}
          </FormGroup>

          <FormGroup label={`Description (${160 - description.length} chars remaining)`} fieldId="description">
            <TextArea
              id="description"
              value={description}
              onChange={(_e, val) => setDescription(val.slice(0, 160))}
              maxLength={160}
              rows={2}
              placeholder="What will you use these GPUs for?"
            />
          </FormGroup>

          {error && (
            <Alert variant="danger" title="Error" isInline>
              {error}
            </Alert>
          )}
        </Form>
      </ModalBody>
      <ModalFooter>
        <Button
          variant="primary"
          onClick={handleSubmit}
          isDisabled={submitting || totalResources === 0 || needsProject || (!editBooking && nsStatus === 'loading')}
          isLoading={submitting}
        >
          {editBooking
            ? 'Save Changes'
            : selectedTarget
              ? `Book ${totalResources} resource${totalResources !== 1 ? 's' : ''} for ${selectedTarget}`
              : `Book ${totalResources} resource${totalResources !== 1 ? 's' : ''}`}
        </Button>
        <Button variant="link" onClick={onClose}>
          Cancel
        </Button>
      </ModalFooter>
    </Modal>
  );
};

export default BookingModal;
