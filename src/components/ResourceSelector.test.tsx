import * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import ResourceSelector from './ResourceSelector';
import { GPUResource } from '../utils/constants';

afterEach(cleanup);

const resources: GPUResource[] = [
  { name: 'L40S Full GPU', type: 'a', count: 4, share: 1, gpuEquivalent: 1, memoryGB: 45 },
  { name: 'Legacy GPU', type: 'b', count: 2, share: 1, gpuEquivalent: 1 },
];

describe('ResourceSelector GPU memory', () => {
  it('shows the memory when set and nothing when absent', () => {
    render(<ResourceSelector resources={resources} selectedResources={['a']} onSelectionChange={vi.fn()} />);
    expect(screen.getByText('45 GB', { exact: false })).toBeTruthy();
    expect(screen.getByText('Legacy GPU')).toBeTruthy();
    expect(screen.queryAllByText(/ GB$/)).toHaveLength(1);
  });
});
