import {action, observable, runInAction} from 'mobx';

import {ArchiveUploadFile} from '@sb/components/editor-page/archive-upload-dialog/archive-upload-dialog';
import {AnnotationsFormat} from '@sb/lib/format/annotations-format';
import {ContainerlabFormat} from '@sb/lib/format/containerlab/containerlab-format';
import {NetlabFormat} from '@sb/lib/format/netlab/netlab-format';
import {TopologyFormat} from '@sb/lib/format/topology-format';
import {DataBinder, DataResponse} from '@sb/lib/stores/data-binder/data-binder';
import {DataStore, DataStoreDependency} from '@sb/lib/stores/data-store';
import {RootStore} from '@sb/lib/stores/root-store';
import {SchemaStore} from '@sb/lib/stores/schema-store';
import {createDuplicateName} from '@sb/lib/utils/utils';
import {
  BindFile,
  BindFileIn,
  Topology,
  TopologyAnnotations,
  TopologyIn,
  TopologyOut,
  TopologyType,
} from '@sb/types/domain/topology';
import {
  TopologyDefinition,
  TopologySource,
} from '@sb/types/domain/topology-definition';
import {Result} from '@sb/types/result';
import {uuid4} from '@sb/types/types';

export class TopologyStore extends DataStore<
  Topology,
  TopologyIn,
  TopologyOut
> {
  @observable accessor bindFileLookup: Map<string, BindFile> = new Map();

  // The formats of the topology types
  public readonly containerlabFormat: ContainerlabFormat;
  public readonly netlabFormat = new NetlabFormat();

  private dataBinder: DataBinder;
  private schemaStore: SchemaStore;

  private readonly annotationsFormat = new AnnotationsFormat(
    () => this.schemaStore.annotationsValidator,
  );

  constructor(
    rootStore: RootStore,
    dataBinder: DataBinder,
    schemaStore: SchemaStore,
    containerlabFormat: ContainerlabFormat,
    dependencies: DataStoreDependency[] = [],
  ) {
    super(rootStore, dependencies);
    this.dataBinder = dataBinder;
    this.schemaStore = schemaStore;
    this.containerlabFormat = containerlabFormat;
  }

  // The format topologies of the type are written in
  public formatOf(type: TopologyType): TopologyFormat {
    return type === TopologyType.Netlab
      ? this.netlabFormat
      : this.containerlabFormat;
  }

  protected get resourcePath(): string {
    return '/topologies';
  }

  public override async update(
    id: uuid4,
    body: Partial<TopologyIn>,
  ): Promise<Result<DataResponse<void>>> {
    const result = await super.update(id, body, false);

    if (result.isErr()) {
      return result;
    }

    await this.fetchSingle(id);

    return result;
  }

  public async fetchSingle(topologyId: string) {
    const response = await this.rootStore._dataBinder.get<TopologyOut>(
      this.resourcePath + '/' + topologyId,
    );

    if (response.isOk()) {
      const topologyOut = response.data.payload;

      const existingTopology = this.lookup.get(topologyOut.id);
      if (existingTopology) {
        this.updateTopologyValues(existingTopology, topologyOut);
        runInAction(() => {
          this.data = [...this.data];
        });
      } else {
        runInAction(() => {
          this.data = [...this.data, this.parseTopology(topologyOut)!];
        });
      }

      for (const bindFile of topologyOut.bindFiles) {
        if (this.bindFileLookup.has(bindFile.id)) {
          runInAction(() => {
            Object.assign(this.bindFileLookup.get(bindFile.id)!, bindFile);
          });
        } else {
          runInAction(() => {
            this.bindFileLookup.set(bindFile.id, bindFile);
          });
        }
      }
    }
  }

  /**
   * Whether the user may edit a topology: admins always, everyone else if they
   * created it and anyone can edit its collection, like the server checks it.
   */
  public canEdit(topology: Topology): boolean {
    const authUser = this.rootStore._dataBinder.authUser;
    if (authUser.isAdmin) return true;

    const collection = this.rootStore._collectionStore.lookup.get(
      topology.collectionId,
    );
    return topology.creator.id === authUser.id && !!collection?.publicWrite;
  }

  public async uploadArchiveFiles(
    topologyId: string,
    files: ArchiveUploadFile[],
  ): Promise<Result<void>> {
    for (const file of files) {
      let result: Result<DataResponse<string>>;

      // Only the target topology's own files may be overwritten
      const existing = file.exists
        ? this.lookup
            .get(topologyId)
            ?.bindFiles.find(bindFile => bindFile.filePath === file.filePath)
        : undefined;

      if (existing) {
        result = await this.dataBinder.patch<BindFileIn, string>(
          `${this.resourcePath}/${topologyId}/files/${existing.id}`,
          {
            filePath: file.filePath,
            content: file.content,
          },
        );
      } else {
        result = await this.dataBinder.post<BindFileIn, string>(
          `${this.resourcePath}/${topologyId}/files`,
          {
            filePath: file.filePath,
            content: file.content,
          },
        );
      }

      if (result.isErr()) {
        return result;
      }
    }

    await this.fetchSingle(topologyId);
    return Result.createOk(undefined);
  }

  public async addBindFile(
    topologyId: string,
    bindFile: BindFileIn,
    skipFetch: boolean = false,
  ): Promise<Result<DataResponse<string>>> {
    const result = await this.dataBinder.post<BindFileIn, string>(
      `${this.resourcePath}/${topologyId}/files`,
      bindFile,
    );

    if (result.isOk() && !skipFetch) await this.fetchSingle(topologyId);

    return result;
  }

  public async updateBindFile(
    topologyId: string,
    bindFileId: string,
    bindFile: Partial<BindFileIn>,
    skipFetch: boolean = false,
  ) {
    const result = await this.dataBinder.patch<BindFileIn, void>(
      `${this.resourcePath}/${topologyId}/files/${bindFileId}`,
      bindFile,
    );

    if (result.isOk() && !skipFetch) await this.fetchSingle(topologyId);

    return result;
  }

  public async deleteBindFile(
    topologyId: string,
    bindFileId: string,
    skipFetch: boolean = false,
  ) {
    const result = await this.dataBinder.delete<void>(
      `${this.resourcePath}/${topologyId}/files/${bindFileId}`,
    );

    if (result.isOk() && !skipFetch) await this.fetchSingle(topologyId);

    return result;
  }

  /**
   * Reads the text of a topology in the format of its type, null if it isn't
   * valid. The source keeps the text as it's written.
   */
  public readTopology(
    definitionString: string,
    type: TopologyType,
  ): TopologySource | null {
    return this.formatOf(type).parse(definitionString);
  }

  /**
   * Reads a containerlab topology the server generated, e.g. the one a lab
   * deploys, null if it isn't YAML. It isn't checked against the schema: the
   * server deploys what containerlab accepts, which isn't always what the
   * schema allows, e.g. the empty groups netlab writes.
   */
  public readGeneratedTopology(
    definitionString: string,
  ): TopologyDefinition | null {
    return this.containerlabFormat.read(definitionString);
  }

  /**
   * Reads the annotations of a topology, null if they aren't valid. They're
   * checked against the annotations schema once it's loaded.
   */
  public parseTopologyAnnotations(
    annotationsString: string,
  ): TopologyAnnotations | null {
    return this.annotationsFormat.parse(annotationsString);
  }

  public createDuplicateName(topologyName: string) {
    return createDuplicateName(
      topologyName,
      this.data
        .map(topology => topology.definition.name)
        .filter(name => name !== undefined),
    );
  }

  @action
  protected handleUpdate(response: DataResponse<TopologyOut[]>): void {
    if (!this.schemaStore.clabSchema) return;

    const topologies: Topology[] = [];
    const bindFiles: BindFile[] = [];

    for (const topologyOut of response.payload) {
      const existingTopology = this.lookup.get(topologyOut.id);
      if (existingTopology) {
        this.updateTopologyValues(existingTopology, topologyOut);
        topologies.push(existingTopology);
      } else {
        const topology = this.parseTopology(topologyOut);
        if (!topology) continue;

        topologies.push(topology);
      }

      for (const bindFile of topologyOut.bindFiles) {
        bindFiles.push(bindFile);
      }
    }

    this.data = topologies;
    this.lookup = new Map(this.data.map(topology => [topology.id, topology]));
    this.bindFileLookup = new Map(bindFiles.map(file => [file.id, file]));
  }

  @action
  private updateTopologyValues(
    target: Topology,
    source: TopologyOut | Partial<TopologyIn>,
  ) {
    if (source.definition) {
      const definition = this.readTopology(source.definition, target.type);

      if (definition) {
        target.definition = definition;
      } else {
        console.error('[NET] Failed to parse incoming topology: ', source);
      }
    }

    if (source.annotations) {
      const updatedAnnotations = this.parseTopologyAnnotations(
        source.annotations,
      );

      if (updatedAnnotations) {
        target.annotations = updatedAnnotations;
      } else {
        console.error('[NET] Failed to parse incoming annotations: ', source);
      }
    }

    if (source.syncUrl !== undefined) {
      target.syncUrl = source.syncUrl;
    }

    if (source.collectionId !== undefined) {
      target.collectionId = source.collectionId;
    }

    if ((source as TopologyOut).creator) {
      target.creator = (source as TopologyOut).creator;
    }

    if ((source as TopologyOut).bindFiles) {
      target.bindFiles = (source as TopologyOut).bindFiles;
    }

    if ((source as TopologyOut).lastDeployFailed !== undefined) {
      target.lastDeployFailed = (source as TopologyOut).lastDeployFailed;
    }
  }

  private parseTopology(input: TopologyOut): Topology | null {
    const definition = this.readTopology(input.definition, input.type);

    if (!definition) {
      console.error('[NET] Failed to parse incoming topology: ', input);
      return null;
    }

    // Broken annotations only lose the layout, the topology itself is still usable
    const annotations = this.parseTopologyAnnotations(input.annotations);

    if (!annotations) {
      console.error('[NET] Failed to parse incoming annotations: ', input);
    }

    return observable(
      {
        id: input.id,
        type: input.type,
        collectionId: input.collectionId,
        creator: input.creator,
        syncUrl: input.syncUrl,
        bindFiles: input.bindFiles,
        lastDeployFailed: input.lastDeployFailed,
        definition: definition,
        annotations: annotations ?? {},
      },
      // The definition and the annotations are replaced as a whole on every edit
      {definition: observable.ref, annotations: observable.ref},
    );
  }
}
