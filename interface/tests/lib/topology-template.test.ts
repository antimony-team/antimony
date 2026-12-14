import {describe, expect, it} from 'vitest';

import {ContainerlabFormat} from '@sb/lib/format/containerlab/containerlab-format';
import {NetlabFormat} from '@sb/lib/format/netlab/netlab-format';
import {createTopologyTemplate} from '@sb/lib/topology-template';
import {TopologyType} from '@sb/types/domain/topology';

describe('createTopologyTemplate', () => {
  it('connects two SR Linux nodes in a topology with the given name', () => {
    const {definition} = createTopologyTemplate('my-lab');
    const topology = new ContainerlabFormat(() => null).read(definition!);

    expect(topology?.name).toBe('my-lab');
    expect(topology?.nodeNames).toEqual(['srl1', 'srl2']);
    expect(topology?.nodes.get('srl1')?.device).toBe('nokia_srlinux');
    expect(topology?.links.map(link => link.endpoints)).toEqual([
      [
        {node: 'srl1', interface: 'e1-1'},
        {node: 'srl2', interface: 'e1-1'},
      ],
    ]);
  });

  it('places both nodes as routers', () => {
    const {annotations} = createTopologyTemplate('lab');

    expect(JSON.parse(annotations!)).toEqual({
      nodeAnnotations: [
        {id: 'srl1', position: {x: -100, y: 0}, icon: 'router'},
        {id: 'srl2', position: {x: 100, y: -160}, icon: 'router'},
      ],
    });
  });

  it('quotes names that YAML would read otherwise', () => {
    const {definition} = createTopologyTemplate('123');

    expect(new ContainerlabFormat(() => null).read(definition!)?.name).toBe(
      '123',
    );
  });

  describe('netlab', () => {
    const format = new NetlabFormat();

    it('connects two FRR routers in a valid netlab topology', () => {
      const {definition} = createTopologyTemplate(
        'my-lab',
        TopologyType.Netlab,
      );
      const source = format.parse(definition!);

      expect(source?.name).toBe('my-lab');
      expect(source?.document.toJS()).toEqual({
        name: 'my-lab',
        'defaults.device': 'frr',
        nodes: {r1: null, r2: null},
        links: ['r1-r2'],
      });
    });

    it('places both routers', () => {
      const {annotations} = createTopologyTemplate('lab', TopologyType.Netlab);

      expect(
        JSON.parse(annotations!).nodeAnnotations.map(
          (annotation: {id: string}) => annotation.id,
        ),
      ).toEqual(['r1', 'r2']);
    });

    it('quotes names that YAML would read otherwise', () => {
      const {definition} = createTopologyTemplate('123', TopologyType.Netlab);

      expect(format.parse(definition!)?.name).toBe('123');
    });
  });
});
