import * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import ResourceSelector from './ResourceSelector';
import { GPUResource } from '../utils/constants';

afterEach(cleanup);

const resources: GPUResource[] = [
  { name: 'L40S Full GPU', type: 'a', count: 4, share: 1, gpuEquivalent: 1, memoryGB: 45 },
  { name: 'Legacy GPU', type: 'b', count: 1, share: 1, gpuEquivalent: 1 },
];

describe('ResourceSelector', () => {
  it('shows name, memory and units as buttons in a labelled group', () => {
    render(<ResourceSelector resources={resources} selectedResources={[]} onSelectionChange={vi.fn()} />);
    expect(screen.getByRole('group', { name: 'Filter bookings by GPU type' })).toBeTruthy();
    expect(screen.getByRole('button', { name: /L40S Full GPU · 45 GB \(4 units\)/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /Legacy GPU \(1 unit\)/ })).toBeTruthy();
  });

  it('announces the state and toggles each resource independently', () => {
    const onChange = vi.fn();
    const { rerender } = render(
      <ResourceSelector resources={resources} selectedResources={['a']} onSelectionChange={onChange} />,
    );
    const a = screen.getByRole('button', { name: /L40S/ });
    const b = screen.getByRole('button', { name: /Legacy/ });
    expect(a.getAttribute('aria-pressed')).toBe('true');
    expect(b.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(b);
    expect(onChange).toHaveBeenLastCalledWith(['a', 'b']);
    fireEvent.click(a);
    expect(onChange).toHaveBeenLastCalledWith([]);

    rerender(<ResourceSelector resources={resources} selectedResources={[]} onSelectionChange={onChange} />);
    expect(screen.getByRole('button', { name: /L40S/ }).getAttribute('aria-pressed')).toBe('false');
  });
});
