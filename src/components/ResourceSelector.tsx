import * as React from 'react';
import { ToggleGroup, ToggleGroupItem } from '@patternfly/react-core';
import { MicrochipIcon } from '@patternfly/react-icons';
import { GPUResource, gpuToggleText } from '../utils/constants';

interface ResourceSelectorProps {
  resources: GPUResource[];
  /** Selected resource types; empty means all resources. */
  selectedResources: string[];
  onSelectionChange: (selected: string[]) => void;
}

const ResourceSelector: React.FC<ResourceSelectorProps> = ({
  resources,
  selectedResources,
  onSelectionChange,
}) => (
  <ToggleGroup aria-label="Filter bookings by GPU type" style={{ flexWrap: 'wrap' }}>
    {resources.map((r) => (
      <ToggleGroupItem
        key={r.type}
        icon={<MicrochipIcon />}
        text={gpuToggleText(r)}
        isSelected={selectedResources.includes(r.type)}
        onChange={(_e, selected) =>
          onSelectionChange(
            selected ? [...selectedResources, r.type] : selectedResources.filter((t) => t !== r.type),
          )
        }
      />
    ))}
  </ToggleGroup>
);

export default ResourceSelector;
