import {ErrorObject, SchemaObject, ValidateFunction} from 'ajv';
import {cloneDeep, upperFirst} from 'lodash-es';
import {parseDocument} from 'yaml';

import {ContainerlabDefinition} from '@sb/lib/format/containerlab/containerlab-definition';
import {ContainerlabFile} from '@sb/lib/format/containerlab/containerlab-types';
import {DefinitionError, TopologyFormat} from '@sb/lib/format/topology-format';
import {
  TopologyCapabilities,
  TopologySource,
} from '@sb/types/domain/topology-definition';
import {YAMLDocument} from '@sb/types/types';

/**
 * Topology files of containerlab, read the way containerlab v0.81 reads them.
 * Containerlab renders every file as a template and expands environment
 * variables before it reads the YAML, both are kept as they are written.
 */
export class ContainerlabFormat extends TopologyFormat<ContainerlabDefinition> {
  public readonly capabilities: TopologyCapabilities = {
    namedInterfaces: true,
    multiNodeLinks: false,
    nodeDialog: true,
  };

  // The validator of the containerlab schema, the schema is fetched from the server
  private readonly getValidator: () => ValidateFunction | null;

  constructor(getValidator: () => ValidateFunction | null) {
    super();
    this.getValidator = getValidator;
  }

  public read(source: string): ContainerlabDefinition | null {
    // Containerlab supports the merge keys of YAML 1.1, e.g. <<: *defaults
    const document = parseDocument(source, {merge: true});
    if (document.errors.length > 0) return null;

    return new ContainerlabDefinition(
      document as YAMLDocument<ContainerlabFile>,
      source,
    );
  }

  // Only the document is checked, so any definition of the format can be
  public check(definition: TopologySource): DefinitionError | null {
    const validator = this.getValidator();
    if (!validator) {
      return {path: '', message: 'The containerlab schema is not loaded'};
    }
    if (validator(definition.document.toJS())) return null;

    // The error deepest in the topology is the most specific one, alternatives of the schema are reported as well
    const error = validator.errors?.reduce((deepest, current) =>
      current.instancePath.length > deepest.instancePath.length
        ? current
        : deepest,
    );
    if (!error) return {path: '', message: 'Invalid topology'};

    return {
      path: error.instancePath,
      message: errorMessage(error, validator.schema as SchemaObject),
    };
  }
}

/**
 * The containerlab schema as the YAML language service of the text editor gets
 * it. The language service heads every hover with the closest title above the
 * property, which is always the title of the schema, so the copy has none. Its
 * patterns name their problems like the validation of the topology does.
 */
export function textEditorSchema<Schema extends object>(
  schema: Schema,
): Schema {
  const copy = cloneDeep(schema) as SchemaObject;
  delete copy.title;
  namePatterns(copy, '#', copy);

  return copy as Schema;
}

// The language service writes its problems as sentences
function namePatterns(
  subschema: SchemaObject,
  path: string,
  schema: SchemaObject,
) {
  if (typeof subschema.pattern === 'string') {
    subschema.patternErrorMessage =
      upperFirst(patternMessage(schema, `${path}/pattern`)) + '.';
  }

  for (const [key, value] of Object.entries(subschema)) {
    if (value && typeof value === 'object') {
      namePatterns(value, `${path}/${key}`, schema);
    }
  }
}

function errorMessage(error: ErrorObject, schema: SchemaObject): string {
  if (error.keyword !== 'pattern') return error.message ?? 'is invalid';

  return patternMessage(schema, error.schemaPath);
}

// A pattern is named by the description of the definition it belongs to, a regular expression doesn't tell users much
function patternMessage(schema: SchemaObject, patternPath: string): string {
  const definition = patternPath.match(
    /^#\/definitions\/([^/]+)\/pattern$/,
  )?.[1];
  const description = definition
    ? (schema.definitions?.[definition]?.description as string | undefined)
    : undefined;

  return description
    ? `must be a valid ${description}`
    : 'must match the expected format';
}
