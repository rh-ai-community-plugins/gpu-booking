import * as React from 'react';
import { Gallery, GalleryItem, Card, CardBody, Tooltip } from '@patternfly/react-core';
import { MicrochipIcon } from '@patternfly/react-icons';
import { GPUResource, formatGpuMemory, gpuMemoryHelp } from '../utils/constants';

interface ResourceSelectorProps {
  resources: GPUResource[];
  selectedResources: string[];
  onSelectionChange: (selected: string[]) => void;
}

const ResourceSelector: React.FC<ResourceSelectorProps> = ({
  resources,
  selectedResources,
  onSelectionChange,
}) => {
  const handleClick = (type: string, e: React.MouseEvent) => {
    if (e.ctrlKey || e.metaKey) {
      if (selectedResources.includes(type)) {
        if (selectedResources.length > 1) {
          onSelectionChange(selectedResources.filter((t) => t !== type));
        }
      } else {
        onSelectionChange([...selectedResources, type]);
      }
    } else {
      onSelectionChange([type]);
    }
  };

  return (
    <Gallery hasGutter minWidths={{ default: '200px' }}>
      {resources.map((r) => {
        const isSelected = selectedResources.includes(r.type);
        const mem = formatGpuMemory(r);
        return (
          <GalleryItem key={r.type}>
            <Card
              isClickable
              style={{
                cursor: 'pointer',
                borderColor: isSelected ? 'var(--pf-t--global--color--brand--default)' : undefined,
                boxShadow: isSelected ? '0 0 0 2px color-mix(in srgb, var(--pf-t--global--color--brand--default) 30%, transparent)' : undefined,
                background: isSelected ? 'var(--pf-t--global--color--brand--subtle--default)' : undefined,
              }}
              onClick={(e) => handleClick(r.type, e as unknown as React.MouseEvent)}
            >
              <CardBody>
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '4px' }}>
                  <MicrochipIcon />
                  <span style={{ fontWeight: 600, fontSize: '14px' }}>{r.name}</span>
                  {mem && (
                    <Tooltip content={gpuMemoryHelp(r)}>
                      <span tabIndex={0} style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}><span aria-hidden="true">· </span>{mem}</span>
                    </Tooltip>
                  )}
                </div>
                <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
                  {r.count} units available per slot
                </div>
              </CardBody>
            </Card>
          </GalleryItem>
        );
      })}
    </Gallery>
  );
};

export default ResourceSelector;
