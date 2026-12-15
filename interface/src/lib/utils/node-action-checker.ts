import {NodeType, nodeTypeOf} from '@sb/lib/graph/node-kinds';
import {
  Instance,
  InstanceNode,
  InstanceNodeState,
  InstanceState,
} from '@sb/types/domain/lab';

export class NodeActionChecker {
  private readonly instance?: Instance | null;
  private readonly node?: InstanceNode | null;

  constructor(instance?: Instance | null, node?: InstanceNode | null) {
    this.instance = instance;
    this.node = node;
  }

  public get canStart() {
    return (
      this.isContainerRunning && this.assertNodeState(InstanceNodeState.Stopped)
    );
  }

  public get canStop() {
    return (
      this.isContainerRunning && this.assertNodeState(InstanceNodeState.Running)
    );
  }

  public get canRestart() {
    return (
      this.isContainerRunning && this.assertNodeState(InstanceNodeState.Running)
    );
  }

  public get canOpenTerminal() {
    return this.isContainerRunning && this.node?.isReady;
  }

  public get canShowLogs() {
    return Boolean(this.instance) && this.hasContainer;
  }

  public get canShowStats() {
    return this.isContainerRunning && this.node?.isReady;
  }

  public get canShowCaptures() {
    return this.isContainerRunning && this.node?.isReady;
  }

  // Bridges and nodes outside the lab have no container of the lab to act on
  private get hasContainer() {
    return nodeTypeOf(this.node?.kind) === NodeType.Container;
  }

  private get isContainerRunning() {
    return this.instance?.state === InstanceState.Running && this.hasContainer;
  }

  private assertNodeState(...states: InstanceNodeState[]) {
    return this.node && states.includes(this.node.state);
  }
}
