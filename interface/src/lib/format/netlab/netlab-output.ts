// An error or a warning netlab reported, with the hints it printed below it
export interface NetlabError {
  // netlab's error class, e.g. 'IncorrectValue', 'Warning' or 'FatalError'
  category: string;

  // The part of netlab that reported it, e.g. 'links' or 'bgp'
  module: string;

  // The text, with the hints below it on new lines
  message: string;

  // The place in the topology the text names, e.g. 'links[2]' or 'nodes.r1.bgp.as'
  path: string | null;
}

export interface NetlabOutput {
  // The file named in the 'Errors encountered while processing' header
  file: string | null;
  errors: NetlabError[];
  warnings: NetlabError[];

  // The error netlab stopped on, usually 'Cannot proceed beyond this point due to errors'
  fatal: NetlabError | null;
}

// Colours and links of terminal output
const ESCAPE_SEQUENCE =
  /\x1b\[[\d;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g;

const HEADER = /^Errors encountered while processing (.+)$/;
const FATAL = /^Fatal error in (\S+?): (.*)$/;
const ENTRY = /^([A-Z]\w*) in (\S+?): (.*)$/;

// Hints start with '...', the next lines of a wrapped hint are indented
const CONTINUATION = /^(?:\.\.\.(?: |$)| {4})(.*)$/;

// Keys separated by dots, list positions and link groups in brackets
const PATH = String.raw`[\w-]+(?:\.[\w-]+|\[[\w-]+\])*`;

// netlab names attributes in its validation errors, with the object they're in or with their full path
const ATTRIBUTE_PATTERNS: [RegExp, (match: RegExpExecArray) => string][] = [
  [
    new RegExp(
      String.raw`attribute '?([\w.-]+)'? (?:found |used )?in (${PATH})`,
      'gi',
    ),
    match => `${match[2]}.${match[1]}`,
  ],
  [new RegExp(`attribute '(${PATH})'`, 'gi'), match => match[1]],
  [
    new RegExp(`attribute (${PATH}) has invalid value`, 'gi'),
    match => match[1],
  ],
];

// Paths into the parts of a topology other messages name, like the link names netlab gives its links
const COLLECTION_PATH = new RegExp(
  String.raw`(?<![\w.-])(?:topology\.)?((?:nodes|links|vlans|vrfs|groups)(?:\.[\w-]+|\[[\w-]+\])+)`,
  'g',
);

// The words netlab writes after 'node' and 'group' that aren't names
const NODE_WORDS = new Set([
  'and',
  'attached',
  'attribute',
  'connected',
  'data',
  'does',
  'else',
  'group',
  'has',
  'id',
  'if',
  'is',
  'limit',
  'modules',
  'mtu',
  'name',
  'names',
  'on',
  'or',
  'parameters',
  'role',
  'specification',
  'that',
  'to',
  'usid',
  'uses',
  'using',
  'vrf',
  'without',
]);
const GROUP_WORDS = new Set([
  'attribute',
  'definition',
  'in',
  'link',
  'name',
  'names',
  'type',
  'variable',
]);

/**
 * Reads the output of a failed netlab command, as netlab prints it without
 * colours: a header with the topology's file, an entry per error or warning,
 * hints below an entry starting with '...', and the fatal error netlab
 * stopped on. Lines that are none of these are skipped.
 *
 * @param output The output of the netlab command.
 */
export function parseNetlabOutput(output: string): NetlabOutput {
  const result: NetlabOutput = {
    file: null,
    errors: [],
    warnings: [],
    fatal: null,
  };

  // The entry the hints below it belong to
  let entry: NetlabError | null = null;

  for (const line of output.replace(ESCAPE_SEQUENCE, '').split(/\r?\n/)) {
    const text = line.trimEnd();

    const continuation = CONTINUATION.exec(text);
    if (continuation && entry) {
      entry.message += `\n${continuation[1]}`;
      continue;
    }

    entry = null;

    const header = HEADER.exec(text);
    if (header) {
      result.file = header[1];
      continue;
    }

    const fatal = FATAL.exec(text);
    if (fatal) {
      entry = createEntry('FatalError', fatal[1], fatal[2]);
      result.fatal = entry;
      continue;
    }

    const match = ENTRY.exec(text);
    if (match) {
      entry = createEntry(match[1], match[2], match[3]);
      (entry.category === 'Warning' ? result.warnings : result.errors).push(
        entry,
      );
    }
  }

  return result;
}

/*
 * The place in the topology an error message of netlab names: the attribute
 * it names, else the most specific path into the nodes, links, VLANs, VRFs or
 * groups, else the node or the group it mentions.
 */
function findPath(message: string): string | null {
  const path =
    longest(
      ATTRIBUTE_PATTERNS.flatMap(([pattern, toPath]) =>
        [...message.matchAll(pattern)].map(toPath),
      ),
    ) ??
    longest([...message.matchAll(COLLECTION_PATH)].map(match => match[1])) ??
    mention(message, 'node', 'nodes', NODE_WORDS) ??
    mention(message, 'group', 'groups', GROUP_WORDS);

  // netlab starts some paths with the topology itself
  const relative = path?.replace(/^topology\./, '');
  return relative && relative !== 'topology' ? relative : null;
}

function createEntry(
  category: string,
  module: string,
  message: string,
): NetlabError {
  return {category, module, message, path: findPath(message)};
}

// The path with the most segments, the first one if several have as many
function longest(paths: string[]): string | null {
  let result: string | null = null;
  for (const path of paths) {
    if (!result || segmentCount(path) > segmentCount(result)) result = path;
  }

  return result;
}

function segmentCount(path: string): number {
  return path.split(/[.[]/).length;
}

// The first object of a kind the message names, like 'node r1' or 'group g1'
function mention(
  message: string,
  word: string,
  collection: string,
  notNames: Set<string>,
): string | null {
  const pattern = new RegExp(
    String.raw`(?<![\w-])${word} (?:name )?([A-Za-z_][\w-]*)`,
    'gi',
  );

  for (const [, name] of message.matchAll(pattern)) {
    if (!notNames.has(name.toLowerCase())) return `${collection}.${name}`;
  }

  return null;
}
