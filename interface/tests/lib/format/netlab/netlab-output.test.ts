import {readFileSync} from 'node:fs';
import path from 'node:path';
import {describe, expect, it} from 'vitest';

import {parseNetlabOutput} from '@sb/lib/format/netlab/netlab-output';

function fixture(name: string): string {
  return readFileSync(
    path.join(import.meta.dirname, 'fixtures', `${name}.netlab-output.txt`),
    'utf8',
  );
}

const STOPPED = {
  category: 'FatalError',
  module: 'netlab',
  message: 'Cannot proceed beyond this point due to errors, exiting',
  path: null,
};

describe('parsing', () => {
  it('reads the file, the error with its hints and the fatal error', () => {
    expect(parseNetlabOutput(fixture('invalid'))).toEqual({
      file: 'bad.yml',
      errors: [
        {
          category: 'IncorrectValue',
          module: 'links',
          message:
            'Link string r2-r5 in links[2] refers to an unknown node r5\n' +
            'See also: https://netlab.tools/links/#link-formats',
          path: 'links[2]',
        },
      ],
      warnings: [],
      fatal: STOPPED,
    });
  });

  it('reads several errors', () => {
    const output = parseNetlabOutput(fixture('several-errors'));

    expect(
      output.errors.map(({category, module}) => [category, module]),
    ).toEqual([
      ['IncorrectType', 'bgp'],
      ['IncorrectAttr', 'nodes'],
      ['IncorrectType', 'ospf'],
    ]);
    expect(output.errors[1].message).toBe(
      "Invalid node attribute 'foo' found in nodes.r1\n" +
        "use 'netlab show attributes node' to display valid attributes\n" +
        'See also: https://netlab.tools/nodes/#node-attributes',
    );
    expect(output.fatal).toEqual(STOPPED);
  });

  it('reads warnings apart from the errors', () => {
    const output = parseNetlabOutput(fixture('warning'));

    expect(output.warnings).toEqual([
      {
        category: 'Warning',
        module: 'groups',
        message:
          'Group g1 uses an obsolete attribute node_data. Migrate node parameters into group definition\n' +
          'Set defaults.warnings.groups.node_data to False to hide this warning\n' +
          'See also: https://netlab.tools/groups/#groups-object-data',
        path: 'groups.g1',
      },
    ]);
    expect(output.errors.map(error => error.path)).toEqual(['links[1].r1.foo']);
  });

  it('reads errors netlab reports before it knows the file', () => {
    const output = parseNetlabOutput(fixture('node-list'));

    expect(output.file).toBeNull();
    expect(output.errors.map(error => error.message)).toEqual([
      "Node is missing a \"name\" attribute: {'device': 'frr'}\nSee also: nodes/#topo-nodes",
      'Nodes in a list of nodes must be specified as names or dictionaries, found 42',
    ]);
    expect(output.fatal).toEqual(STOPPED);
  });

  it('keeps the hints of the fatal error', () => {
    const output = parseNetlabOutput(fixture('yaml-error'));

    expect(output.errors).toEqual([]);
    expect(output.fatal?.message).toBe(
      'Cannot read YAML from /srv/lab/topology.yml\n' +
        'while parsing a block mapping\n' +
        '  in "/srv/lab/topology.yml",\n' +
        'line 3, column 3\n' +
        "expected <block end>, but found '-'\n" +
        '  in "/srv/lab/topology.yml",\n' +
        'line 5, column 3',
    );
  });

  it('reads the fatal error of a module', () => {
    expect(
      parseNetlabOutput(
        'Fatal error in topology: The "includes" topology element shall not be used',
      ).fatal,
    ).toEqual({
      category: 'FatalError',
      module: 'topology',
      message: 'The "includes" topology element shall not be used',
      path: null,
    });
  });

  it('reads the indented lines of a wrapped hint', () => {
    const output = parseNetlabOutput(
      'MissingValue in vlan: VLAN red has no ID\n' +
        '... A VLAN needs an ID, either set in the VLAN or\n' +
        '    assigned from the VLAN ID pool',
    );

    expect(output.errors[0].message).toBe(
      'VLAN red has no ID\n' +
        'A VLAN needs an ID, either set in the VLAN or\n' +
        'assigned from the VLAN ID pool',
    );
  });

  it('reads errors of other categories and modules with dots', () => {
    expect(
      parseNetlabOutput('AttributeError in node.clone: Cannot clone node r1')
        .errors,
    ).toEqual([
      {
        category: 'AttributeError',
        module: 'node.clone',
        message: 'Cannot clone node r1',
        path: 'nodes.r1',
      },
    ]);
  });

  it('skips the lines that are not errors and the hints after them', () => {
    const output = parseNetlabOutput(
      [
        'Traceback (most recent call last):',
        '... not a hint',
        'clab: [INFO] Creating the lab',
        'IncorrectValue in links: Link string r1-r9 in links[1] refers to an unknown node r9',
        '',
        '... not a hint either',
      ].join('\n'),
    );

    expect(output.errors.map(error => error.message)).toEqual([
      'Link string r1-r9 in links[1] refers to an unknown node r9',
    ]);
  });

  it('removes colours and carriage returns', () => {
    const output = parseNetlabOutput(
      '\x1b[31mErrors encountered while processing topology.yml\x1b[0m\r\n' +
        "IncorrectType in nodes: \x1b[1mattribute \x1b[0m'nodes.r1.mtu' must be an integer, found str\r\n" +
        '... \x1b]8;;https://netlab.tools\x1b\\docs\x1b]8;;\x1b\\\r\n',
    );

    expect(output.file).toBe('topology.yml');
    expect(output.errors).toEqual([
      {
        category: 'IncorrectType',
        module: 'nodes',
        message: "attribute 'nodes.r1.mtu' must be an integer, found str\ndocs",
        path: 'nodes.r1.mtu',
      },
    ]);
  });

  it('reads an empty output', () => {
    expect(parseNetlabOutput('')).toEqual({
      file: null,
      errors: [],
      warnings: [],
      fatal: null,
    });
  });
});

describe('paths', () => {
  function pathOf(message: string): string | null {
    return parseNetlabOutput(`IncorrectValue in test: ${message}`).errors[0]
      .path;
  }

  it.each([
    [
      "attribute 'nodes.r1.bgp.as' must be an integer, found str",
      'nodes.r1.bgp.as',
    ],
    ["Mandatory attribute 'nodes.r1.bgp.as' is missing", 'nodes.r1.bgp.as'],
    ["attribute 'links[2].r1.ipv4' must be IPv4 address", 'links[2].r1.ipv4'],
    ["Invalid node attribute 'foo' found in nodes.r1", 'nodes.r1.foo'],
    ["Incorrect link attribute 'foo' in links[2]", 'links[2].foo'],
    [
      "Attribute 'ospf' used in nodes.r1 requires module ospf which is not enabled in nodes.r1",
      'nodes.r1.ospf',
    ],
    [
      'attribute vlans.blue.mode has invalid value(s): wrong',
      'vlans.blue.mode',
    ],
    ['attribute module has invalid value(s): nosuchmodule', 'module'],
  ])('finds the attribute in %j', (message, path) => {
    expect(pathOf(message)).toBe(path);
  });

  it.each([
    ['Link string r2-r5 in links[2] refers to an unknown node r5', 'links[2]'],
    [
      'Link string r2-r4 in links.core[2] refers to an unknown node r4',
      'links.core[2]',
    ],
    [
      'Link string r2-r9 in links[core][2] refers to an unknown node r9',
      'links[core][2]',
    ],
    [
      'Link links[1].lag[2] in LAG {} must have exactly 2 nodes',
      'links[1].lag[2]',
    ],
    [
      'Interface data links[3].interfaces[2] refers to an unknown node r4',
      'links[3].interfaces[2]',
    ],
    [
      'Interface links[3].interfaces.3 refers to an unknown node r9',
      'links[3].interfaces.3',
    ],
    [
      'Cannot validate attributes in nodes.r1.bgp -- that should have been a dictionary',
      'nodes.r1.bgp',
    ],
  ])('finds the path in %j', (message, path) => {
    expect(pathOf(message)).toBe(path);
  });

  it('takes the most specific path', () => {
    expect(
      pathOf(
        'nodes.r1.bgp uses an attribute from module bgp which is not enabled in nodes.r1',
      ),
    ).toBe('nodes.r1.bgp');
    expect(
      pathOf("Invalid vrf attribute 'foo' found in nodes.r1.vrfs.blue"),
    ).toBe('nodes.r1.vrfs.blue.foo');
  });

  it('prefers a path to the node a message mentions', () => {
    expect(
      pathOf(
        'VLAN red used by node r1 on links[2] is not used by any other node on that link',
      ),
    ).toBe('links[2]');
  });

  it('leaves out the topology netlab starts some paths with', () => {
    expect(pathOf("Invalid topology attribute 'foo' found in topology")).toBe(
      'foo',
    );
    expect(
      pathOf(
        'topology.groups.g1 uses an attribute from module bgp which is not enabled in topology',
      ),
    ).toBe('groups.g1');
    expect(
      pathOf("Invalid node_group attribute 'foo' found in topology.groups.g1"),
    ).toBe('groups.g1.foo');
  });

  it.each([
    ['Duplicate static node ID 5 on node r2', 'nodes.r2'],
    ['Device frr (node r1) cannot have IPv6 addresses', 'nodes.r1'],
    ['Node r1 has overlapping interface name eth1', 'nodes.r1'],
    [
      'Node MTU 1000 on node spine-1 is lower than the minimum MTU',
      'nodes.spine-1',
    ],
    ['Node name r_1 cannot be used with clab provider', 'nodes.r_1'],
    ['Cannot add node r1 to non-node group g1', 'nodes.r1'],
    ['Member r9 of group g1 is not a valid node or group name', 'groups.g1'],
  ])('finds the node or group in %j', (message, path) => {
    expect(pathOf(message)).toBe(path);
  });

  it.each([
    "Node is missing a \"name\" attribute: {'device': 'frr'}",
    'Nodes in a list of nodes must be specified as names or dictionaries, found 42',
    'Duplicate section in YAML file: r1',
    'Cannot read YAML from topology.yml',
    'Cannot parse ipv4 prefix 10.1.0.0/33',
    'attribute must be valid node name (found r9)',
    'Cannot proceed beyond this point due to errors, exiting',
  ])('finds no path in %j', message => {
    expect(pathOf(message)).toBeNull();
  });
});
