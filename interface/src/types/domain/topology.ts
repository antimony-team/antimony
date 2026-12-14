import {
  TopologyDefinition,
  TopologySource,
} from '@sb/types/domain/topology-definition';
import {User} from '@sb/types/domain/user';
import {Position, uuid4} from '@sb/types/types';

export type BindFileIn = {
  filePath: string;
  content: string;
};

export type BindFile = BindFileIn & {
  id: uuid4;
  topologyId: uuid4;
};

export type TopologyIn = {
  type?: TopologyType;
  collectionId?: uuid4;
  definition?: string;
  annotations?: string;
  syncUrl?: string;
};

// What the topology policy found in a topology, see the server's policy package
export type PolicyFinding = {
  ruleId: string;
  impact: 'deploy' | 'shell' | 'unreviewed';
  path: string;
  message: string;
};

// The server always sends all fields, only the input of an update can leave some out
export type TopologyOut = Required<TopologyIn> & {
  id: uuid4;
  creator: User;
  bindFiles: BindFile[];
  lastDeployFailed: boolean;
  policyFindings: PolicyFinding[];
};

// A topology of a collection, as the server stores it
export type Topology = {
  id: uuid4;
  collectionId: uuid4;
  type: TopologyType;
  creator: User;
  syncUrl: string;
  bindFiles: BindFile[];
  lastDeployFailed: boolean;

  // The file of the topology, with its document and its text
  definition: TopologySource;
  annotations: TopologyAnnotations;
};

/**
 * What the graph of a topology is drawn from: its nodes and links and their
 * layout. The nodes and links are the topology's own definition in
 * containerlab, the containerlab topology netlab generated in netlab.
 */
export type GraphTopology = {
  definition: TopologyDefinition;
  annotations: TopologyAnnotations;
};

// The topology a lab was deployed with
export type RunTopology = GraphTopology;

// What netlab generated from a netlab topology, as the server sends it
export type NetlabGenerateOut = {
  // The definition netlab generated from
  originalDefinition: string;

  // The containerlab topology, its LAN bridges are named topology_<link index>
  generatedClabTopology: string;

  // netlab's transformed topology without its defaults, with sorted keys
  generatedNetlabTopology: Record<string, unknown>;
  generatedAt: string;
};

export enum TopologyType {
  Containerlab = 'containerlab',
  Netlab = 'netlab',
}

export const TopologyIconMap: {[key in TopologyType]: string} = {
  [TopologyType.Containerlab]: 'network_node',
  [TopologyType.Netlab]: 'account_tree',
};

/**
 * The annotations of a topology, which hold the layout of its graph.
 *
 * Only the fields used by Antimony are typed, all others are kept as they are.
 */
export interface TopologyAnnotations {
  nodeAnnotations?: NodeAnnotation[];
  freeTextAnnotations?: FreeTextAnnotation[];
  freeShapeAnnotations?: FreeShapeAnnotation[];
  groupStyleAnnotations?: GroupStyleAnnotation[];

  [key: string]: unknown;
}

export interface NodeAnnotation {
  // Name of the node in the topology definition
  id: string;
  position?: Position;
  geoCoordinates?: GeoCoordinates;
  icon?: string;
  groupId?: string;

  // Legacy group membership by group name, replaced by groupId
  group?: string;
  level?: string;

  [key: string]: unknown;
}

export type BorderStyle = 'solid' | 'dashed' | 'dotted' | 'double';

/**
 * A group of nodes, shown as a box behind its members. The position is the
 * top left corner of the box.
 */
export interface GroupStyleAnnotation {
  id: string;
  name: string;
  level: string;
  position: Position;
  width: number;
  height: number;
  parentId?: string;
  groupId?: string;
  zIndex?: number;
  backgroundColor?: string;

  // Opacity of the background color from 0 to 100
  backgroundOpacity?: number;
  borderColor?: string;
  borderWidth?: number;
  borderStyle?: BorderStyle;
  borderRadius?: number;
  labelColor?: string;
  labelPosition?: string;

  [key: string]: unknown;
}

/**
 * A rectangle, circle or line. Rectangles and circles are positioned by their
 * top left corner, lines go from the position to the end position.
 */
export interface FreeShapeAnnotation {
  id: string;
  shapeType: 'rectangle' | 'circle' | 'line';
  position: Position;
  width?: number;
  height?: number;
  endPosition?: Position;
  groupId?: string;
  zIndex?: number;
  fillColor?: string;
  fillOpacity?: number;
  borderColor?: string;
  borderWidth?: number;
  borderStyle?: Exclude<BorderStyle, 'double'>;
  cornerRadius?: number;
  lineStartArrow?: boolean;
  lineEndArrow?: boolean;
  lineArrowSize?: number;

  [key: string]: unknown;
}

export interface FreeTextAnnotation {
  id: string;
  text: string;
  position: Position;
  width?: number;
  height?: number;
  groupId?: string;
  zIndex?: number;
  fontSize?: number;
  fontColor?: string;
  backgroundColor?: string;
  textAlign?: 'left' | 'center' | 'right';

  [key: string]: unknown;
}

export interface GeoCoordinates {
  lat: number;
  lng: number;
}

// The graph-* labels of a node, which held its layout before there were annotations
export interface NodeLabels {
  'graph-icon'?: string;
  'graph-group'?: string;
  'graph-level'?: number;
  'graph-posX'?: string;
  'graph-posY'?: string;
  'graph-geoCoordinateLat'?: string;
  'graph-geoCoordinateLng'?: string;

  [key: string]: string | number | undefined;
}
