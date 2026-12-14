import {FileCodec} from '@sb/lib/format/file-codec';
import {
  TopologyCapabilities,
  TopologySource,
} from '@sb/types/domain/topology-definition';

// An error of a definition, the path of the value it's about is empty for the definition itself
export interface DefinitionError {
  path: string;
  message: string;
}

/**
 * A format of topology files. It reads the files of the format as topology
 * sources, which the rest of the interface works with, and is the codec of
 * the definition file in the editor. What a source contains and how it's
 * edited is up to the source the format reads; a format whose files are the
 * nodes and links of the topology reads them as definitions.
 */
export abstract class TopologyFormat<
  Source extends TopologySource = TopologySource,
> implements FileCodec<Source>
{
  // What the graph of the format's topologies can express
  public abstract readonly capabilities: TopologyCapabilities;

  /**
   * Reads a file of the format, null if it isn't valid YAML. The source
   * keeps the text as it's written.
   */
  public abstract read(source: string): Source | null;

  // Checks a source against the rules of the format, returns the error or null if it's valid
  public abstract check(source: Source): DefinitionError | null;

  // The error of check in one line, with the path in front
  public validate(source: Source): string | null {
    const error = this.check(source);

    return error && `${error.path} ${error.message}`.trim();
  }

  /**
   * Reads a file of the format and checks it, null if it isn't a valid
   * topology. An empty file isn't a topology, even if the format accepts it.
   */
  public parse(text: string): Source | null {
    if (!text.trim()) return null;

    const source = this.read(text);
    if (!source || this.validate(source) !== null) return null;

    return source;
  }

  // The source keeps the text as it's written, so this gives the text back
  public serialize(source: Source): string {
    return source.toString();
  }
}
