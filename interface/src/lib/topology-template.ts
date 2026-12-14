import YAML from 'yaml';

import {serializeAnnotations} from '@sb/lib/format/annotations-format';
import {
  NodeAnnotation,
  TopologyIn,
  TopologyType,
} from '@sb/types/domain/topology';

/**
 * Returns the definition and annotations of a new topology. Like the containerlab
 * quickstart example, it connects two SR Linux nodes, so a new topology already
 * shows something in the graph and can be deployed right away. A netlab
 * topology connects two FRR routers, netlab's default device.
 */
export function createTopologyTemplate(
  name: string,
  type: TopologyType = TopologyType.Containerlab,
): Pick<TopologyIn, 'definition' | 'annotations'> {
  if (type === TopologyType.Netlab) return createNetlabTemplate(name);

  const definition = {
    name,
    topology: {
      nodes: {
        srl1: srlinuxNode(),
        srl2: srlinuxNode(),
      },
      links: [{endpoints: ['srl1:e1-1', 'srl2:e1-1']}],
    },
  };

  const annotations = {
    nodeAnnotations: [
      routerAnnotation('srl1', -100, 0),
      routerAnnotation('srl2', 100, -160),
    ],
  };

  return {
    definition: YAML.stringify(definition),
    annotations: serializeAnnotations(annotations),
  };
}

function createNetlabTemplate(
  name: string,
): Pick<TopologyIn, 'definition' | 'annotations'> {
  // netlab's short forms aren't what the YAML library writes, e.g. nodes without a value
  const definition = [
    YAML.stringify({name}).trimEnd(),
    'defaults.device: frr',
    '',
    'nodes:',
    '  r1:',
    '  r2:',
    '',
    'links:',
    '- r1-r2',
    '',
  ].join('\n');

  const annotations = {
    nodeAnnotations: [
      routerAnnotation('r1', -100, 0),
      routerAnnotation('r2', 100, -160),
    ],
  };

  return {definition, annotations: serializeAnnotations(annotations)};
}

function srlinuxNode() {
  return {
    kind: 'nokia_srlinux',
    image: 'ghcr.io/nokia/srlinux',
  };
}

function routerAnnotation(id: string, x: number, y: number): NodeAnnotation {
  return {
    id,
    position: {x, y},
    icon: 'router',
  };
}
