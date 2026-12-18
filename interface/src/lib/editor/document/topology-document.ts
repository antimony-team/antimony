import {computed} from 'mobx';

import {BaseDocument} from '@sb/lib/editor/document/base-document';
import {
  DocumentCapabilities,
  DocumentFile,
  FileProblems,
} from '@sb/lib/editor/document/editor-document';
import {NetlabGenerator} from '@sb/lib/editor/document/netlab-generator';
import {DraftStorage} from '@sb/lib/editor/draft-storage';
import {FileBuffer, FileEditSource} from '@sb/lib/editor/file-buffer';
import {GraphDefinition, GraphModel} from '@sb/lib/editor/graph-model';
import {
  AnnotationsFormat,
  serializeAnnotations,
} from '@sb/lib/format/annotations-format';
import {NetlabSource} from '@sb/lib/format/netlab/netlab-source';
import {CollectionStore} from '@sb/lib/stores/collection-store';
import {DeviceStore} from '@sb/lib/stores/device-store';
import {NetlabStore} from '@sb/lib/stores/netlab-store';
import {SchemaStore} from '@sb/lib/stores/schema-store';
import {TopologyStore} from '@sb/lib/stores/topology-store';
import {
  Topology,
  TopologyAnnotations,
  TopologyIconMap,
  TopologyIn,
  TopologyType,
} from '@sb/types/domain/topology';
import {
  TopologyDefinition,
  TopologySource,
} from '@sb/types/domain/topology-definition';
import {Result} from '@sb/types/result';

export const DEFINITION_FILE = 'definition';
export const ANNOTATIONS_FILE = 'annotations';
export const GENERATED_FILE = 'generated';
export const TRANSFORMED_FILE = 'transformed';

/**
 * A topology: its definition and annotations, edited as text or in the graph.
 * Both files are one document, so an edit in the graph that changes both is
 * one change, and saving sends both.
 *
 * The graph of a netlab topology is the containerlab topology netlab
 * generated from it, which the document shows as a read-only file. The graph
 * only edits its layout.
 */
export class TopologyDocument extends BaseDocument {
  public readonly id: string;
  public readonly topologyId: string;
  public readonly type: TopologyType;
  public readonly icon: string;
  public readonly graph: GraphModel;
  public readonly files: readonly DocumentFile[];

  // Generates the graph of a netlab topology, null for other topologies
  public readonly netlab: NetlabGenerator | null;

  private readonly topologyStore: TopologyStore;
  private readonly collectionStore: CollectionStore;
  private readonly definition: FileBuffer<TopologySource>;
  private readonly annotations: FileBuffer<TopologyAnnotations>;

  constructor(
    topology: Topology,
    topologyStore: TopologyStore,
    netlabStore: NetlabStore,
    collectionStore: CollectionStore,
    deviceStore: DeviceStore,
    schemaStore: SchemaStore,
    drafts: DraftStorage,
  ) {
    super(drafts);

    this.id = topology.id;
    this.topologyId = topology.id;
    this.type = topology.type;
    this.icon = TopologyIconMap[topology.type];
    this.topologyStore = topologyStore;
    this.collectionStore = collectionStore;

    const isNetlab = topology.type === TopologyType.Netlab;
    const format = topologyStore.formatOf(topology.type);
    let definition!: FileBuffer<TopologySource>;
    let annotations!: FileBuffer<TopologyAnnotations>;

    // The netlab generator needs the buffers, which are set up after the files
    const netlab = () => this.netlab;
    const fileName = isNetlab
      ? () => 'topology.yml'
      : () => `${this.title}.clab.yml`;

    const files = [
      topologyFile({
        id: DEFINITION_FILE,
        label: 'Topology',
        fileName,
        downloadName: () =>
          `${this.subtitle}_${this.title}.${isNetlab ? 'yml' : 'yaml'}`,
        icon: 'notes',
        language: 'yaml',
        // netlab topologies can only be checked by netlab
        validation: isNetlab ? null : {kind: 'schema', schema: 'containerlab'},
        fileLinks: !isNetlab,
        buffer: () => definition,
        problems: () => netlab()?.problems ?? null,
      }),
      topologyFile({
        id: ANNOTATIONS_FILE,
        label: 'Annotations',
        fileName: () => `${fileName()}.annotations.json`,
        downloadName: () => `${this.subtitle}_${this.title}.annotations.json`,
        icon: 'data_object',
        language: 'json',
        validation: {kind: 'schema', schema: 'annotations'},
        fileLinks: false,
        buffer: () => annotations,
      }),
    ];
    if (isNetlab) {
      files.push(
        generatedFile(netlab, {
          id: GENERATED_FILE,
          label: 'containerlab topology',
          fileName: 'topology.clab.yaml',
          icon: 'notes',
          language: 'yaml',
          buffer: generator => generator.generatedFile,
        }),
        generatedFile(netlab, {
          id: TRANSFORMED_FILE,
          label: 'netlab topology',
          fileName: 'netlab.json',
          icon: 'data_object',
          language: 'json',
          buffer: generator => generator.transformedFile,
        }),
      );
    }
    this.files = files;

    this.init((saved, start) => {
      definition = new FileBuffer(
        saved[DEFINITION_FILE],
        start[DEFINITION_FILE],
        // The format of the topology reads and writes its definition
        format,
      );
      annotations = new FileBuffer(
        saved[ANNOTATIONS_FILE],
        start[ANNOTATIONS_FILE],
        new AnnotationsFormat(() => schemaStore.annotationsValidator),
      );

      return new Map<string, FileBuffer<unknown>>([
        [DEFINITION_FILE, definition],
        [ANNOTATIONS_FILE, annotations],
      ]);
    });

    this.definition = definition;
    this.annotations = annotations;

    this.netlab = isNetlab
      ? new NetlabGenerator({
          topologyId: topology.id,
          store: netlabStore,
          definition,
          hasFiles: () =>
            (topologyStore.lookup.get(topology.id)?.bindFiles.length ?? 0) > 0,
        })
      : null;
    if (this.netlab) {
      const generator = this.netlab;
      this.disposers.push(() => generator.dispose());
    }

    const graphDefinition: GraphDefinition = this.netlab
      ? {
          kind: 'generated',
          value: () => netlab()?.output?.graph ?? null,
          source: definition as FileBuffer<NetlabSource>,
          isTopologyNode: nodeName =>
            !!netlab()?.output?.topology.nodes.has(nodeName),
        }
      : {
          kind: 'file',
          // containerlab topologies are read as graph definitions by their format
          buffer: definition as FileBuffer<TopologyDefinition>,
        };

    this.graph = new GraphModel({
      definition: graphDefinition,
      annotations,
      capabilities: format.capabilities,
      edit: (change, mergeKey) => this.edit(change, mergeKey),
      isReadOnly: () => this.capabilities.readOnly,
      savedTopology: () => this.savedTopology,
      devices: deviceStore,
    });
  }

  @computed
  public get title(): string {
    return (
      this.definition.value?.name ?? this.savedTopology?.definition.name ?? ''
    );
  }

  @computed
  public get subtitle(): string {
    const collectionId = this.savedTopology?.collectionId;
    if (!collectionId) return '';

    return this.collectionStore.lookup.get(collectionId)?.name ?? '';
  }

  @computed
  public get capabilities(): DocumentCapabilities {
    const topology = this.savedTopology;

    return {
      views: ['split', 'code', 'graph'],
      sync: true,
      deploy:
        !!topology && this.collectionStore.canDeployIn(topology.collectionId),
      readOnly: !topology || !this.topologyStore.canEdit(topology),
    };
  }

  /**
   * Follows a rename that was saved somewhere else, e.g. in the topology dialog.
   * Unsaved changes are kept and get the new name as well, unless the text
   * isn't valid right now, then it's kept as it's written.
   */
  public applyRename(name: string) {
    if (!this.hasConflict) return;

    // The value is the last valid text, which may be older than the text
    this.definition.parse();
    const definition = this.definition.isValid ? this.definition.value : null;
    if (definition) {
      this.definition.setValue(definition.setName(name), FileEditSource.System);
    }

    this.keepChanges();
  }

  // The topology as the store holds it, the saved version
  @computed
  public get savedTopology(): Topology | undefined {
    return this.topologyStore.lookup.get(this.topologyId);
  }

  protected storedTexts(): Record<string, string> | null {
    const topology = this.savedTopology;
    if (!topology) return null;

    return {
      [DEFINITION_FILE]: topology.definition.toString(),
      [ANNOTATIONS_FILE]: serializeAnnotations(topology.annotations),
    };
  }

  protected async send(): Promise<Result<unknown>> {
    this.graph.completeLayout();

    // The text is sent as it's written, the annotations only if they changed
    const body: Partial<TopologyIn> = {definition: this.definition.text};
    if (this.annotations.isEdited) body.annotations = this.annotations.text;

    return this.topologyStore.update(this.topologyId, body);
  }
}

function topologyFile(options: {
  id: string;
  label: string;
  fileName: () => string;
  downloadName: () => string;
  icon: string;
  language: string;
  validation: DocumentFile['validation'];
  fileLinks: boolean;
  buffer: () => FileBuffer<unknown>;
  problems?: () => FileProblems | null;
}): DocumentFile {
  return {
    id: options.id,
    label: options.label,
    icon: options.icon,
    group: null,
    language: options.language,
    validation: options.validation,
    fileLinks: options.fileLinks,
    editable: true,
    state: 'ready',
    unavailableReason: null,
    get fileName() {
      return options.fileName();
    },
    get downloadName() {
      return options.downloadName();
    },
    get buffer() {
      return options.buffer();
    },
    get problems() {
      return options.problems?.() ?? null;
    },
  };
}

// A file netlab generated, read-only and only there once netlab generated it
function generatedFile(
  netlab: () => NetlabGenerator | null,
  options: {
    id: string;
    label: string;
    fileName: string;
    icon: string;
    language: string;
    buffer: (generator: NetlabGenerator) => FileBuffer<string>;
  },
): DocumentFile {
  const state = () => {
    const generator = netlab();
    if (generator?.output) return 'ready';

    return !generator || generator.isLoading ? 'loading' : 'unavailable';
  };

  return {
    id: options.id,
    label: options.label,
    icon: options.icon,
    group: 'Generated by netlab',
    language: options.language,
    validation: null,
    fileLinks: false,
    editable: false,
    fileName: options.fileName,
    downloadName: options.fileName,
    problems: null,
    get state() {
      return state();
    },
    get unavailableReason() {
      return state() === 'unavailable'
        ? "netlab hasn't generated this topology yet."
        : null;
    },
    get buffer() {
      const generator = netlab();
      return state() === 'ready' && generator
        ? options.buffer(generator)
        : null;
    },
  };
}
