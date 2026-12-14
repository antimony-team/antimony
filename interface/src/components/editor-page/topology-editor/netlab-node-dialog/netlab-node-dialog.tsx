import React, {useRef, useState} from 'react';

import {observer} from 'mobx-react-lite';

import SBCopyableProperty from '@sb/components/common/sb-copyable-property/sb-copyable-property';
import SBDialog from '@sb/components/common/sb-dialog/sb-dialog';
import SBInput, {SBInputRef} from '@sb/components/common/sb-input/sb-input';
import NodeIconButton from '@sb/components/editor-page/topology-editor/node-edit-dialog/node-icon-button/node-icon-button';
import {GraphModel} from '@sb/lib/editor/graph-model';
import {findNodeAnnotation} from '@sb/lib/graph/topology-annotations';
import {readNodeIcon} from '@sb/lib/graph/topology-graph';
import {NetlabOutput} from '@sb/lib/stores/netlab-store';
import {useDeviceStore, useStatusMessages} from '@sb/lib/stores/root-store';
import {Choose, If, Otherwise, When} from '@sb/types/control';
import {NodeLabels} from '@sb/types/domain/topology';
import {Position} from '@sb/types/types';

import '@sb/components/editor-page/topology-editor/node-edit-dialog/node-edit-dialog.sass';
import '@sb/components/editor-page/topology-editor/node-edit-dialog/node-connection-table/node-connection-table.sass';
import '@sb/components/editor-page/topology-editor/node-edit-dialog/node-property-table/node-property-table.sass';
import './netlab-node-dialog.sass';

// netlab's rule for node names, a name like r.1 would also be read as r with a key 1
const NODE_NAME_PATTERN = /^[a-zA-Z_][a-zA-Z0-9_-]{0,15}$/;

interface NetlabNodeDialogProps {
  // The generated graph of the open topology, it applies the changes
  graph: GraphModel | null;
  output: NetlabOutput | null;

  // The node that is edited, null if the dialog adds one
  nodeName: string | null;

  // Where a new node is placed in the graph
  newNodePosition: Position | null;
  isOpen: boolean;

  onClose: () => void;
}

/**
 * The node dialog of a generated graph. netlab generates the nodes, so only
 * their icon can be changed, and the dialog shows what netlab generated for
 * them. A new node only gets a name, it's added to the topology.
 */
const NetlabNodeDialog = observer((props: NetlabNodeDialogProps) => {
  const [name, setName] = useState(props.nodeName ?? '');
  const [selectedIcon, setSelectedIcon] = useState<string | null>(null);
  const nameFieldRef = useRef<SBInputRef>(null);

  const deviceStore = useDeviceStore();
  const notificationStore = useStatusMessages();

  const isAdding = props.nodeName === null;
  const topology = props.graph?.topology ?? null;
  const node = props.output?.topology.nodes.get(name) ?? null;

  // The icon of a node as the graph shows it
  function iconOf(nodeName: string) {
    const labels = topology?.definition.nodes.get(nodeName)?.get('labels') as
      | NodeLabels
      | undefined;

    return deviceStore.getNodeIcon(
      readNodeIcon(
        labels,
        findNodeAnnotation(topology?.annotations ?? {}, nodeName),
      ),
    );
  }

  // The nodes netlab adds itself, like the bridges of LANs, only have their kind
  const attributes = (
    node
      ? [
          ['device', node.device],
          ['box', node.image],
          ['mgmt.ipv4', node.mgmt.ipv4],
          ['mgmt.ipv6', node.mgmt.ipv6],
          ['loopback.ipv4', node.loopback.ipv4],
          ['loopback.ipv6', node.loopback.ipv6],
          ['module', node.modules.join(', ')],
        ]
      : [['kind', topology?.definition.nodes.get(name)?.device]]
  ).filter((attribute): attribute is [string, string] => !!attribute[1]);

  function hasEdits() {
    return selectedIcon !== null || (isAdding && name !== '');
  }

  function onCloseRequest() {
    if (!hasEdits()) {
      props.onClose();
      return;
    }

    notificationStore.confirm({
      message: 'Discard unsaved changes?',
      header: 'Unsaved changes',
      icon: 'pi pi-info-circle',
      severity: 'warning',
      onAccept: props.onClose,
    });
  }

  function onSave() {
    if (!isAdding) {
      if (selectedIcon) props.graph?.setNodeIcon(name, selectedIcon);
      props.onClose();
      return;
    }

    const newName = name.trim();
    if (!newName) {
      nameFieldRef.current?.setValidationError("Name can't be empty");
      return;
    }
    if (!NODE_NAME_PATTERN.test(newName)) {
      nameFieldRef.current?.setValidationError(
        'Up to 16 letters, digits, - and _, starting with a letter or _',
      );
      return;
    }
    if (props.graph?.hasNode(newName)) {
      nameFieldRef.current?.setValidationError(
        'A node with that name already exists',
      );
      return;
    }

    props.graph?.addTopologyNode(newName, {
      ...(props.newNodePosition ? {position: props.newNodePosition} : {}),
      ...(selectedIcon ? {icon: selectedIcon} : {}),
    });
    props.onClose();
  }

  function onShow() {
    if (isAdding) nameFieldRef.current?.input.current?.focus();
  }

  return (
    <SBDialog
      isOpen={props.isOpen}
      headerTitle={isAdding ? 'Add node' : 'Edit node'}
      className="sb-node-edit-dialog sb-netlab-node-dialog"
      submitLabel="Save"
      onSubmit={onSave}
      onClose={onCloseRequest}
      onCancel={onCloseRequest}
      onShow={onShow}
    >
      <div className="sb-node-edit-dialog-identity">
        <NodeIconButton
          iconPath={
            selectedIcon ? deviceStore.getNodeIcon(selectedIcon) : iconOf(name)
          }
          onSelect={setSelectedIcon}
        />
        <div className="sb-node-edit-dialog-field">
          <SBInput
            id="sb-netlab-node-name"
            ref={nameFieldRef}
            label="Name"
            defaultValue={props.nodeName}
            placeholder="e.g. r1"
            disabled={!isAdding}
            onValueChange={value => {
              setName(value);
              nameFieldRef.current?.setValidationError(null);
            }}
            inlineError={true}
          />
        </div>
      </div>
      <If condition={!isAdding}>
        <div className="sb-property-section">
          <div className="sb-node-edit-dialog-section-header">
            <h2>Attributes</h2>
            <span className="sb-node-edit-dialog-section-count">
              {attributes.length}
            </span>
          </div>
          <table className="sb-property-table">
            <thead>
              <tr>
                <th scope="col" className="sb-property-table-key">
                  Attribute
                </th>
                <th scope="col" className="sb-property-table-value">
                  Value
                </th>
              </tr>
            </thead>
            <tbody>
              {attributes.map(([key, value]) => (
                <tr key={key}>
                  <td className="sb-property-table-key">
                    <div className="sb-property-table-key-content">
                      <span className="sb-property-table-key-name">{key}</span>
                    </div>
                  </td>
                  <td className="sb-property-table-value">
                    <div className="sb-netlab-node-dialog-value">
                      <SBCopyableProperty value={value} />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <If condition={node}>
          <div className="sb-property-section">
            <div className="sb-node-edit-dialog-section-header">
              <h2>Interfaces</h2>
              <span className="sb-node-edit-dialog-section-count">
                {node!.interfaces.length}
              </span>
            </div>
            <Choose>
              <When condition={node!.interfaces.length > 0}>
                <table className="node-connection-table sb-netlab-node-dialog-interfaces">
                  <thead>
                    <tr>
                      <th scope="col" className="node-connection-table-local">
                        Interface
                      </th>
                      <th scope="col" className="sb-netlab-node-dialog-address">
                        IPv4
                      </th>
                      <td></td>
                      <th scope="col" className="node-connection-table-peer">
                        Connected to
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {node!.interfaces.map(nodeInterface => (
                      <tr key={nodeInterface.name}>
                        <td className="node-connection-table-local">
                          <span className="sb-netlab-node-dialog-interface">
                            {nodeInterface.name}
                          </span>
                        </td>
                        <td className="sb-netlab-node-dialog-address">
                          {nodeInterface.ipv4 ?? 'N/A'}
                        </td>
                        <td aria-hidden="true">
                          <span className="node-connection-table-line" />
                        </td>
                        <td className="node-connection-table-peer">
                          <Choose>
                            <When
                              condition={nodeInterface.neighbors.length > 0}
                            >
                              <div className="sb-netlab-node-dialog-peers">
                                {nodeInterface.neighbors.map(neighbor => (
                                  <div
                                    key={`${neighbor.node}:${neighbor.interface}`}
                                    className="node-connection-table-peer-content"
                                  >
                                    <img src={iconOf(neighbor.node)} alt="" />
                                    <span
                                      className="node-connection-table-peer-name"
                                      title={neighbor.node}
                                    >
                                      {neighbor.node}
                                    </span>
                                    <If condition={neighbor.interface}>
                                      <span className="sb-netlab-node-dialog-interface">
                                        {neighbor.interface}
                                      </span>
                                    </If>
                                  </div>
                                ))}
                              </div>
                            </When>
                            <Otherwise>None</Otherwise>
                          </Choose>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </When>
              <Otherwise>
                <p className="sb-property-table-empty">No interfaces.</p>
              </Otherwise>
            </Choose>
          </div>
        </If>
        <p className="sb-netlab-node-dialog-hint">
          <Choose>
            <When condition={node}>
              The management addresses are netlab&apos;s defaults, every lab
              gets its own from its subnet.
            </When>
            <Otherwise>
              netlab added this node to the containerlab topology, it isn&apos;t
              in the topology itself.
            </Otherwise>
          </Choose>
        </p>
      </If>
    </SBDialog>
  );
});

export default NetlabNodeDialog;
