import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';

import objectPath from 'object-path';

import {Accordion, AccordionTab} from 'primereact/accordion';
import {OverlayPanel} from 'primereact/overlaypanel';

import SBDialog from '@sb/components/common/sb-dialog/sb-dialog';
import SBDropdown, {
  SBDropdownRef,
} from '@sb/components/common/sb-dropdown/sb-dropdown';
import SBInput, {SBInputRef} from '@sb/components/common/sb-input/sb-input';
import {GraphModel} from '@sb/lib/editor/graph-model';
import {updateNodeAnnotations} from '@sb/lib/graph/topology-annotations';
import {NodeEditor} from '@sb/lib/node-editor';
import {
  useDeviceStore,
  useSchemaStore,
  useStatusMessages,
  useTopologyStore,
} from '@sb/lib/stores/root-store';
import {useReturnFocus} from '@sb/lib/utils/hooks';
import {If} from '@sb/types/control';
import {TopologyAnnotations} from '@sb/types/domain/topology';
import {TopologyDefinition} from '@sb/types/domain/topology-definition';
import {Position} from '@sb/types/types';

import NodeConnectionTable from './node-connection-table/node-connection-table';
import NodePropertyTable from './node-property-table/node-property-table';

import './node-edit-dialog.sass';

// The objects of a node that are edited like its properties, in the list under the connections
const settingSections = [
  {
    header: 'Environment variables',
    objectKey: 'env',
    schemaKey: 'node-config.env',
    keyHeader: 'Key',
    addText: 'Add variable',
    isKeyEditable: true,
  },
  {
    header: 'Certificates',
    objectKey: 'certificate',
    schemaKey: 'certificate-config',
  },
  {
    header: 'Healthcheck',
    objectKey: 'healthcheck',
    schemaKey: 'healthcheck-config',
  },
  {header: 'DNS configuration', objectKey: 'dns', schemaKey: 'dns-config'},
  {
    header: 'Labels',
    objectKey: 'labels',
    schemaKey: 'node-config.labels',
    keyHeader: 'Label',
    addText: 'Add label',
    isKeyEditable: true,
  },
];

interface NodeEditDialogProps {
  // The graph of the open topology, it applies the changes of the node
  graph: GraphModel | null;

  editingTopology: TopologyDefinition | null;
  editingAnnotations: TopologyAnnotations | null;

  // Set to null if the dialog is creating a new node
  editingNode: string | null;

  // Position in the graph where a new node is placed
  newNodePosition: Position | null;
  isOpen: boolean;

  onClose: () => void;
}

const NodeEditDialog = (props: NodeEditDialogProps) => {
  const [nodeKind, setNodeKind] = useState<string | null>(null);
  const [inheritedKind, setInheritedKind] = useState<string | null>(null);
  const nameFieldRef = useRef<SBInputRef>(null);
  const kindDropdownRef = useRef<SBDropdownRef>(null);
  const iconSelectorOverlay = useRef<OverlayPanel>(null);
  const iconSelectorReturnFocus = useReturnFocus();
  const iconSelectorAnchor = useRef<HTMLButtonElement>(null);

  const [nodeIcon, setNodeIcon] = useState<string>('');
  const [sectionSizes, setSectionSizes] = useState<Map<string, number>>(
    new Map(),
  );

  const topologyStore = useTopologyStore();
  const schemaStore = useSchemaStore();
  const deviceStore = useDeviceStore();
  const notificationStore = useStatusMessages();

  const kindList = useMemo(() => {
    if (!schemaStore.clabSchema) return [];

    const possibleKinds = objectPath.get(schemaStore.clabSchema, [
      'definitions',
      'node-config',
      'properties',
      'kind',
      'enum',
    ]) as string[];

    return !possibleKinds ? [] : possibleKinds.map(kind => ({value: kind}));
  }, [schemaStore.clabSchema]);

  const nodeEditor = useMemo(() => {
    if (
      !props.editingTopology ||
      !props.editingAnnotations ||
      !schemaStore.clabSchema ||
      !schemaStore.clabValidator
    ) {
      return null;
    }

    return new NodeEditor(
      schemaStore.clabSchema,
      topologyStore.format,
      props.editingNode ?? '',
      props.editingTopology,
      props.editingAnnotations,
      notificationStore,
    );
  }, [
    schemaStore.clabSchema,
    topologyStore.format,
    props.editingNode,
    props.editingTopology,
    props.editingAnnotations,
    notificationStore,
    props.isOpen,
  ]);

  const onTopologyUpdate = useCallback(() => {
    if (!nodeEditor || !nodeEditor.getNode()) return;

    // The kind the node sets itself, an inherited kind is shown as the placeholder
    const node = nodeEditor.getNode();
    setNodeKind((node?.own(['kind']) as string | undefined) ?? null);
    setInheritedKind((node?.inherited(['kind']) as string | undefined) ?? null);

    setSectionSizes(
      new Map(
        settingSections.map(section => [
          section.objectKey,
          nodeEditor.getObjectProperties(section.objectKey, section.schemaKey)
            .length,
        ]),
      ),
    );
  }, [nodeEditor]);

  useEffect(() => {
    if (!nodeEditor) return;

    nodeEditor.onEdit.register(onTopologyUpdate);
    onTopologyUpdate();

    setNodeIcon(deviceStore.getNodeIcon(nodeEditor.getNodeIcon()));

    return () => nodeEditor.onEdit.unregister(onTopologyUpdate);
  }, [nodeEditor, onTopologyUpdate]);

  function onCloseRequest() {
    if (!nodeEditor) return;

    if (nodeEditor.hasEdits()) {
      notificationStore.confirm({
        message: 'Discard unsaved changes?',
        header: 'Unsaved changes',
        icon: 'pi pi-info-circle',
        severity: 'warning',
        onAccept: onClose,
      });
    } else {
      onClose();
    }
  }

  function onClose() {
    setNodeKind(null);
    setInheritedKind(null);
    props.onClose();
  }

  function onSave() {
    if (!nodeEditor?.getNodeName()) {
      nameFieldRef.current?.setValidationError("Name can't be empty");
      return;
    }

    // We want every node to require a kind. Even though the topolody schema allows
    // empty nodes, it doesn't make a lot of sense to have them.
    if (!nodeEditor!.getNode()?.device) {
      kindDropdownRef.current?.setValidationError('The node needs a kind');
      return;
    }

    if (nodeEditor) {
      let annotations = nodeEditor.getAnnotations();

      // If the dialog is adding a new node and a position has been supplied,
      // set that position in the annotations.
      if (!props.editingNode && props.newNodePosition) {
        annotations = updateNodeAnnotations(
          annotations,
          new Map([
            [nodeEditor.getNodeName(), {position: props.newNodePosition}],
          ]),
        );
      }

      props.graph?.edit(nodeEditor.getTopology(), annotations);
    }

    onClose();
  }

  function onShow() {
    // Don't focus input field if the dialog was open to edit
    if (props.editingNode) return;

    nameFieldRef.current?.input.current?.focus();
  }

  function onOpenIconSelector(event: React.SyntheticEvent) {
    iconSelectorOverlay.current?.toggle(event, iconSelectorAnchor.current!);
  }

  function onSelectIcon(icon: string) {
    if (!nodeEditor) return;

    nodeEditor.onUpdateIcon(icon);
    setNodeIcon(deviceStore.getNodeIcon(nodeEditor.getNodeIcon()));
    iconSelectorOverlay.current?.hide();
  }

  return (
    <SBDialog
      isOpen={props.isOpen}
      headerTitle={!props.editingNode ? 'Add node' : 'Edit node'}
      className="sb-node-edit-dialog"
      submitLabel="Save"
      onSubmit={onSave}
      onClose={onCloseRequest}
      onCancel={onCloseRequest}
      onShow={onShow}
    >
      <If condition={nodeEditor !== null}>
        <div className="sb-node-edit-dialog-identity">
          <button
            type="button"
            className="sb-node-edit-dialog-icon"
            ref={iconSelectorAnchor}
            aria-label="Change icon"
            onClick={onOpenIconSelector}
          >
            <img src={nodeIcon} alt="" />
            <span className="sb-node-edit-dialog-icon-badge" aria-hidden="true">
              <i className="pi pi-pencil" />
            </span>
          </button>
          <div className="sb-node-edit-dialog-field">
            <SBInput
              id="sb-node-name"
              ref={nameFieldRef}
              label="Name"
              defaultValue={props.editingNode}
              placeholder="e.g. Arista cEOS"
              onValueSubmit={nodeEditor!.onUpdateName}
              inlineError={true}
            />
          </div>
          <div className="sb-node-edit-dialog-field">
            <div className="sb-node-edit-dialog-label">
              <label className="sb-dropdown-label" htmlFor="node-editor-kind">
                Kind
              </label>
              <If condition={!nodeKind && inheritedKind}>
                <span className="sb-property-chip sb-property-chip-inherited">
                  Inherited
                </span>
              </If>
            </div>
            <SBDropdown
              id="node-editor-kind"
              ref={kindDropdownRef}
              className="sb-node-edit-dialog-kind"
              panelClassName="sb-node-edit-dialog-kind-panel"
              hasFilter={true}
              filterPlaceholder="Search kinds"
              value={nodeKind}
              options={kindList}
              optionLabel="value"
              placeholder={inheritedKind ?? 'Select a kind'}
              inlineError={true}
              onValueSubmit={value =>
                nodeEditor!.updatePropertyValue('kind', '', value)
              }
            />
          </div>
        </div>
        <NodePropertyTable
          title="Properties"
          emptyText="No properties."
          nodeEditor={nodeEditor!}
          objectKey=""
          schemaKey="node-config"
        />
        <NodeConnectionTable nodeEditor={nodeEditor!} />
        <div className="sb-property-section">
          <div className="sb-node-edit-dialog-section-header">
            <h2>More settings</h2>
          </div>
          <Accordion multiple className="sb-node-edit-dialog-settings">
            {settingSections.map(section => (
              <AccordionTab
                key={section.objectKey}
                header={
                  <>
                    <span>{section.header}</span>
                    <span className="sb-node-edit-dialog-section-count">
                      {sectionSizes.get(section.objectKey) || 'none'}
                    </span>
                  </>
                }
              >
                <NodePropertyTable
                  keyHeader={section.keyHeader}
                  addText={section.addText}
                  isKeyEditable={section.isKeyEditable}
                  nodeEditor={nodeEditor!}
                  objectKey={section.objectKey}
                  schemaKey={section.schemaKey}
                />
              </AccordionTab>
            ))}
          </Accordion>
        </div>
      </If>
      <OverlayPanel
        ref={iconSelectorOverlay}
        className="sb-node-edit-dialog-popover sb-icon-selector-panel"
        onShow={() => {
          iconSelectorReturnFocus.onShow();
          iconSelectorOverlay.current
            ?.getElement()
            ?.querySelector<HTMLElement>('[aria-pressed="true"], button')
            ?.focus();
        }}
        onHide={() =>
          iconSelectorReturnFocus.onHide(
            iconSelectorOverlay.current?.getElement(),
          )
        }
      >
        <div className="sb-icon-selector-container">
          {deviceStore.getAllIcons().map(([icon, path]) => (
            <button
              key={icon}
              type="button"
              className="sb-icon-selector-entry"
              aria-pressed={nodeIcon.endsWith(`/${icon}.svg`)}
              onClick={() => onSelectIcon(icon)}
            >
              <img src={path} alt="" />
              <span>{icon}</span>
            </button>
          ))}
        </div>
      </OverlayPanel>
    </SBDialog>
  );
};

export default NodeEditDialog;
