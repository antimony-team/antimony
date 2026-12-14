import {Document, isMap, isScalar, isSeq, ToStringOptions} from 'yaml';

import {TopologySource} from '@sb/types/domain/topology-definition';
import {YAMLDocument} from '@sb/types/types';

/**
 * A netlab topology as its users write it. netlab generates the nodes and
 * links from it, so only the name and the listed nodes are read from the
 * file. Changes are made to a copy of the document, so comments and the
 * formatting of the rest of the file are kept.
 */
export class NetlabSource implements TopologySource {
  public readonly document: YAMLDocument<unknown>;

  // The text of the topology, the one it was read from or the serialized document once it's needed
  private text: string | null;
  private serialized: string | null = null;
  private value: unknown = undefined;

  // How the file is written, changes are written the same way
  private readonly style: ToStringOptions;

  /**
   * @param document The document of the topology.
   * @param text The text the document was read from, if it was read from one.
   * @param style How the file is written, read from the text if there is one.
   */
  constructor(
    document: YAMLDocument<unknown>,
    text?: string,
    style?: ToStringOptions,
  ) {
    this.document = document;
    this.text = text ?? null;
    this.style = style ?? styleOf(text ?? '');
  }

  public get name(): string | undefined {
    const name = this.read()?.name;
    return typeof name === 'string' ? name : undefined;
  }

  // Whether the file is a mapping, netlab can't read anything else
  public get isMapping(): boolean {
    return this.read() !== null;
  }

  public equals(other: TopologySource): boolean {
    return other instanceof NetlabSource
      ? this.serialize() === other.serialize()
      : this.toString() === other.toString();
  }

  public toString(): string {
    this.text ??= this.serialize();
    return this.text;
  }

  // The nodes the file lists, netlab can add more, e.g. the members of groups
  public get nodeNames(): string[] {
    const nodes = this.read()?.nodes;
    if (Array.isArray(nodes)) {
      return nodes.flatMap(node => {
        const name = typeof node === 'object' ? node?.name : node;
        return typeof name === 'string' ? [name] : [];
      });
    }

    return typeof nodes === 'object' && nodes !== null
      ? Object.keys(nodes)
      : [];
  }

  public setName(name: string): NetlabSource {
    return this.change(document => document.set('name', name))!;
  }

  /**
   * Adds a node without attributes, netlab gives it the default device.
   * Returns null if the nodes of the file are neither a mapping nor a list.
   */
  public addNode(name: string): NetlabSource | null {
    if (!this.isMapping) return null;

    return this.change(document => {
      const nodes = document.get('nodes', true);
      if (isMap(nodes)) {
        nodes.set(name, null);
      } else if (isSeq(nodes)) {
        nodes.add(name);
      } else if (nodes === undefined || isEmpty(nodes)) {
        document.set('nodes', document.createNode({[name]: null}));
      } else {
        return false;
      }
    });
  }

  /**
   * Adds a link between two nodes. Returns null if the links of the file
   * aren't a list.
   */
  public connect(nodeName1: string, nodeName2: string): NetlabSource | null {
    if (!this.isMapping) return null;

    return this.change(document => {
      // netlab splits link strings at dashes, which names can have as well
      const link = [nodeName1, nodeName2].some(name => name.includes('-'))
        ? document.createNode([nodeName1, nodeName2], {flow: true})
        : `${nodeName1}-${nodeName2}`;

      const links = document.get('links', true);
      if (isSeq(links)) {
        links.add(link);
      } else if (links === undefined || isEmpty(links)) {
        document.set('links', document.createNode([link]));
      } else {
        return false;
      }
    });
  }

  // Applies a change to a copy of the document, null if the change returns false
  private change(apply: (document: Document) => unknown): NetlabSource | null {
    const document = this.document.clone() as Document;
    if (apply(document) === false) return null;

    return new NetlabSource(
      document as YAMLDocument<unknown>,
      undefined,
      this.style,
    );
  }

  private serialize(): string {
    this.serialized ??= this.document.toString(this.style);
    return this.serialized;
  }

  // The mapping of the file, null if the file is something else
  private read(): Record<string, unknown> | null {
    if (this.value === undefined) this.value = this.document.toJS() ?? null;

    const value = this.value;
    return typeof value === 'object' && value !== null && !Array.isArray(value)
      ? (value as Record<string, unknown>)
      : null;
  }
}

/**
 * How a file is written: whether the items of lists are indented under their
 * key, which netlab's examples don't do, and whether flow lists have spaces
 * inside their brackets. Flow lists stay flow lists, and added nodes have no
 * value written.
 */
function styleOf(text: string): ToStringOptions {
  return {
    indentSeq: !/^-\s/m.test(text),
    flowCollectionPadding: /\[ /.test(text),
    nullStr: '',
  };
}

// Whether a value of the file is empty, e.g. a key without a value
function isEmpty(node: unknown): boolean {
  return isScalar(node) && (node.value === null || node.value === '');
}
