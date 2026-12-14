import React, {MouseEvent, useMemo, useRef, useState} from 'react';

import classNames from 'classnames';
import {observer} from 'mobx-react-lite';
import {useNavigate, useSearchParams} from 'react-router';

import {Button} from 'primereact/button';
import {MenuItem} from 'primereact/menuitem';

import {LabEditDialogState} from '@sb/components/common/lab-edit-dialog/lab-edit-dialog';
import SBContextMenu, {
  SBContextMenuRef,
} from '@sb/components/common/sb-context-menu/sb-context-menu';
import SBEmptyState from '@sb/components/common/sb-empty-state/sb-empty-state';
import TopologyIcon from '@sb/components/common/topology-icon/topology-icon';
import {LabExplorerTopology} from '@sb/components/dashboard-page/lab-explorer/lab-explorer';
import LabEntry from '@sb/components/dashboard-page/lab-grid/lab-entry/lab-entry';
import {
  useCollectionStore,
  useLabStore,
  useServerConfig,
} from '@sb/lib/stores/root-store';
import {DialogAction, DialogState} from '@sb/lib/utils/hooks';
import {oneOf, setOf, usePersistentState} from '@sb/lib/utils/persistent-state';
import {matchesSearch} from '@sb/lib/utils/utils';
import {Choose, If, Otherwise, When} from '@sb/types/control';
import {InstanceState, InstanceStates, Lab} from '@sb/types/domain/lab';
import {TopologyIconMap, TopologyType} from '@sb/types/domain/topology';

import './lab-grid.sass';

interface LabGridProps {
  collectionFilter: string | null;
  topologyFilter: string | null;

  // The topology of the topology filter
  topology?: LabExplorerTopology;

  // By collection ID and by topology ID
  labCounts: Record<string, number>;

  labEditDialogState: DialogState<LabEditDialogState>;

  onDestroyLab: (lab: Lab) => void;
  onDeleteLab: (lab: Lab) => void;
}

const LabGrid = (props: LabGridProps) => {
  const labStore = useLabStore();
  const collectionStore = useCollectionStore();
  const serverConfig = useServerConfig();

  // In the selected collection, or in any collection when all labs are shown
  const canCreateLab = props.collectionFilter
    ? collectionStore.canDeployIn(props.collectionFilter)
    : collectionStore.hasDeployableCollections;

  const navigate = useNavigate();
  const [, setSearchParams] = useSearchParams();

  const [stateFilter, setStateFilter] = useState<Set<InstanceState>>(new Set());
  const [typeFilter, setTypeFilter] = useState<Set<TopologyType>>(new Set());
  const isFiltered = stateFilter.size > 0 || typeFilter.size > 0;

  const [collapsed, setCollapsed] = usePersistentState<Set<string>>(
    'lab-grid-collapsed-groups',
    new Set(['Inactive']),
    setOf(oneOf('Active', 'Scheduled', 'Inactive')),
  );

  const containerRef = useRef<HTMLDivElement>(null);

  const [contextMenuModel, setContextMenuModel] = useState<MenuItem[]>();
  const contextMenuRef = useRef<SBContextMenuRef | null>(null);
  const contextMenuTarget = useRef<string | null>(null);

  const filteredLabs = useMemo(() => {
    return labStore.data
      .filter(
        lab =>
          (props.collectionFilter === null ||
            lab.collectionId === props.collectionFilter) &&
          (props.topologyFilter === null ||
            lab.topologyId === props.topologyFilter) &&
          !stateFilter.has(lab.state) &&
          !typeFilter.has(lab.topologyType) &&
          matchesLabSearch(lab, labStore.searchQuery),
      )
      .sort(
        (a, b) =>
          stateOrder[a.state] - stateOrder[b.state] ||
          a.name.localeCompare(b.name, undefined, {numeric: true}),
      );
  }, [
    collectionStore.data,
    labStore.data,
    labStore.searchQuery,
    props.collectionFilter,
    props.topologyFilter,
    stateFilter,
    typeFilter,
  ]);

  function toggleStateFilter(state: InstanceState) {
    if (stateFilter.has(state)) {
      stateFilter.delete(state);
    } else {
      stateFilter.add(state);
    }

    setStateFilter(new Set(stateFilter));
  }

  function toggleTypeFilter(type: TopologyType) {
    if (typeFilter.has(type)) {
      typeFilter.delete(type);
    } else {
      typeFilter.add(type);
    }

    setTypeFilter(new Set(typeFilter));
  }

  function clearFilters() {
    setStateFilter(new Set());
    setTypeFilter(new Set());
  }

  function toggleGroup(label: string) {
    if (collapsed.has(label)) {
      collapsed.delete(label);
    } else {
      collapsed.add(label);
    }
    setCollapsed(new Set(collapsed));
  }

  function onOpenLabView(lab: Lab) {
    setSearchParams({l: lab.id});
  }

  function onEditLab(lab: Lab) {
    props.labEditDialogState.openWith({
      editingLab: lab,
      action: DialogAction.Edit,
    });
  }

  function onContextMenu(e: MouseEvent<HTMLDivElement>, lab: Lab) {
    e.preventDefault();

    const contextMenuEntries = getLabContextMenu(lab);

    if (contextMenuEntries.length > 0) {
      setContextMenuModel(contextMenuEntries);
      contextMenuTarget.current = lab.id;
      contextMenuRef!.current!.show(e);
    }
  }

  const onDeployLabContext = () => {
    if (!contextMenuTarget.current) return;
    void labStore.deployLab(labStore.lookup.get(contextMenuTarget.current)!);
  };

  const onDestroyLabContext = () => {
    if (!contextMenuTarget.current) return;
    props.onDestroyLab(labStore.lookup.get(contextMenuTarget.current)!);
  };

  const onEditLabContext = () => {
    if (!contextMenuTarget.current) return;
    onEditLab(labStore.lookup.get(contextMenuTarget.current)!);
  };

  const onDeleteLabContext = () => {
    if (!contextMenuTarget.current) return;
    props.onDeleteLab(labStore.lookup.get(contextMenuTarget.current)!);
  };

  function getLabContextMenu(lab: Lab) {
    if (!labStore.canControl(lab)) return [];

    const controlEntries: MenuItem[] = [];
    const editEntries: MenuItem[] = [];

    if (labStore.canDeploy(lab)) {
      controlEntries.push({
        id: 'deploy',
        label: 'Deploy',
        icon: 'pi pi-play',
        className: 'sb-menuitem-success',
        command: onDeployLabContext,
      });
    }

    if (labStore.canRedeploy(lab)) {
      controlEntries.push({
        id: 'redeploy',
        label: 'Redeploy',
        icon: 'pi pi-sync',
        command: onDeployLabContext,
      });
    }

    if (labStore.canDestroy(lab)) {
      controlEntries.push({
        id: 'destroy',
        label: 'Destroy',
        icon: 'pi pi-power-off',
        className: 'sb-menuitem-danger',
        command: onDestroyLabContext,
      });
    }

    if (labStore.canEdit(lab)) {
      editEntries.push({
        id: 'edit',
        label: 'Edit',
        icon: <span className="material-symbols-outlined">edit_square</span>,
        command: onEditLabContext,
      });
    }

    if (labStore.canDelete(lab)) {
      editEntries.push({
        id: 'delete',
        label: 'Delete',
        icon: 'pi pi-trash',
        className: 'sb-menuitem-danger',
        command: onDeleteLabContext,
      });
    }

    if (controlEntries.length > 0 && editEntries.length > 0) {
      return [...controlEntries, {separator: true}, ...editEntries];
    }

    return [...controlEntries, ...editEntries];
  }

  const EmptyStateNoCollections = () => (
    <SBEmptyState
      icon={<span className="material-symbols-outlined">network_node</span>}
      accent
      title="Deploy your first lab"
      text="A lab is a running copy of a topology. Build one in the editor, then deploy it here."
    >
      <Button
        outlined
        label="Open topology editor"
        onClick={() => navigate('/editor')}
      />
    </SBEmptyState>
  );

  const EmptyStateNoLabsInCollection = () => (
    <SBEmptyState
      icon="pi pi-folder"
      title={`No labs in ${collectionStore.lookup.get(props.collectionFilter!)?.name} yet`}
      text="Deploy one of this collection's topologies to start a lab."
    >
      <If condition={canCreateLab}>
        <Button
          outlined
          icon="pi pi-plus"
          label="New lab"
          onClick={() => {
            props.labEditDialogState.openWith({
              editingLab: null,
              action: DialogAction.Add,
            });
          }}
        />
      </If>
    </SBEmptyState>
  );

  const EmptyStateNoFilterResults = () => (
    <SBEmptyState
      icon="pi pi-filter"
      title="All labs are filtered out"
      text="The filters above hide every lab in this view."
    >
      <Button outlined label="Clear filters" onClick={clearFilters} />
    </SBEmptyState>
  );

  const EmptyStateNoSearchResults = () => (
    <SBEmptyState
      icon="pi pi-search"
      title={`No labs match "${labStore.searchQuery}"`}
      text="Check the spelling or search for part of the name."
    >
      <Button
        outlined
        label="Clear search"
        onClick={() => labStore.setSearchQuery('')}
      />
    </SBEmptyState>
  );

  return (
    <>
      <div className="sb-lab-grid-header">
        <div className="sb-lab-grid-header-label flex-grow-1 flex-shrink-0">
          <Choose>
            <When condition={props.topologyFilter}>
              <TopologyIcon
                type={props.topology?.type ?? TopologyType.Containerlab}
              />
            </When>
            <When condition={props.collectionFilter}>
              <span className="material-symbols-outlined" aria-hidden="true">
                inventory_2
              </span>
            </When>
          </Choose>
          <span className="sb-lab-grid-header-title">
            {props.topologyFilter
              ? props.topology?.name
              : props.collectionFilter
                ? collectionStore.lookup.get(props.collectionFilter)!.name
                : 'All labs'}
          </span>
          <span className="sb-lab-grid-header-subtitle">
            {props.topologyFilter
              ? props.labCounts[props.topologyFilter]
              : props.collectionFilter
                ? props.labCounts[props.collectionFilter]
                : labStore.data.length}
          </span>
        </div>
        <div className="sb-lab-grid-filters">
          <div
            className="sb-lab-grid-filter-chips"
            role="group"
            aria-label="Filter by state"
          >
            {InstanceStates.map((state, i) => (
              <FilterChip
                key={i}
                isSelected={!stateFilter.has(state)}
                onToggle={() => toggleStateFilter(state)}
              >
                <span className={`dot ${InstanceState[state].toLowerCase()}`} />
                {InstanceState[state]}
              </FilterChip>
            ))}
          </div>
          <If condition={serverConfig?.deployment.netlab.enabled}>
            <div
              className="sb-lab-grid-filter-chips"
              role="group"
              aria-label="Filter by type"
            >
              {Object.values(TopologyType).map(type => (
                <FilterChip
                  key={type}
                  isSelected={!typeFilter.has(type)}
                  onToggle={() => toggleTypeFilter(type)}
                >
                  <span
                    className="material-symbols-outlined"
                    aria-hidden="true"
                  >
                    {TopologyIconMap[type]}
                  </span>
                  {type}
                </FilterChip>
              ))}
            </div>
          </If>
        </div>
        <If condition={canCreateLab}>
          <Button
            className="sb-button-accent"
            icon="pi pi-plus"
            label="New lab"
            onClick={() =>
              props.labEditDialogState.openWith({
                editingLab: null,
                action: DialogAction.Add,
              })
            }
          />
        </If>
      </div>
      <div className="sb-lab-grid-content" ref={containerRef}>
        <Choose>
          <When condition={filteredLabs.length > 0}>
            <div className="sb-lab-grid-groups">
              {labGroups.map(group => {
                const labs = filteredLabs.filter(lab =>
                  group.states.includes(lab.state),
                );
                if (!labs.length) return null;

                const isCollapsed = collapsed.has(group.label);

                return (
                  <section
                    key={group.label}
                    className={classNames('sb-lab-grid-group', {
                      collapsed: isCollapsed,
                    })}
                  >
                    <button
                      className="sb-lab-grid-group-header"
                      aria-expanded={!isCollapsed}
                      onClick={() => toggleGroup(group.label)}
                    >
                      <i className="pi pi-chevron-down sb-lab-grid-group-chevron" />
                      <i className={group.icon} style={{color: group.color}} />
                      <span>{group.label}</span>
                      <span className="sb-lab-grid-group-count">
                        {labs.length}
                      </span>
                    </button>
                    <div className="sb-lab-grid-group-body" inert={isCollapsed}>
                      <div className="sb-lab-grid-group-inner">
                        <div className="sb-lab-grid-container">
                          {labs.map(lab => (
                            <LabEntry
                              key={lab.id}
                              lab={lab}
                              onOpenLab={() => onOpenLabView(lab)}
                              onRescheduleLab={() => onEditLab(lab)}
                              onDestroyLab={() => props.onDestroyLab(lab)}
                              onDeleteLab={() => props.onDeleteLab(lab)}
                              onContextMenu={e => onContextMenu(e, lab)}
                            />
                          ))}
                        </div>
                      </div>
                    </div>
                  </section>
                );
              })}
            </div>
          </When>
          <Otherwise>
            <Choose>
              <When condition={labStore.data.length === 0}>
                <EmptyStateNoCollections />
              </When>
              <When
                condition={
                  props.collectionFilter !== null &&
                  !props.labCounts[props.collectionFilter] &&
                  labStore.searchQuery === ''
                }
              >
                <EmptyStateNoLabsInCollection />
              </When>
              <When condition={isFiltered}>
                <EmptyStateNoFilterResults />
              </When>
              <Otherwise>
                <EmptyStateNoSearchResults />
              </Otherwise>
            </Choose>
          </Otherwise>
        </Choose>
      </div>
      <SBContextMenu model={contextMenuModel} ref={contextMenuRef} />
    </>
  );
};

interface FilterChipProps {
  isSelected: boolean;
  onToggle: () => void;
  children: React.ReactNode;
}

const FilterChip = (props: FilterChipProps) => (
  <div
    className={classNames('sb-lab-grid-filter-chip', {
      selected: props.isSelected,
    })}
    role="checkbox"
    tabIndex={0}
    aria-checked={props.isSelected}
    onClick={props.onToggle}
    onKeyDown={e => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        props.onToggle();
      }
    }}
  >
    {props.children}
  </div>
);

const stateOrder: Record<InstanceState, number> = {
  [InstanceState.Running]: 0,
  [InstanceState.Deploying]: 1,
  [InstanceState.Stopping]: 2,
  [InstanceState.Scheduled]: 3,
  [InstanceState.Failed]: 4,
  [InstanceState.Inactive]: 5,
};

const labGroups = [
  {
    label: 'Active',
    icon: 'pi pi-wave-pulse',
    color: 'var(--success-color-text)',
    states: [
      InstanceState.Deploying,
      InstanceState.Running,
      InstanceState.Stopping,
    ],
  },
  {
    label: 'Scheduled',
    icon: 'pi pi-clock',
    color: 'var(--scheduled-color)',
    states: [InstanceState.Scheduled],
  },
  {
    label: 'Inactive',
    icon: 'pi pi-moon',
    color: 'var(--text-faint)',
    states: [InstanceState.Inactive, InstanceState.Failed],
  },
];

// The search finds labs by their name, their topology's name or their creator's name
function matchesLabSearch(lab: Lab, search: string) {
  return (
    search === '' ||
    [lab.name, lab.topologyName, lab.topologyType, lab.creator.name].some(
      value => matchesSearch(value, search),
    )
  );
}

// An observer, so it updates while the user types into the search
export default observer(LabGrid);
