import {describe, expect, it} from 'vitest';

import {NetlabFormat} from '@sb/lib/format/netlab/netlab-format';

const format = new NetlabFormat();

const TOPOLOGY = `# A comment that is kept
name: campus
defaults.device: frr

nodes: [r1, r2]
links: [r1-r2]
`;

describe('NetlabFormat', () => {
  describe('reading', () => {
    it('reads the name of a topology', () => {
      expect(format.parse(TOPOLOGY)?.name).toBe('campus');
    });

    it('keeps the text as it is written', () => {
      expect(format.parse(TOPOLOGY)?.toString()).toBe(TOPOLOGY);
    });

    it('reads merge keys like netlab', () => {
      const source = format.parse(
        'defaults: &base\n  name: merged\n<<: *base\nnodes: [r1]\n',
      );

      expect(source?.name).toBe('merged');
    });

    it('rejects text that is not YAML', () => {
      expect(format.read('name: [')).toBeNull();
      expect(format.parse('name: [')).toBeNull();
    });

    it('rejects an empty file', () => {
      expect(format.parse('')).toBeNull();
    });
  });

  describe('checking', () => {
    it('accepts a topology with a name and nothing else', () => {
      expect(format.validate(format.read('name: lab\n')!)).toBeNull();
    });

    it('rejects a topology that is not a mapping', () => {
      expect(format.validate(format.read('- r1\n- r2\n')!)).toMatch(
        /must be a mapping/,
      );
    });

    it('rejects a topology without a name or with a name that is no string', () => {
      expect(format.validate(format.read('nodes: [r1]\n')!)).toBe(
        '/name must be a string',
      );
      expect(format.validate(format.read('name: 123\n')!)).toBe(
        '/name must be a string',
      );
    });

    it('rejects names the server rejects', () => {
      expect(format.validate(format.read('name: -lab\n')!)).toBe(
        '/name must be a valid topology name',
      );
      expect(format.validate(format.read('name: a lab\n')!)).not.toBeNull();
      expect(format.validate(format.read('name: lab-1.v2_x\n')!)).toBeNull();
    });
  });

  describe('renaming', () => {
    it('changes the name and keeps the rest of the file', () => {
      const renamed = format.parse(TOPOLOGY)!.setName('office');

      expect(renamed.name).toBe('office');
      expect(renamed.toString()).toContain('# A comment that is kept');
      expect(renamed.toString()).toContain('defaults.device: frr');
      expect(format.parse(TOPOLOGY)!.name).toBe('campus');
    });

    it('adds a name to a topology without one', () => {
      expect(format.read('nodes: [r1]\n')!.setName('lab').name).toBe('lab');
    });
  });

  describe('nodes', () => {
    it('reads the nodes the topology lists, as a mapping or a list', () => {
      expect(format.parse(TOPOLOGY)!.nodeNames).toEqual(['r1', 'r2']);
      expect(
        format.parse('name: lab\nnodes:\n  r1:\n  r2:\n    device: eos\n')!
          .nodeNames,
      ).toEqual(['r1', 'r2']);
      expect(
        format.parse('name: lab\nnodes:\n- name: r1\n  device: eos\n- r2\n')!
          .nodeNames,
      ).toEqual(['r1', 'r2']);
      expect(format.parse('name: lab\n')!.nodeNames).toEqual([]);
    });

    it('adds a node without attributes and keeps the rest of the file', () => {
      const source = format.parse(
        'name: lab # the name\n\nnodes:\n  r1:\n  r2: null\n\nlinks:\n- r1-r2\n',
      )!;

      expect(source.addNode('r3')!.toString()).toBe(
        'name: lab # the name\n\nnodes:\n  r1:\n  r2: null\n  r3:\n\nlinks:\n- r1-r2\n',
      );
    });

    it('adds a node to a list of nodes as it is written', () => {
      expect(format.parse(TOPOLOGY)!.addNode('r3')!.toString()).toBe(
        TOPOLOGY.replace('[r1, r2]', '[r1, r2, r3]'),
      );
      expect(
        format.parse('name: lab\nnodes: [ r1 ]\n')!.addNode('r2')!.toString(),
      ).toBe('name: lab\nnodes: [ r1, r2 ]\n');
    });

    it('adds the nodes of a topology without any', () => {
      expect(format.parse('name: lab\n')!.addNode('r1')!.toString()).toBe(
        'name: lab\nnodes:\n  r1:\n',
      );
      expect(
        format.parse('name: lab\nnodes:\n')!.addNode('r1')!.nodeNames,
      ).toEqual(['r1']);
    });

    it("doesn't add a node to nodes that are neither a mapping nor a list", () => {
      expect(format.parse('name: lab\nnodes: r1\n')!.addNode('r2')).toBeNull();
      expect(format.read('- r1\n')!.addNode('r2')).toBeNull();
    });
  });

  describe('links', () => {
    it('adds a link as a string, written like the other links', () => {
      const source = format.parse(
        'name: lab\nnodes: [r1, r2]\nlinks:\n- r1-r2\n',
      )!;

      expect(source.connect('r2', 'r1')!.toString()).toBe(
        'name: lab\nnodes: [r1, r2]\nlinks:\n- r1-r2\n- r2-r1\n',
      );
      expect(
        format
          .parse('name: lab\nlinks:\n  - r1-r2\n')!
          .connect('r2', 'r1')!
          .toString(),
      ).toBe('name: lab\nlinks:\n  - r1-r2\n  - r2-r1\n');
    });

    it('adds a link between nodes with dashes in their names as a list', () => {
      expect(format.parse(TOPOLOGY)!.connect('core-1', 'r2')!.toString()).toBe(
        TOPOLOGY.replace('[r1-r2]', '[r1-r2, [core-1, r2]]'),
      );
    });

    it('adds the links of a topology without any', () => {
      expect(
        format
          .parse('name: lab\nnodes: [r1, r2]\n')!
          .connect('r1', 'r2')!
          .toString(),
      ).toBe('name: lab\nnodes: [r1, r2]\nlinks:\n  - r1-r2\n');
    });

    it("doesn't add a link to links that aren't a list", () => {
      expect(
        format.parse('name: lab\nlinks:\n  a: r1-r2\n')!.connect('r1', 'r2'),
      ).toBeNull();
    });
  });

  it('compares topologies by their content, not their formatting', () => {
    const source = format.parse(TOPOLOGY)!;

    expect(source.equals(format.parse(TOPOLOGY)!)).toBe(true);
    expect(source.equals(format.parse(TOPOLOGY + '\n\n')!)).toBe(true);
    expect(source.equals(source.setName('other'))).toBe(false);
  });
});
