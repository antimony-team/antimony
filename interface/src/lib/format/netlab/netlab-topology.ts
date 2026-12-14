// An interface's neighbor, a node at the other end of its link
export interface NetlabNeighbor {
  node: string;
  interface: string | null;
}

export interface NetlabInterface {
  name: string;

  // The nodes at the other ends of the link, none for a stub link
  neighbors: NetlabNeighbor[];

  // Unnumbered interfaces have no address
  ipv4: string | null;
  ipv6: string | null;
}

export interface NetlabNode {
  name: string;
  device: string | null;
  image: string | null;
  mgmt: {ipv4: string | null; ipv6: string | null};
  loopback: {ipv4: string | null; ipv6: string | null};
  modules: string[];
  interfaces: NetlabInterface[];
}

/**
 * netlab's transformed topology, the parts the editor shows of it. Every field
 * is read defensively, the file is netlab's and isn't checked.
 */
export class NetlabTopology {
  // The version of netlab that generated the topology
  public readonly version: string | null;
  public readonly nodes: ReadonlyMap<string, NetlabNode>;

  private constructor(
    version: string | null,
    nodes: ReadonlyMap<string, NetlabNode>,
  ) {
    this.version = version;
    this.nodes = nodes;
  }

  public static read(value: unknown): NetlabTopology {
    const topology = asRecord(value);
    const nodes = new Map<string, NetlabNode>();

    for (const [name, node] of Object.entries(asRecord(topology.nodes))) {
      nodes.set(name, readNode(name, asRecord(node)));
    }

    return new NetlabTopology(asString(topology._netlab_version), nodes);
  }
}

function readNode(name: string, node: Record<string, unknown>): NetlabNode {
  const mgmt = asRecord(node.mgmt);
  const loopback = asRecord(node.loopback);

  return {
    name,
    device: asString(node.device),
    image: asString(node.box),
    mgmt: {ipv4: asString(mgmt.ipv4), ipv6: asString(mgmt.ipv6)},
    loopback: {ipv4: asString(loopback.ipv4), ipv6: asString(loopback.ipv6)},
    modules: asArray(node.module).filter(module => typeof module === 'string'),
    interfaces: asArray(node.interfaces).map(entry => {
      const nodeInterface = asRecord(entry);

      return {
        name: asString(nodeInterface.ifname) ?? '',
        neighbors: asArray(nodeInterface.neighbors).map(neighbor => ({
          node: asString(asRecord(neighbor).node) ?? '',
          interface: asString(asRecord(neighbor).ifname),
        })),
        ipv4: asString(nodeInterface.ipv4),
        ipv6: asString(nodeInterface.ipv6),
      };
    }),
  };
}

function asRecord(value: unknown): Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

function asString(value: unknown): string | null {
  return typeof value === 'string' ? value : null;
}
