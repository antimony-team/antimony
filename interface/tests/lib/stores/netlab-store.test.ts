import {runInAction} from 'mobx';
import {beforeEach, describe, expect, it} from 'vitest';

import {DataBinder} from '@sb/lib/stores/data-binder/data-binder';
import {NetlabStore} from '@sb/lib/stores/netlab-store';
import {TopologyStore} from '@sb/lib/stores/topology-store';
import {ErrorCodes} from '@sb/types/error-codes';
import {Result} from '@sb/types/result';
import {FetchState} from '@sb/types/types';

import {
  createNetlabTopology,
  FakeNetlabBinder,
  FakeTopologyStore,
  NETLAB_TOPOLOGY,
  netlabOutput,
} from '../editor/fakes';

const NETLAB_ERROR = `Errors encountered while processing topology.yml
IncorrectValue in links: Link string r2-r5 in links[2] refers to an unknown node r5
Fatal error in netlab: Cannot proceed beyond this point due to errors, exiting
`;

describe('NetlabStore', () => {
  let binder: FakeNetlabBinder;
  let store: NetlabStore;

  beforeEach(() => {
    binder = new FakeNetlabBinder();

    const topologyStore = new FakeTopologyStore();
    runInAction(() =>
      topologyStore.lookup.set('topology-id', createNetlabTopology()),
    );

    store = new NetlabStore(
      binder as unknown as DataBinder,
      topologyStore as unknown as TopologyStore,
    );
  });

  describe('fetching', () => {
    it('has no output until netlab generated the topology', async () => {
      await store.fetch('topology-id');

      const generation = store.generationOf('topology-id');
      expect(binder.requests).toEqual([
        'GET /topologies/topology-id/netlab/generated',
      ]);
      expect(generation.fetchState).toBe(FetchState.Done);
      expect(generation.output).toBeNull();
    });

    it('reads what netlab generated', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');

      const output = store.generationOf('topology-id').output!;
      expect(output.originalDefinition).toBe(NETLAB_TOPOLOGY);
      expect(output.generatedAt).toEqual(new Date('2026-12-13T16:00:00Z'));
      expect(output.topology.version).toBe('26.12');
      expect(output.topology.nodes.get('r1')?.mgmt.ipv4).toBe(
        '192.168.121.101',
      );
    });

    it('reads the generated containerlab topology, which the schema would reject', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');

      const graph = store.generationOf('topology-id').output!.graph!;
      expect(graph.nodeNames).toEqual(['r1', 'r2', 'r3', 'h1', 'topology_4']);
      expect(graph.nodes.get('topology_4')?.device).toBe('bridge');
    });

    it('forgets an output the server no longer has', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');

      binder.output = null;
      await store.fetch('topology-id');

      expect(store.generationOf('topology-id').output).toBeNull();
    });

    it('marks the output as failed to load if the request fails', async () => {
      binder.get = async () => Result.createErr({code: 500, message: 'Down'});
      await store.fetch('topology-id');

      expect(store.generationOf('topology-id').fetchState).toBe(
        FetchState.Error,
      );
    });
  });

  describe('generating', () => {
    it('replaces the output with what netlab generated', async () => {
      binder.generateResult = Result.createOk(netlabOutput('name: new\n'));

      const result = await store.generate('topology-id');

      const generation = store.generationOf('topology-id');
      expect(result.isOk()).toBe(true);
      expect(binder.requests).toEqual([
        'POST /topologies/topology-id/netlab/generated',
      ]);
      expect(generation.output?.originalDefinition).toBe('name: new\n');
      expect(generation.isGenerating).toBe(false);
    });

    it('is generating until the server answers', async () => {
      binder.generateResult = Result.createOk(netlabOutput());

      const generating = store.generate('topology-id');
      expect(store.generationOf('topology-id').isGenerating).toBe(true);

      await generating;
      expect(store.generationOf('topology-id').isGenerating).toBe(false);
    });

    it('keeps the last output when netlab fails, with netlab output and the saved definition', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');
      binder.generateResult = Result.createErr({
        code: ErrorCodes.ErrorNetlabCreateFailed,
        message: NETLAB_ERROR,
      });

      const result = await store.generate('topology-id');

      const generation = store.generationOf('topology-id');
      expect(result.isErr()).toBe(true);
      expect(generation.output?.originalDefinition).toBe(NETLAB_TOPOLOGY);
      expect(generation.failure).toEqual({
        error: {
          code: ErrorCodes.ErrorNetlabCreateFailed,
          message: NETLAB_ERROR,
        },
        isNetlabOutput: true,
        definition: NETLAB_TOPOLOGY,
      });
    });

    it("tells netlab's output from the server's other errors", async () => {
      binder.generateResult = Result.createErr({
        code: ErrorCodes.ErrorUnsafeTopology,
        message: 'Unsafe',
      });

      await store.generate('topology-id');

      expect(store.generationOf('topology-id').failure?.isNetlabOutput).toBe(
        false,
      );
    });

    it('clears the failure once netlab generates the topology again', async () => {
      binder.generateResult = Result.createErr({
        code: ErrorCodes.ErrorNetlabCreateFailed,
        message: NETLAB_ERROR,
      });
      await store.generate('topology-id');

      binder.generateResult = Result.createOk(netlabOutput());
      await store.generate('topology-id');

      expect(store.generationOf('topology-id').failure).toBeNull();
    });
  });

  describe('deleting', () => {
    it('deletes the output and the last failure', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');
      binder.generateResult = Result.createErr({
        code: ErrorCodes.ErrorNetlabCreateFailed,
        message: NETLAB_ERROR,
      });
      await store.generate('topology-id');

      const result = await store.delete('topology-id');

      const generation = store.generationOf('topology-id');
      expect(result.isOk()).toBe(true);
      expect(binder.requests).toContain(
        'DELETE /topologies/topology-id/netlab/generated',
      );
      expect(generation.output).toBeNull();
      expect(generation.failure).toBeNull();
    });

    it('keeps the output if the server refuses', async () => {
      binder.output = netlabOutput();
      await store.fetch('topology-id');
      binder.delete = async () =>
        Result.createErr({code: 403, message: 'Denied'});

      const result = await store.delete('topology-id');

      expect(result.isErr()).toBe(true);
      expect(store.generationOf('topology-id').output).not.toBeNull();
    });
  });
});
