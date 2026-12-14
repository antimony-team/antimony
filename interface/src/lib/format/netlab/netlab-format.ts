import {parseDocument} from 'yaml';

import {NetlabSource} from '@sb/lib/format/netlab/netlab-source';
import {DefinitionError, TopologyFormat} from '@sb/lib/format/topology-format';
import {TopologyCapabilities} from '@sb/types/domain/topology-definition';
import {YAMLDocument} from '@sb/types/types';

// The rule of containerlab's schema for topology names, which the server applies to netlab topologies as well
const NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9-._]*$/;

/**
 * Topology files of netlab. Only netlab itself can check them, so the format
 * checks what the server checks before it stores one: a mapping with a name.
 */
export class NetlabFormat extends TopologyFormat<NetlabSource> {
  // netlab names the interfaces and adds a bridge for links between more than two nodes
  public readonly capabilities: TopologyCapabilities = {
    namedInterfaces: false,
    multiNodeLinks: true,
    nodeDialog: false,
  };

  public read(source: string): NetlabSource | null {
    // netlab reads YAML 1.1, which has merge keys
    const document = parseDocument(source, {merge: true});
    if (document.errors.length > 0) return null;

    return new NetlabSource(document as YAMLDocument<unknown>, source);
  }

  public check(source: NetlabSource): DefinitionError | null {
    if (!source.isMapping) {
      return {path: '', message: 'A netlab topology must be a mapping'};
    }

    const name = source.name;
    if (name === undefined) {
      return {path: '/name', message: 'must be a string'};
    }
    if (!NAME_PATTERN.test(name)) {
      return {path: '/name', message: 'must be a valid topology name'};
    }

    return null;
  }
}
