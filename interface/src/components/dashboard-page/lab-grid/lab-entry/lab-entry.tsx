import React, {MouseEvent, useId, useMemo} from 'react';

import classNames from 'classnames';
import {observer} from 'mobx-react-lite';

import {Button} from 'primereact/button';

import TopologyIcon from '@sb/components/common/topology-icon/topology-icon';
import LabEntryPreview from '@sb/components/dashboard-page/lab-grid/lab-entry/lab-entry-preview/lab-entry-preview';
import {
  useAuthUser,
  useClock,
  useCollectionStore,
  useTopologyStore,
} from '@sb/lib/stores/root-store';
import {formatDuration, formatTime} from '@sb/lib/utils/utils';
import {Choose, If, Otherwise, When} from '@sb/types/control';
import {InstanceState, Lab} from '@sb/types/domain/lab';

import './lab-entry.sass';

interface LabEntryProps {
  lab: Lab;

  onOpenLab: () => void;
  onRescheduleLab: () => void;
  onDestroyLab: () => void;
  onDeleteLab: () => void;
  onContextMenu: (event: MouseEvent<HTMLDivElement>) => void;
}

const LabEntry = observer((props: LabEntryProps) => {
  const authUser = useAuthUser();
  const topologyStore = useTopologyStore();
  const collectionStore = useCollectionStore();

  const clock = useClock();
  const bandId = useId();

  const isChangeable = useMemo(() => {
    return authUser.isAdmin || props.lab.creator.id === authUser.id;
  }, [authUser]);

  const [stateProgress, stateText] = useMemo((): [number, string] => {
    switch (props.lab.state) {
      case InstanceState.Running: {
        if (!props.lab.instance?.deployed) return [0, ''];

        const start = props.lab.instance.deployed.getTime();
        const end = props.lab.endTime?.getTime();
        const uptime = `up ${formatDuration(clock.now - start)}`;

        if (!end || clock.now >= end) return [1, uptime];

        const remaining = Math.min(
          1,
          Math.max(0, (end - clock.now) / (end - start)),
        );
        return [remaining, `${formatDuration(end - clock.now)} left`];
      }
      case InstanceState.Deploying: {
        const nodes = props.lab.instance?.nodes ?? [];
        if (!nodes.length) return [0, ''];

        const ready = nodes.filter(n => n.isReady).length;
        return [ready / nodes.length, `${ready} of ${nodes.length} ready`];
      }
      case InstanceState.Scheduled:
        return [0, `starts ${formatWhen(props.lab.startTime, clock.now)}`];
      case InstanceState.Failed:
        return props.lab.instance!.deployed
          ? [1, `failed ${formatWhen(props.lab.instance!.deployed, clock.now)}`]
          : [1, ''];
      default:
        return [0, ''];
    }
  }, [props.lab, clock.now]);

  const topologyName = useMemo(() => {
    if (!props.lab.topologyId) return null;

    const topologyName = props.lab.topologyName;

    // It is possible that the topology has been deleted but the lab still has
    // the old topology ID.
    const topology = topologyStore.lookup.get(props.lab.topologyId);
    if (!topology) return null;

    const collectionName = collectionStore.lookup.get(
      topology.collectionId,
    )!.name;
    return `${collectionName} / ${topologyName}`;
  }, [props.lab]);

  const collectionName = useMemo(() => {
    return collectionStore.lookup.get(props.lab.collectionId)!.name;
  }, [props.lab]);

  const showButtons =
    props.lab.state !== InstanceState.Stopping && isChangeable;

  function formatWhen(date: Date, now: number): string {
    const time = formatTime(date);

    const today = new Date(now);
    today.setHours(0, 0, 0, 0);
    const day = new Date(date);
    day.setHours(0, 0, 0, 0);
    const days = Math.round((day.getTime() - today.getTime()) / 86_400_000);

    if (days === 0) return time;
    if (days === 1) return `tomorrow ${time}`;
    if (days === -1) return `yesterday ${time}`;
    if (Math.abs(days) < 7) {
      return `${date.toLocaleDateString([], {weekday: 'short'})} ${time}`;
    }
    return `${date.toLocaleDateString([], {day: 'numeric', month: 'short'})} ${time}`;
  }

  return (
    <div
      className={classNames(
        'sb-dashboard-lab-card',
        InstanceState[props.lab.state].toLowerCase(),
      )}
      style={{'--progress': stateProgress} as React.CSSProperties}
      role="link"
      tabIndex={0}
      data-lab-id={props.lab.id}
      aria-label={props.lab.name}
      aria-describedby={bandId}
      onClick={props.onOpenLab}
      onKeyDown={e => {
        if (e.target === e.currentTarget && e.key === 'Enter') {
          props.onOpenLab();
        }
      }}
      onContextMenu={props.onContextMenu}
    >
      <div id={bandId} className="sb-dashboard-lab-card-band">
        <div className="dot" />
        <span className="sb-dashboard-lab-card-band-state">
          {InstanceState[props.lab.state]}
        </span>
        <span className="sb-dashboard-lab-card-band-time">{stateText}</span>
      </div>
      <LabEntryPreview
        topology={props.lab.topologyDefinition}
        className={InstanceState[props.lab.state]?.toLowerCase()}
      />
      <div className="sb-dashboard-lab-content">
        <div className="sb-dashboard-lab-card-header">
          <span>{props.lab.name}</span>
          <span className="sb-dashboard-lab-card-header-nodes">
            {props.lab.topologyDefinition.definition.nodeNames.length} nodes
          </span>
        </div>
        <div className="sb-dashboard-lab-card-footer">
          <div>
            <span className="material-symbols-outlined">inventory_2</span>
            <span>{collectionName}</span>
          </div>
          <div>
            <Choose>
              <When condition={topologyName}>
                <TopologyIcon type={props.lab.topologyType} />
                <span>{topologyName}</span>
              </When>
              <Otherwise>
                <span className="sb-dashboard-lab-card-footer-deleted">
                  {'<unknown>'}
                </span>
              </Otherwise>
            </Choose>
          </div>
          <div>
            <i className="pi pi-user" />
            <span>{props.lab.creator.name}</span>
          </div>
        </div>
      </div>
      <If
        condition={
          (props.lab.state === InstanceState.Inactive ||
            props.lab.state === InstanceState.Failed) &&
          isChangeable
        }
      >
        <div className="sb-dashboard-lab-card-delete">
          <Button
            rounded
            icon="pi pi-trash"
            severity="danger"
            aria-label="Delete lab"
            onClick={e => {
              e.stopPropagation();
              props.onDeleteLab();
            }}
          />
        </div>
      </If>
      <div className="lab-state">
        <If condition={showButtons}>
          {/*<div className="lab-state-buttons">*/}
          {/*  <Choose>*/}
          {/*    <When condition={props.lab.state === InstanceState.Scheduled}>*/}
          {/*      <Button*/}
          {/*        severity="info"*/}
          {/*        icon="pi pi-pen-to-square"*/}
          {/*        tooltip="Edit"*/}
          {/*        aria-label="Edit Lab"*/}
          {/*        onClick={onEditLab}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*      <Button*/}
          {/*        icon="pi pi-trash"*/}
          {/*        severity="danger"*/}
          {/*        tooltip="Delete"*/}
          {/*        aria-label="Delete Lab"*/}
          {/*        onClick={onDeleteScheduledLab}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*    </When>*/}
          {/*    <When condition={props.lab.state === InstanceState.Inactive}>*/}
          {/*      <Button*/}
          {/*        icon="pi pi-play"*/}
          {/*        severity="success"*/}
          {/*        tooltip="Deploy Now"*/}
          {/*        aria-label="Deploy Lab Now"*/}
          {/*        onClick={() => labStore.deployLab(props.lab)}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*      <Button*/}
          {/*        icon="pi pi-trash"*/}
          {/*        severity="danger"*/}
          {/*        tooltip="Delete"*/}
          {/*        aria-label="Delete Lab"*/}
          {/*        onClick={() => labStore.delete(props.lab.id)}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*    </When>*/}
          {/*    <When condition={props.lab.state === InstanceState.Deploying}>*/}
          {/*      <Button*/}
          {/*        icon="pi pi-power-off"*/}
          {/*        severity="danger"*/}
          {/*        aria-label="Destroy Lab"*/}
          {/*        onClick={() => props.onDestroyLabRequest()}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*    </When>*/}
          {/*    <When condition={props.lab.state === InstanceState.Failed}>*/}
          {/*      <Button*/}
          {/*        icon="pi pi-sync"*/}
          {/*        severity="warning"*/}
          {/*        tooltip="Redeploy"*/}
          {/*        aria-label="Redeploy Lab"*/}
          {/*        onClick={() => labStore.deployLab(props.lab)}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*      <Button*/}
          {/*        icon="pi pi-trash"*/}
          {/*        severity="danger"*/}
          {/*        tooltip="Delete"*/}
          {/*        aria-label="Delete Lab"*/}
          {/*        onClick={() => labStore.delete(props.lab.id)}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*    </When>*/}
          {/*    <When condition={props.lab.state === InstanceState.Running}>*/}
          {/*      <Button*/}
          {/*        icon="pi pi-sync"*/}
          {/*        severity="warning"*/}
          {/*        tooltip="Redeploy"*/}
          {/*        aria-label="Redeploy Lab"*/}
          {/*        onClick={e => {*/}
          {/*          e.stopPropagation();*/}
          {/*          void labStore.deployLab(props.lab);*/}
          {/*        }}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*      <Button*/}
          {/*        icon="pi pi-power-off"*/}
          {/*        severity="danger"*/}
          {/*        tooltip="Destroy"*/}
          {/*        aria-label="Destroy Lab"*/}
          {/*        onClick={() => props.onDestroyLabRequest()}*/}
          {/*        {...defaultLabButtonProps}*/}
          {/*      />*/}
          {/*    </When>*/}
          {/*  </Choose>*/}
          {/*</div>*/}
        </If>
        {/*<span className="lab-state-label">*/}
        {/*  <StateIndicator lab={props.lab} showText={true} />*/}
        {/*  <div className="lab-state-date">*/}
        {/*    <i className="pi pi-clock"></i>*/}
        {/*    <span>{generateDisplayDate(props.lab)}</span>*/}
        {/*  </div>*/}
        {/*</span>*/}
      </div>
    </div>
  );
});

export default LabEntry;
