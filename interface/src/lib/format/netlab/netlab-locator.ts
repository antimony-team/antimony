import {
  Document,
  isAlias,
  isCollection,
  isMap,
  isNode,
  isPair,
  isScalar,
  isSeq,
  Node,
  YAMLMap,
  YAMLSeq,
} from 'yaml';

// A part of the source, as offsets into it
export interface SourceRange {
  start: number;
  end: number;
}

// Where a path is written, and how many of its segments are written there
interface Match {
  depth: number;
  range: SourceRange;
}

// The attributes that name an item of a list: nodes, interfaces and link groups
const NAME_KEYS = ['name', 'node', 'group'];

/**
 * Finds where a path that netlab names in its errors is written in a
 * topology, e.g. 'nodes.r1.bgp.as', 'links[2].r1' or 'vlans.red'. The keys
 * can be written with dots on any level, nodes as a mapping or a list, links
 * as strings, lists or mappings, and links are counted from 1 like netlab
 * counts them. A path that isn't written in full gives the deepest part of it
 * that is.
 *
 * @param document The topology, parsed with its ranges.
 * @param path The path as netlab names it.
 *
 * @returns The value at the path, or its key if the value is empty or spans
 * several lines. Null if not even the first segment of the path is written.
 */
export function locateNetlabPath(
  document: Document,
  path: string,
): SourceRange | null {
  const segments = path.split(/[.[\]]+/).filter(segment => segment);
  if (!isMap(document.contents) || segments.length === 0) return null;

  return resolveInMap(document, document.contents, segments)?.range ?? null;
}

function resolve(
  document: Document,
  value: unknown,
  key: Node | null,
  segments: string[],
): Match {
  const own = {depth: 0, range: rangeOf(value, key)};
  if (segments.length === 0) return own;

  if (isMap(value)) return resolveInMap(document, value, segments) ?? own;
  if (isSeq(value)) return resolveInSeq(document, value, segments) ?? own;

  return own;
}

/*
 * netlab reads keys with dots as nested keys, in the order they're written:
 * a key that writes the path or one of its ancestors replaces what the keys
 * before it wrote there, a key that writes below it adds to it.
 */
function resolveInMap(
  document: Document,
  map: YAMLMap,
  segments: string[],
  withMerges = true,
): Match | null {
  let best: Match | null = null;

  for (const {key, value} of map.items) {
    if (!isScalar(key) || key.value === null || typeof key.value === 'symbol')
      continue;

    const parts = String(key.value).split('.');
    const common = commonLength(parts, segments);
    if (common === 0) continue;

    if (common === parts.length) {
      const match = resolve(document, value, key, segments.slice(common));
      best = {depth: common + match.depth, range: match.range};
    } else if (!best || common >= best.depth) {
      best = {depth: common, range: rangeOf(key)};
    }
  }

  return (
    best ??
    resolveInList(document, map.get('members', true), segments, /^\d+$/) ??
    resolveInList(document, map.get('interfaces', true), segments) ??
    (withMerges ? resolveInMerges(document, map, segments) : null)
  );
}

/*
 * Link groups and LAGs have their links in 'members', links with
 * 'interfaces' have their nodes in it.
 */
function resolveInList(
  document: Document,
  list: unknown,
  segments: string[],
  segmentPattern?: RegExp,
): Match | null {
  if (!isSeq(list) || (segmentPattern && !segmentPattern.test(segments[0])))
    return null;

  return resolveInSeq(document, list, segments);
}

// Keys merged from another mapping with '<<', pointing at where it's merged
function resolveInMerges(
  document: Document,
  map: YAMLMap,
  segments: string[],
): Match | null {
  for (const {key, value} of map.items) {
    if (!isScalar(key) || typeof key.value !== 'symbol') continue;

    const sources = isSeq(value) ? value.items : [value];
    for (const source of sources) {
      const merged = isAlias(source) ? source.resolve(document) : source;
      if (!isMap(merged)) continue;

      const match = resolveInMap(document, merged, segments, false);
      if (match) {
        return isAlias(source)
          ? {depth: match.depth, range: rangeOf(source)}
          : match;
      }
    }
  }

  return null;
}

/*
 * Items are counted from 1, or found by their name: a string, or a mapping
 * with the name as its 'name', 'node' or 'group'. A list of nodes in a link
 * is its interfaces.
 */
function resolveInSeq(
  document: Document,
  seq: YAMLSeq,
  segments: string[],
): Match | null {
  const [segment, ...rest] = segments;

  let item: unknown = undefined;
  let key: Node | null = null;

  if (segment === 'interfaces') {
    item = seq;
  } else if (/^\d+$/.test(segment)) {
    item = seq.items[Number(segment) - 1];
  } else {
    // Like netlab's nodes, a later item with the same name replaces an earlier one
    for (const candidate of seq.items) {
      const names = isMap(candidate)
        ? NAME_KEYS.map(name => candidate.get(name, true))
        : [candidate];
      const name = names.find(
        name => isScalar(name) && String(name.value) === segment,
      );

      if (name) {
        item = candidate;
        key = name as Node;
      }
    }
  }

  if (item === undefined) return null;

  const match = resolve(document, item, key, rest);
  return {depth: 1 + match.depth, range: match.range};
}

function commonLength(parts: string[], segments: string[]): number {
  let length = 0;
  while (
    length < parts.length &&
    length < segments.length &&
    parts[length] === segments[length]
  ) {
    length++;
  }

  return length;
}

// A value that is empty or spans several lines is pointed at with its key
function rangeOf(value: unknown, key: Node | null = null): SourceRange {
  const node =
    key && (isEmpty(value) || (isCollection(value) && !value.flow))
      ? key
      : value;
  if (!isNode(node) || !node.range) return {start: 0, end: 0};

  return {start: node.range[0], end: endOf(node)};
}

function isEmpty(value: unknown): boolean {
  if (isScalar(value)) return value.value === null;
  if (isCollection(value)) return value.items.length === 0;

  return !value;
}

// The range of a block collection ends after its last line break, its last value doesn't
function endOf(node: Node): number {
  if (isCollection(node) && !node.flow && node.items.length > 0) {
    const last = node.items[node.items.length - 1];
    const lastNode = isPair(last)
      ? isEmpty(last.value)
        ? last.key
        : last.value
      : last;

    if (isNode(lastNode)) return endOf(lastNode);
  }

  return node.range?.[1] ?? 0;
}
