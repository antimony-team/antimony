import {action, observable} from 'mobx';

import {NetlabTopology} from '@sb/lib/format/netlab/netlab-topology';
import {DataBinder} from '@sb/lib/stores/data-binder/data-binder';
import {TopologyStore} from '@sb/lib/stores/topology-store';
import {NetlabGenerateOut} from '@sb/types/domain/topology';
import {TopologyDefinition} from '@sb/types/domain/topology-definition';
import {ErrorCodes} from '@sb/types/error-codes';
import {ErrorResult, Result} from '@sb/types/result';
import {FetchState} from '@sb/types/types';

// What netlab last generated from a topology
export interface NetlabOutput {
  // The definition netlab generated from
  originalDefinition: string;

  // The containerlab topology as netlab wrote it
  clabTopology: string;

  // netlab's transformed topology as JSON, the netlab.json netlab wrote without the paths of its input files
  netlabTopology: string;

  // The nodes and links of the containerlab topology, null if it isn't YAML
  graph: TopologyDefinition | null;

  topology: NetlabTopology;
  generatedAt: Date;
}

// A generation that failed
export interface NetlabFailure {
  error: ErrorResult;

  // Whether the message is netlab's output, otherwise it's the server's
  isNetlabOutput: boolean;

  // The saved definition netlab failed on
  definition: string;
}

/**
 * What netlab generated from one topology, and the state of generating it.
 * A failed generation keeps the output from before, like the server does.
 */
export class NetlabGeneration {
  @observable.ref accessor output: NetlabOutput | null = null;
  @observable accessor fetchState: FetchState = FetchState.Pending;
  @observable accessor isGenerating: boolean = false;
  @observable.ref accessor failure: NetlabFailure | null = null;
}

/**
 * The output netlab generates from netlab topologies on the server. It's
 * fetched for the topologies that are opened, and kept in memory until the
 * page is reloaded.
 */
export class NetlabStore {
  private readonly dataBinder: DataBinder;
  private readonly topologyStore: TopologyStore;
  private readonly generations = new Map<string, NetlabGeneration>();

  constructor(dataBinder: DataBinder, topologyStore: TopologyStore) {
    this.dataBinder = dataBinder;
    this.topologyStore = topologyStore;
  }

  public generationOf(topologyId: string): NetlabGeneration {
    let generation = this.generations.get(topologyId);

    if (!generation) {
      generation = new NetlabGeneration();
      this.generations.set(topologyId, generation);
    }

    return generation;
  }

  // Fetches the output netlab last generated, the server has none until netlab ran once or after it was deleted
  public async fetch(topologyId: string) {
    const generation = this.generationOf(topologyId);
    const response = await this.dataBinder.get<NetlabGenerateOut | null>(
      outputPath(topologyId),
    );

    action(() => {
      if (response.isErr()) {
        generation.fetchState = FetchState.Error;
        return;
      }

      generation.fetchState = FetchState.Done;
      const output = response.data.payload;
      generation.output = output ? this.readOutput(output) : null;
    })();
  }

  /**
   * Runs netlab on the saved definition of a topology. If it fails, the output
   * from before is kept and the failure is returned.
   */
  public async generate(topologyId: string): Promise<Result<void>> {
    const generation = this.generationOf(topologyId);
    const definition =
      this.topologyStore.lookup.get(topologyId)?.definition.toString() ?? '';

    action(() => (generation.isGenerating = true))();

    const response = await this.dataBinder.post<void, NetlabGenerateOut>(
      outputPath(topologyId),
      undefined,
    );

    return action(() => {
      generation.isGenerating = false;

      if (response.isErr()) {
        generation.failure = {
          error: response.error,
          isNetlabOutput:
            response.error.code === ErrorCodes.ErrorNetlabCreateFailed,
          definition,
        };
        return Result.createErr(response.error);
      }

      generation.fetchState = FetchState.Done;
      generation.failure = null;
      generation.output = this.readOutput(response.data.payload);
      return Result.createOk(undefined);
    })();
  }

  /**
   * Deletes what netlab generated from a topology, the next generation runs
   * netlab again. The last failure goes with it.
   */
  public async delete(topologyId: string): Promise<Result<void>> {
    const response = await this.dataBinder.delete<void>(outputPath(topologyId));
    if (response.isErr()) return Result.createErr(response.error);

    const generation = this.generationOf(topologyId);
    action(() => {
      generation.fetchState = FetchState.Done;
      generation.output = null;
      generation.failure = null;
    })();
    return Result.createOk(undefined);
  }

  private readOutput(output: NetlabGenerateOut): NetlabOutput {
    return {
      originalDefinition: output.originalDefinition,
      clabTopology: output.generatedClabTopology,
      netlabTopology: JSON.stringify(output.generatedNetlabTopology, null, 2),
      graph: this.topologyStore.readGeneratedTopology(
        output.generatedClabTopology,
      ),
      topology: NetlabTopology.read(output.generatedNetlabTopology),
      generatedAt: new Date(output.generatedAt),
    };
  }
}

function outputPath(topologyId: string) {
  return `/topologies/${topologyId}/netlab/generated`;
}
