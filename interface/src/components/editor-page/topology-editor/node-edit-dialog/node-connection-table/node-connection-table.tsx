import React, {useCallback, useEffect, useState} from 'react';

import {InputNumber, InputNumberChangeEvent} from 'primereact/inputnumber';

import {interfaceName, matchInterface} from '@sb/lib/graph/interfaces';
import {NodeType, nodeTypeOf} from '@sb/lib/graph/node-kinds';
import {NodeEditor} from '@sb/lib/node-editor';
import {useDeviceStore} from '@sb/lib/stores/root-store';
import {Choose, If, Otherwise, When} from '@sb/types/control';
import {TopologyLink} from '@sb/types/domain/topology-definition';

import './node-connection-table.sass';

interface NodeConnectionTableProps {
  nodeEditor: NodeEditor;
}

const NodeConnectionTable = (props: NodeConnectionTableProps) => {
  const deviceStore = useDeviceStore();
  const [links, setLinks] = useState<TopologyLink[]>([]);

  const onTopologyUpdate = useCallback(() => {
    setLinks(props.nodeEditor.getLinks());
  }, [props.nodeEditor]);

  useEffect(() => {
    props.nodeEditor.onEdit.register(onTopologyUpdate);
    onTopologyUpdate();

    return () => props.nodeEditor.onEdit.unregister(onTopologyUpdate);
  }, [props.nodeEditor, onTopologyUpdate]);

  // The ends of a link from the current node, the first one is at the node
  function linkEnds(link: TopologyLink) {
    const hostIndex = Math.max(
      link.endpoints.findIndex(
        endpoint => endpoint.node === props.nodeEditor.getNodeName(),
      ),
      0,
    );

    return [hostIndex, 1 - hostIndex].map(endpointIndex => {
      const endpoint = link.endpoints[endpointIndex];
      const kind = props.nodeEditor
        .getTopology()
        .nodes.get(endpoint.node)?.device;
      const config = deviceStore.getInterfaceConfig(kind);

      // The number is changed in the pattern the interface is written in
      const match = matchInterface(endpoint.interface, config);

      return {
        endpointIndex,
        endpoint,
        pattern: match?.pattern ?? config.interfaces[0],
        number: match?.number ?? null,

        // The ports of a bridge are only named because containerlab needs a name
        isBridge: nodeTypeOf(kind) === NodeType.Bridge,
      };
    });
  }

  function onInterfaceChange(
    link: TopologyLink,
    end: ReturnType<typeof linkEnds>[number],
    event: InputNumberChangeEvent,
  ) {
    if (!event.value) return;

    props.nodeEditor.renameInterface(
      link.index,
      end.endpointIndex,
      interfaceName(event.value, end.pattern),
    );
  }

  function interfaceField(
    link: TopologyLink,
    end: ReturnType<typeof linkEnds>[number],
  ) {
    if (end.isBridge) return null;

    const [prefix, suffix] = end.pattern.pattern.split('$');

    return (
      <InputNumber
        className="node-connection-table-interface"
        value={end.number}
        min={end.pattern.start}
        max={99}
        prefix={prefix}
        suffix={suffix}
        onChange={e => onInterfaceChange(link, end, e)}
        showButtons
        incrementButtonIcon="pi pi-chevron-up"
        decrementButtonIcon="pi pi-chevron-down"
        aria-label={`Interface of ${end.endpoint.node}`}
      />
    );
  }

  const isBridge =
    nodeTypeOf(
      props.nodeEditor.getTopology().nodes.get(props.nodeEditor.getNodeName())
        ?.device,
    ) === NodeType.Bridge;

  return (
    <div className="sb-property-section">
      <div className="sb-node-edit-dialog-section-header">
        <h2>Connections</h2>
        <span className="sb-node-edit-dialog-section-count">
          {links.length}
        </span>
      </div>
      <Choose>
        <When condition={links.length > 0}>
          <table className="node-connection-table">
            <thead>
              <tr>
                <th scope="col" className="node-connection-table-local">
                  {isBridge ? '' : 'Interface'}
                </th>
                <td></td>
                <th scope="col" className="node-connection-table-peer">
                  Connected to
                </th>
              </tr>
            </thead>
            <tbody>
              {links.map(link => {
                const [local, peer] = linkEnds(link);

                return (
                  <tr key={link.index}>
                    <td className="node-connection-table-local">
                      {interfaceField(link, local)}
                    </td>
                    <td aria-hidden="true">
                      <span className="node-connection-table-line" />
                    </td>
                    <td className="node-connection-table-peer">
                      <div className="node-connection-table-peer-content">
                        <If condition={!peer.isBridge}>
                          <img
                            src={deviceStore.getNodeIcon(
                              props.nodeEditor.getNodeIcon(peer.endpoint.node),
                            )}
                            alt=""
                          />
                        </If>
                        <span
                          className="node-connection-table-peer-name"
                          title={peer.endpoint.node}
                        >
                          {peer.endpoint.node}
                        </span>
                        {interfaceField(link, peer)}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </When>
        <Otherwise>
          <p className="sb-property-table-empty">
            No links. Draw one from the node in the graph.
          </p>
        </Otherwise>
      </Choose>
    </div>
  );
};

export default NodeConnectionTable;
