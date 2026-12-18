import {computed, IReactionDisposer, reaction} from 'mobx';
import {parseDocument} from 'yaml';

import {FileProblems} from '@sb/lib/editor/document/editor-document';
import {FileBuffer} from '@sb/lib/editor/file-buffer';
import {locateNetlabPath} from '@sb/lib/format/netlab/netlab-locator';
import {
  NetlabError,
  parseNetlabOutput,
} from '@sb/lib/format/netlab/netlab-output';
import {PlainTextFormat} from '@sb/lib/format/plain-text-format';
import {
  NetlabFailure,
  NetlabGeneration,
  NetlabOutput,
  NetlabStore,
} from '@sb/lib/stores/netlab-store';
import {TopologySource} from '@sb/types/domain/topology-definition';
import {Result} from '@sb/types/result';
import {FetchState} from '@sb/types/types';

/**
 * The netlab part of the document of a netlab topology: what netlab last
 * generated from the topology, and generating it again. netlab runs on the
 * saved topology.
 */
export class NetlabGenerator {
  // The containerlab topology netlab generated, shown read-only
  public readonly generatedFile: FileBuffer<string>;

  // netlab's transformed topology, shown read-only
  public readonly transformedFile: FileBuffer<string>;

  private readonly topologyId: string;
  private readonly store: NetlabStore;
  private readonly definition: FileBuffer<TopologySource>;
  private readonly hasFiles: () => boolean;
  private readonly disposers: IReactionDisposer[] = [];

  constructor(options: {
    topologyId: string;
    store: NetlabStore;
    definition: FileBuffer<TopologySource>;

    // Whether the topology has files next to topology.yml, netlab reads them too
    hasFiles: () => boolean;
  }) {
    this.topologyId = options.topologyId;
    this.store = options.store;
    this.definition = options.definition;
    this.hasFiles = options.hasFiles;

    this.generatedFile = this.outputFile(output => output.clabTopology);
    this.transformedFile = this.outputFile(output => output.netlabTopology);

    // The output can change on the server while the topology isn't open
    void this.store.fetch(this.topologyId);
  }

  public get generation(): NetlabGeneration {
    return this.store.generationOf(this.topologyId);
  }

  public get output(): NetlabOutput | null {
    return this.generation.output;
  }

  public get failure(): NetlabFailure | null {
    return this.generation.failure;
  }

  public get isGenerating(): boolean {
    return this.generation.isGenerating;
  }

  // Whether the output isn't known yet
  public get isLoading(): boolean {
    return !this.output && this.generation.fetchState === FetchState.Pending;
  }

  // Whether the topology has changes netlab doesn't see, as it runs on the saved topology
  public get isUnsaved(): boolean {
    return this.definition.isEdited;
  }

  // Whether the topology changed since netlab generated the output, saved or not
  @computed
  public get isOutdated(): boolean {
    return (
      !!this.output && this.definition.text !== this.output.originalDefinition
    );
  }

  /**
   * Whether the output is of the topology as it is, so generating again has
   * nothing new to generate from. The output doesn't say which version of the
   * topology's files netlab read, so a topology with files never is.
   */
  public get isUpToDate(): boolean {
    return !!this.output && !this.isOutdated && !this.hasFiles();
  }

  // The errors netlab reported when it failed last
  @computed
  public get errors(): readonly NetlabError[] {
    const failure = this.failure;
    if (!failure?.isNetlabOutput) return [];

    return parseNetlabOutput(failure.error.message).errors;
  }

  // The errors at the places of the topology they name, in the text netlab failed on
  @computed
  public get problems(): FileProblems | null {
    const failure = this.failure;
    if (!failure || this.errors.length === 0) return null;

    const document = parseDocument(failure.definition, {merge: true});
    const items = this.errors.flatMap(error => {
      const range = error.path ? locateNetlabPath(document, error.path) : null;
      if (!range) return [];

      return [
        {
          ...range,
          message: error.message,
          source: 'netlab',
          code: error.category,
        },
      ];
    });

    return items.length > 0 ? {text: failure.definition, items} : null;
  }

  // Runs netlab on the saved topology, its failure is kept in the generation
  public generate(): Promise<Result<void>> {
    return this.store.generate(this.topologyId);
  }

  public dispose() {
    this.disposers.forEach(dispose => dispose());
    this.generatedFile.dispose();
    this.transformedFile.dispose();
  }

  // A buffer with a part of the output, it follows the output
  private outputFile(
    read: (output: NetlabOutput) => string,
  ): FileBuffer<string> {
    const text = () => (this.output ? read(this.output) : '');
    const buffer = new FileBuffer(text(), text(), new PlainTextFormat());
    this.disposers.push(reaction(text, value => buffer.reset(value)));
    return buffer;
  }
}
