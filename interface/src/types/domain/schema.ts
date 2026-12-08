export interface ClabSchema {
  definitions: {
    'node-config': {
      properties: {
        [key: string]: PropertySchema;
      };

      // The rules for some kinds, each refers to a definition that forbids the properties of other kinds
      allOf?: KindRule[];
    };
    [definition: string]: SchemaDefinition;
  };
}

export interface SchemaDefinition {
  properties?: {
    [key: string]: PropertySchema;
  };
  not?: {
    anyOf?: {required?: string[]}[];
  };
}

export interface KindRule {
  if?: {
    properties?: {
      kind?: KindCondition;
    };
  };
  then?: {
    $ref?: string;
  };
}

export interface KindCondition {
  pattern?: string;
  not?: {
    pattern?: string;
  };
}

export interface PropertySchema {
  type?: PropertyType;
  enum?: string[];
  minItems?: number;
  items?: PropertySchema;
  description: string;
  uniqueItems?: boolean;
  anyOf?: PropertySchema[];
}

export interface PatternPropertyDefinition {
  '.*'?: {
    oneOf: PropertySchema[];
  };

  '.+'?: {
    anyOf: PropertySchema[];
  };
}

export type PropertyType =
  | 'string'
  | 'number'
  | 'integer'
  | 'boolean'
  | 'array'
  | 'object';
