import {readFileSync} from 'node:fs';
import path from 'node:path';
import {describe, expect, it} from 'vitest';
import {parseDocument} from 'yaml';

import {locateNetlabPath} from '@sb/lib/format/netlab/netlab-locator';
import {parseNetlabOutput} from '@sb/lib/format/netlab/netlab-output';

// The text at the place of the path, like the editor parses the topology
function locate(source: string, path: string): string | null {
  const range = locateNetlabPath(parseDocument(source, {merge: true}), path);
  return range ? source.slice(range.start, range.end) : null;
}

function fixture(file: string): string {
  return readFileSync(path.join(import.meta.dirname, 'fixtures', file), 'utf8');
}

describe('maps', () => {
  const TOPOLOGY = `name: lab
nodes:
  r1:
    device: frr
    bgp:
      as: 65000
    ospf:
      area: [1]
  r2:
  r3: ~
  r4: {}
vlans:
  red:
    id: 100
groups:
  g1:
    members: [r1, r2]
`;

  it.each([
    ['name', 'lab'],
    ['nodes.r1.device', 'frr'],
    ['nodes.r1.bgp.as', '65000'],
    ['vlans.red.id', '100'],
    ['groups.g1.members', '[r1, r2]'],
    ['nodes.r1.ospf.area', '[1]'],
  ])('finds the value of %s', (path, text) => {
    expect(locate(TOPOLOGY, path)).toBe(text);
  });

  it('finds the key of a value that spans several lines', () => {
    expect(locate(TOPOLOGY, 'nodes.r1')).toBe('r1');
    expect(locate(TOPOLOGY, 'nodes.r1.bgp')).toBe('bgp');
  });

  it.each(['r2', 'r3', 'r4'])(
    'finds the key of the empty value of %s',
    node => {
      expect(locate(TOPOLOGY, `nodes.${node}`)).toBe(node);
    },
  );

  it('finds the deepest part of a path that is written', () => {
    expect(locate(TOPOLOGY, 'nodes.r1.bgp.router_id')).toBe('bgp');
    expect(locate(TOPOLOGY, 'nodes.r2.bgp.as')).toBe('r2');
    expect(locate(TOPOLOGY, 'nodes.r1.device.x')).toBe('frr');
    expect(locate(TOPOLOGY, 'nodes.r5')).toBe('nodes');
  });

  it('finds nothing if the first segment is not written', () => {
    expect(locate(TOPOLOGY, 'links[1]')).toBeNull();
    expect(locate(TOPOLOGY, 'vrfs.red')).toBeNull();
  });

  it('finds nothing in a topology that is not a mapping', () => {
    expect(locate('', 'nodes.r1')).toBeNull();
    expect(locate('- nodes\n', 'nodes.r1')).toBeNull();
    expect(locate('nodes\n', 'nodes.r1')).toBeNull();
  });
});

describe('dotted keys', () => {
  it.each([
    ['defaults.device: frr\n', 'defaults.device', 'frr'],
    ['nodes.r1.bgp.as: 65000\n', 'nodes.r1.bgp.as', '65000'],
    ['nodes:\n  r1:\n    bgp.as: 65000\n', 'nodes.r1.bgp.as', '65000'],
    ['nodes:\n  r1.bgp.as: 65000\n', 'nodes.r1.bgp.as', '65000'],
    ['nodes.r1:\n  bgp.as: 65000\n', 'nodes.r1.bgp.as', '65000'],
  ])('finds the value in %j', (source, path, text) => {
    expect(locate(source, path)).toBe(text);
  });

  it('finds a key that writes below the deepest part of the path that is written', () => {
    expect(
      locate('nodes:\n  r1:\n    bgp.originate: [x]\n', 'nodes.r1.bgp.as'),
    ).toBe('bgp.originate');
    expect(locate('nodes.r1.bgp.as: 65000\n', 'nodes.r1')).toBe(
      'nodes.r1.bgp.as',
    );
  });

  it('finds the key written last, like netlab reads them', () => {
    expect(
      locate(
        'nodes:\n  r1:\n    bgp:\n      as: 1\n    bgp.as: 2\n',
        'nodes.r1.bgp.as',
      ),
    ).toBe('2');
    expect(
      locate(
        'nodes:\n  r1:\n    bgp.as: 1\n    bgp:\n      as: 2\n',
        'nodes.r1.bgp.as',
      ),
    ).toBe('2');
  });

  it('finds what a later key left of what an earlier one wrote', () => {
    // The nodes replace the node of the dotted key
    expect(
      locate('nodes.r1.bgp.as: 1\nnodes:\n  r1: {}\n', 'nodes.r1.bgp.as'),
    ).toBe('r1');

    // The dotted key adds to the nodes
    expect(
      locate('nodes:\n  r1: {}\nnodes.r1.bgp.as: 1\n', 'nodes.r1.bgp.as'),
    ).toBe('1');
  });
});

describe('nodes', () => {
  it('finds a node in a list of names', () => {
    expect(locate('nodes: [r1, r2]\n', 'nodes.r2')).toBe('r2');
    expect(locate('nodes:\n- r1\n- r2\n', 'nodes.r2.bgp.as')).toBe('r2');
  });

  it('finds a node in a list of mappings by its name', () => {
    const source = 'nodes:\n- name: r1\n  bgp.as: xyz\n- name: r2\n';

    expect(locate(source, 'nodes.r1.bgp.as')).toBe('xyz');
    expect(locate(source, 'nodes.r1')).toBe('r1');
    expect(locate(source, 'nodes.r2.device')).toBe('r2');
  });

  it('finds the node netlab keeps of two with the same name', () => {
    expect(
      locate(
        'nodes:\n- name: r1\n  id: 1\n- name: r1\n  id: 2\n',
        'nodes.r1.id',
      ),
    ).toBe('2');
  });

  it('finds a node by its name, not by the groups it is in', () => {
    const source = 'nodes:\n- name: r1\n  group: r2\n- name: r2\n';

    expect(locate(source, 'nodes.r2')).toBe('r2');
    expect(locate(source, 'nodes.r1')).toBe('r1');
  });
});

describe('links', () => {
  const TOPOLOGY = `links:
- r1-r2
- [r2, r3, r8]
- r1:
    ipv4: 10.0.0.1/24
  r2:
  bandwidth: 100
- interfaces:
  - node: r1
    ipv4: 10.0.0.1/24
  - r9
  mtu: 1500
- group: core
  members:
  - r1-r2
  - r2-r9
- lag:
    members: [r1-r2, r1-r7]
`;

  it.each([
    ['links[1]', 'r1-r2'],
    ['links[2]', '[r2, r3, r8]'],
    ['links[3]', 'r1:\n    ipv4: 10.0.0.1/24\n  r2:\n  bandwidth: 100'],
  ])('counts the links from 1, %s', (path, text) => {
    expect(locate(TOPOLOGY, path)).toBe(text);
  });

  it('finds the attributes of a link and of its nodes', () => {
    expect(locate(TOPOLOGY, 'links[3].bandwidth')).toBe('100');
    expect(locate(TOPOLOGY, 'links[3].r1.ipv4')).toBe('10.0.0.1/24');
    expect(locate(TOPOLOGY, 'links[3].r2')).toBe('r2');
    expect(locate(TOPOLOGY, 'links[4].mtu')).toBe('1500');
  });

  it('finds the nodes of a link in its interfaces', () => {
    expect(locate(TOPOLOGY, 'links[4].r1')).toBe('r1');
    expect(locate(TOPOLOGY, 'links[4].r1.ipv4')).toBe('10.0.0.1/24');
    expect(locate(TOPOLOGY, 'links[4].interfaces[2]')).toBe('r9');
    expect(locate(TOPOLOGY, 'links[2].r3')).toBe('r3');
  });

  it('counts the nodes of a list from 1 as interfaces, like netlab names them', () => {
    expect(locate(TOPOLOGY, 'links[2].interfaces.3')).toBe('r8');
    expect(locate(TOPOLOGY, 'links[4].interfaces.2')).toBe('r9');
  });

  it('finds the members of link groups and LAGs', () => {
    expect(locate(TOPOLOGY, 'links[core]')).toBe('core');
    expect(locate(TOPOLOGY, 'links[core][2]')).toBe('r2-r9');
    expect(locate(TOPOLOGY, 'links[6].lag[2]')).toBe('r1-r7');
  });

  it('finds the link if the path goes below it', () => {
    expect(locate(TOPOLOGY, 'links[1].r1')).toBe('r1-r2');
    expect(locate(TOPOLOGY, 'links[3].r5')).toBe(
      'r1:\n    ipv4: 10.0.0.1/24\n  r2:\n  bandwidth: 100',
    );
  });

  it('finds the links if the link is not written', () => {
    expect(locate(TOPOLOGY, 'links[9]')).toBe('links');
  });

  it('finds links in named groups', () => {
    expect(
      locate('links:\n  core:\n  - r1-r2\n  - r2-r4\n', 'links.core[2]'),
    ).toBe('r2-r4');
  });

  it('finds the links of VLANs and VRFs', () => {
    expect(
      locate('vlans:\n  red:\n    links: [r1-r2]\n', 'vlans.red.links[1]'),
    ).toBe('r1-r2');
  });
});

describe('anchors', () => {
  it('finds an alias the path goes through', () => {
    const source = 'base: &base\n  device: frr\nnodes:\n  r1: *base\n';

    expect(locate(source, 'nodes.r1.device')).toBe('*base');
  });

  it('finds the alias a key is merged from', () => {
    const source =
      'base: &base\n  device: frr\nnodes:\n  r1:\n    <<: *base\n    id: 1\n';

    expect(locate(source, 'nodes.r1.device')).toBe('*base');
    expect(locate(source, 'nodes.r1.id')).toBe('1');
    expect(locate(source, 'nodes.r1.mtu')).toBe('r1');
  });

  it('finds a key written next to the merge before the merged one', () => {
    const source =
      'base: &base\n  device: frr\nnodes:\n  r1:\n    <<: [*base]\n    device: eos\n';

    expect(locate(source, 'nodes.r1.device')).toBe('eos');
  });

  it('finds keys in a mapping that merges itself', () => {
    const source = 'base: &base\n  inner:\n    <<: *base\n';

    expect(locate(source, 'base.inner.inner.x')).toBe('*base');
    expect(locate(source, 'base.inner.x')).toBe('inner');
  });
});

describe("netlab's errors", () => {
  it.each([
    ['invalid', ['r2-r5']],
    ['several-errors', ['abc', 'bar', '[1]']],
    ['dotted-keys', ['[1]']],
    ['module', ['r1']],
    ['node-device', ['nosuchdevice']],
    ['node-mention', ['r2']],
    ['top-level', ['bar', 'abc', 'r1']],
    ['vlans', ['abc', 'wrong']],
    ['vrfs', ['notanrd', '1']],
    ['group-members', ['g1']],
    ['group-attributes', ['1', 'g1']],
    ['link-attributes', ['notanip', '1', 'big', '1']],
    ['link-interfaces', ['node: r4', 'r9', 'r8']],
    ['link-group', ['r2-r9']],
    ['lag', ['r1-r7', 'r1-r7']],
    ['warning', ['bar', 'g1']],
  ])('finds the errors of %s', (name, texts) => {
    const source = fixture(`${name}.topology.yml`);
    const output = parseNetlabOutput(fixture(`${name}.netlab-output.txt`));

    expect(
      [...output.errors, ...output.warnings].map(({path}) =>
        path ? locate(source, path) : null,
      ),
    ).toEqual(texts);
  });
});
