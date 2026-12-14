import React, {useEffect, useRef} from 'react';

import classNames from 'classnames';
import {observer} from 'mobx-react-lite';

import {IconField} from 'primereact/iconfield';
import {InputIcon} from 'primereact/inputicon';
import {InputText} from 'primereact/inputtext';

import TopologyIcon from '@sb/components/common/topology-icon/topology-icon';
import {useCollectionStore, useLabStore} from '@sb/lib/stores/root-store';
import {If} from '@sb/types/control';
import {TopologyType} from '@sb/types/domain/topology';

import './lab-explorer.sass';

export interface LabExplorerTopology {
  id: string;
  name: string;
  type: TopologyType;
  collectionId: string;
}

interface LabExplorerProps {
  collectionFilter: string | null;
  setCollectionFilter: (filter: string | null) => void;

  topologyFilter: string | null;
  setTopologyFilter: (filter: string | null) => void;

  // The topologies that have labs
  topologies: LabExplorerTopology[];

  // By collection ID and by topology ID
  labCounts: Record<string, number>;
  labStateCounts: Record<string, Record<string, number>>;

  // Whether typing anywhere on the page goes into the search, e.g. while no lab is open
  typeToSearch: boolean;
}

const LabExplorer = (props: LabExplorerProps) => {
  const typingTimeoutRef = useRef<number | undefined>(undefined);
  const searchQueryFieldRef = useRef<HTMLInputElement>(null);

  const labStore = useLabStore();
  const collectionStore = useCollectionStore();

  useEffect(() => {
    if (searchQueryFieldRef.current && labStore.searchQuery === '') {
      searchQueryFieldRef.current.value = '';
    }
  }, [labStore.searchQuery]);

  useEffect(() => {
    if (!props.typeToSearch) return;

    function onKeyDown(event: KeyboardEvent) {
      const input = searchQueryFieldRef.current;
      if (!input || document.activeElement === input) return;

      // Only characters, no shortcuts, and no space, which presses the focused button
      if (
        event.key.length !== 1 ||
        event.key === ' ' ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey
      ) {
        return;
      }

      // Typing in other fields, dialogs and panels stays there
      const target = event.target as HTMLElement | null;
      if (
        target?.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        return;
      }
      if (document.querySelector('.p-dialog-mask, .p-overlaypanel')) return;

      // The character goes into the field that has the focus once the key is handled
      input.focus();
    }

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [props.typeToSearch]);

  function handleSearchChange(value: string) {
    if (typingTimeoutRef.current) {
      clearTimeout(typingTimeoutRef.current);
    }

    typingTimeoutRef.current = window.setTimeout(() => {
      labStore.setSearchQuery(value);
    }, 100);
  }

  function onItemKeyDown(event: React.KeyboardEvent, onSelect: () => void) {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      onSelect();
    }
  }

  // A second click on the selected topology shows all labs again
  function toggleTopologyFilter(topologyId: string) {
    props.setTopologyFilter(
      props.topologyFilter === topologyId ? null : topologyId,
    );
  }

  // The dots only show the states by color, e.g. "2 running, 1 failed"
  function stateCountsLabel(id: string) {
    const counts = Object.entries(props.labStateCounts[id] ?? {});
    if (counts.length === 0) return undefined;

    return counts.map(([state, count]) => `${count} ${state}`).join(', ');
  }

  function itemCount(id: string) {
    return (
      <div className="sb-lab-explorer-item-count">
        <div
          className="sb-lab-explorer-item-dots"
          role={stateCountsLabel(id) ? 'img' : undefined}
          aria-label={stateCountsLabel(id)}
        >
          {Object.keys(props.labStateCounts[id] ?? {}).map((state, i) => (
            <span key={i} className={`sb-lab-explorer-item-dot ${state}`} />
          ))}
        </div>
        <span className="sb-lab-explorer-item-count">
          {props.labCounts[id] ?? 0}
        </span>
      </div>
    );
  }

  const showsAllLabs =
    props.collectionFilter === null && props.topologyFilter === null;

  return (
    <>
      <IconField iconPosition="left">
        <InputIcon className="pi pi-search" />
        <InputText
          ref={searchQueryFieldRef}
          className="width-100"
          placeholder="Search labs"
          aria-label="Search labs"
          onChange={e => handleSearchChange(e.target.value)}
        />
      </IconField>
      <a
        className={classNames('sb-lab-explorer-item', {
          selected: showsAllLabs,
        })}
        role="button"
        tabIndex={0}
        aria-pressed={showsAllLabs}
        onClick={() => props.setCollectionFilter(null)}
        onKeyDown={e => onItemKeyDown(e, () => props.setCollectionFilter(null))}
      >
        <span className="material-symbols-outlined" aria-hidden="true">
          stacks
        </span>
        <span className="sb-lab-explorer-item-label">All labs</span>
        <span className="sb-lab-explorer-item-count">
          {labStore.data.length}
        </span>
      </a>
      <span className="sb-lab-explorer-title">Collections</span>
      {collectionStore.data.map((collection, i) => (
        <a
          key={i}
          className={classNames('sb-lab-explorer-item', {
            selected: props.collectionFilter === collection.id,
          })}
          role="button"
          tabIndex={0}
          aria-pressed={props.collectionFilter === collection.id}
          onClick={() => props.setCollectionFilter(collection.id)}
          onKeyDown={e =>
            onItemKeyDown(e, () => props.setCollectionFilter(collection.id))
          }
        >
          <span className="material-symbols-outlined" aria-hidden="true">
            inventory_2
          </span>
          <span className="sb-lab-explorer-item-label">{collection.name}</span>
          {itemCount(collection.id)}
        </a>
      ))}
      <If condition={props.topologies.length > 0}>
        <span className="sb-lab-explorer-title">Topologies</span>
        {props.topologies.map(topology => (
          <a
            key={topology.id}
            className={classNames('sb-lab-explorer-item', {
              selected: props.topologyFilter === topology.id,
            })}
            role="button"
            tabIndex={0}
            aria-pressed={props.topologyFilter === topology.id}
            onClick={() => toggleTopologyFilter(topology.id)}
            onKeyDown={e =>
              onItemKeyDown(e, () => toggleTopologyFilter(topology.id))
            }
          >
            <TopologyIcon type={topology.type} />
            <span className="sb-lab-explorer-item-label">{topology.name}</span>
            {itemCount(topology.id)}
          </a>
        ))}
      </If>
    </>
  );
};

// An observer, so the search field is emptied when the search is cleared elsewhere
export default observer(LabExplorer);
