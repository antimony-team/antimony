// What a node of a lab is, which the graph and the lab view treat differently
export enum NodeType {
  Container = 'container',

  // A bridge on the server, which links nodes like a LAN
  Bridge = 'bridge',

  // The server itself, or containers and clusters started outside the lab
  External = 'external',
}

// The kinds containerlab runs no container of the lab for, like the server's kindsWithoutContainer
const NODE_TYPES = new Map([
  ['bridge', NodeType.Bridge],
  ['ovs-bridge', NodeType.Bridge],
  ['host', NodeType.External],
  ['ext-container', NodeType.External],
  ['k8s-kind', NodeType.External],
]);

// The icons of the kinds outside the lab, unless the node has an icon of its own
const KIND_ICONS = new Map([
  ['host', 'host'],
  ['k8s-kind', 'cluster'],
]);

export function nodeTypeOf(kind?: string | null): NodeType {
  return NODE_TYPES.get(kind ?? '') ?? NodeType.Container;
}

export function kindIcon(kind?: string | null): string | undefined {
  return KIND_ICONS.get(kind ?? '');
}
