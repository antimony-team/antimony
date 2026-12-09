import Ajv from 'ajv';
import {describe, expect, it} from 'vitest';

import {ContainerlabDefinition} from '@sb/lib/format/containerlab/containerlab-definition';
import {
  ContainerlabFormat,
  textEditorSchema,
} from '@sb/lib/format/containerlab/containerlab-format';

const validator = new Ajv({allErrors: true}).compile({
  type: 'object',
  required: ['name'],
  properties: {
    name: {type: 'string'},
    topology: {
      type: 'object',
      properties: {
        nodes: {
          type: 'object',
          additionalProperties: {
            type: 'object',
            properties: {image: {type: 'string'}},
          },
        },
      },
    },
  },
});

const patternedSchema = {
  title: 'Containerlab topology definition file',
  type: 'object',
  properties: {
    name: {type: 'string', pattern: '^[a-z]+$'},
    address: {$ref: '#/definitions/ipv4-addr'},
  },
  definitions: {
    'ipv4-addr': {
      type: 'string',
      description: 'IPv4 address',
      pattern: '^[0-9.]+$',
    },
  },
};

describe('reading', () => {
  const format = new ContainerlabFormat(() => null);

  it('reads valid YAML as containerlab definition', () => {
    const definition = format.read('name: lab\n');

    expect(definition).toBeInstanceOf(ContainerlabDefinition);
    expect(definition?.name).toBe('lab');
  });

  it('does not read invalid YAML', () => {
    expect(format.read('name: [lab\n')).toBeNull();
    expect(format.read('a: b\n  c: d\n')).toBeNull();
  });

  it('reads template actions and environment variables as they are written', () => {
    const source = 'name: ${LAB_NAME}\n# {{ .Vars }}\n';

    expect(format.read(source)?.toString()).toBe(source);
  });

  it('names interfaces but does not connect more than two nodes', () => {
    expect(format.capabilities).toEqual({
      namedInterfaces: true,
      multiNodeLinks: false,
      nodeDialog: true,
    });
  });
});

describe('validation', () => {
  const format = new ContainerlabFormat(() => validator);

  function validate(source: string) {
    return format.validate(format.read(source)!);
  }

  it('accepts a valid topology', () => {
    expect(validate('name: lab\n')).toBeNull();
  });

  it('reports the error deepest in the topology', () => {
    expect(
      validate('name: 5\ntopology:\n  nodes:\n    a:\n      image: 5\n'),
    ).toBe('/topology/nodes/a/image must be string');
  });

  it('reports errors at the top without a path', () => {
    expect(validate('topology: {}\n')).toBe(
      "must have required property 'name'",
    );
  });

  it('names a pattern by the description of its definition', () => {
    const patterned = new ContainerlabFormat(() =>
      new Ajv().compile(patternedSchema),
    );
    const check = (source: string) => patterned.check(patterned.read(source)!);

    expect(check('address: router\n')).toEqual({
      path: '/address',
      message: 'must be a valid IPv4 address',
    });
    expect(check('name: Lab\n')).toEqual({
      path: '/name',
      message: 'must match the expected format',
    });
  });

  it('reports that the schema is not loaded', () => {
    const unloaded = new ContainerlabFormat(() => null);

    expect(unloaded.validate(unloaded.read('name: lab\n')!)).toBe(
      'The containerlab schema is not loaded',
    );
  });

  it('reports an invalid topology if the validator has no errors', () => {
    const rejecting = Object.assign(() => false, {errors: null});
    const strict = new ContainerlabFormat(
      () => rejecting as unknown as typeof validator,
    );

    expect(strict.validate(strict.read('name: lab\n')!)).toBe(
      'Invalid topology',
    );
  });
});

describe('codec', () => {
  const format = new ContainerlabFormat(() => validator);

  it('parses a valid topology', () => {
    expect(format.parse('name: lab\n')?.name).toBe('lab');
  });

  it('does not parse a topology that fails validation', () => {
    expect(format.parse('topology: {}\n')).toBeNull();
  });

  it('does not parse invalid YAML', () => {
    expect(format.parse('name: [')).toBeNull();
  });

  it('does not parse an empty file', () => {
    expect(format.parse('  \n')).toBeNull();
  });

  it('serializes a definition to its text as written', () => {
    const text = '# comment\nname: lab\n';
    expect(format.serialize(format.parse(text)!)).toBe(text);
  });
});

describe('text editor schema', () => {
  it('has no title', () => {
    expect(textEditorSchema(patternedSchema)).not.toHaveProperty('title');
  });

  it('names the problems of patterns like the validation, as sentences', () => {
    expect(textEditorSchema(patternedSchema)).toMatchObject({
      properties: {
        name: {patternErrorMessage: 'Must match the expected format.'},
      },
      definitions: {
        'ipv4-addr': {patternErrorMessage: 'Must be a valid IPv4 address.'},
      },
    });
  });

  it('leaves the schema it copies as it is', () => {
    const original = structuredClone(patternedSchema);
    textEditorSchema(patternedSchema);

    expect(patternedSchema).toEqual(original);
  });
});
