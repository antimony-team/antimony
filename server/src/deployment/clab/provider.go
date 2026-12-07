package clab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"
	clabconstants "github.com/srl-labs/containerlab/constants"
	clabcore "github.com/srl-labs/containerlab/core"
	clabevents "github.com/srl-labs/containerlab/core/events"
	clablabruntime "github.com/srl-labs/containerlab/labruntime"
	clabruntime "github.com/srl-labs/containerlab/runtime"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab/capture"
	"github.com/antimony-team/antimony/server/src/deployment/clab/mgmt"
	"github.com/antimony-team/antimony/server/src/deployment/clab/session"
	"github.com/antimony-team/antimony/server/src/utils"
)

// Provider is the containerlab deployment provider. It deploys the labs with containerlab's library, to Docker or to
// clabernetes. Its runtime does what differs between the two, everything else goes through containerlab the same way.
//
// Currently, we support the docker ruintime as well as the lab runtime (c9s) but not podman.
type Provider struct {
	runtimeName string
	timeout     time.Duration

	// shared is the containerlab instance for the calls that don't need the topology of a lab
	shared *clabcore.CLab

	runtime clabRuntime
}

// clabRuntime defines methods that differ between deploying the labs in different containerlab container runtimes
// like the docker and c9s / lab runtime.
type clabRuntime interface {
	// deploy deploys a lab from its topology
	deploy(ctx context.Context, topologyFile string, instanceName string, onLog deployment.LogFunc) error

	// destroy removes a lab and everything containerlab created for it
	destroy(ctx context.Context, topologyFile string, instanceName string, onLog deployment.LogFunc) error

	// getLabOptions return the options that load a deployed lab, like containerlab's CLI with --name
	getLabOptions(instanceName string) []clabcore.ClabOption

	// containers return the containers of the nodes of a lab, of all labs without a name
	getContainers(ctx context.Context, instanceName string) ([]clabruntime.GenericContainer, error)

	// getInterfaces returns the network interfaces of a running node
	getInterfaces(
		ctx context.Context,
		container *clabruntime.GenericContainer,
		instanceName string,
		nodeName string,
	) ([]deployment.NodeInterface, error)

	// exec runs a command in a running node and returns its output and exit code
	exec(
		ctx context.Context,
		container *clabruntime.GenericContainer,
		instanceName string,
		nodeName string,
		cmd []string,
	) (string, int, error)

	// dialNode opens a TCP connection to a port of a running node
	dialNode(
		ctx context.Context,
		container *clabruntime.GenericContainer,
		instanceName string,
		nodeName string,
		port int,
	) (net.Conn, error)

	// readStats reads the current resource usage of a node
	readStats(ctx context.Context, instanceName string, nodeName string) (*deployment.NodeStats, error)
}

// nodeChangingEvents is a list of clab container events that change the state of a node. These events are caught and
// cause a re-inspecting of the node.
var nodeChangingEvents = map[string]bool{
	"create":  true,
	"start":   true,
	"stop":    true,
	"die":     true,
	"destroy": true,
}

// clabEvent is an event of containerlab's event stream, as its JSON format describes it.
type clabEvent struct {
	Type       string            `json:"type"`
	Action     string            `json:"action"`
	Attributes map[string]string `json:"attributes"`
}

// createProvider creates a provider for one of containerlab's runtimes, whose constructor sets the provider's clabRuntime.
func createProvider(runtimeName string, timeout time.Duration) *Provider {
	provider := &Provider{runtimeName: runtimeName, timeout: timeout}

	shared, err := provider.createClab()
	if err != nil {
		log.Fatalf("Failed to create containerlab with the %s runtime: %s", runtimeName, err.Error())
	}
	provider.shared = shared

	return provider
}

func (p *Provider) Deploy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	return p.runtime.deploy(ctx, topologyFile, instanceName, onLog)
}

// Redeploy destroys the lab and deploys it again, like containerlab's redeploy command.
func (p *Provider) Redeploy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	if err := p.Destroy(ctx, topologyFile, instanceName, onLog); err != nil {
		return err
	}

	return p.Deploy(ctx, topologyFile, instanceName, onLog)
}

func (p *Provider) Destroy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	return p.runtime.destroy(ctx, topologyFile, instanceName, onLog)
}

// Release removes the management network that destroying the lab left, which only the labs on Docker have. That's a
// network still in use when the lab was destroyed, or one that an earlier version of Antimony didn't remove.
func (p *Provider) Release(ctx context.Context, instanceName string) error {
	allocator, ok := p.runtime.(mgmtAllocator)
	if !ok {
		return nil
	}

	return allocator.removeMgmtNetwork(ctx, instanceName)
}

func (p *Provider) InspectLabs(
	ctx context.Context,
	onLog deployment.LogFunc,
) (map[string][]deployment.InspectContainer, error) {
	containers, err := p.runtime.getContainers(withClabLog(ctx, onLog), "")
	if err != nil {
		return nil, err
	}

	labs := map[string][]deployment.InspectContainer{}
	for i := range containers {
		container := toInspectContainer(&containers[i])
		labs[container.LabName] = append(labs[container.LabName], container)
	}

	return labs, nil
}

func (p *Provider) InspectLab(
	ctx context.Context,
	_ string,
	instanceName string,
	onLog deployment.LogFunc,
) ([]deployment.InspectContainer, error) {
	// A node without a container is just missing, instead of failing the inspection of the whole lab
	containers, err := p.runtime.getContainers(withClabLog(ctx, onLog), instanceName)
	if err != nil {
		return nil, err
	}
	if len(containers) == 0 {
		return nil, fmt.Errorf("%w: %s", utils.ErrLabNotRunning, instanceName)
	}

	return lo.Map(containers, func(container clabruntime.GenericContainer, _ int) deployment.InspectContainer {
		return toInspectContainer(&container)
	}), nil
}

func (p *Provider) InspectNode(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	nodeName string,
	onLog deployment.LogFunc,
) (deployment.InspectContainer, error) {
	containers, err := p.InspectLab(ctx, topologyFile, instanceName, onLog)
	if err != nil {
		return deployment.InspectContainer{}, err
	}

	node, ok := lo.Find(
		containers,
		func(container deployment.InspectContainer) bool { return container.Name == nodeName },
	)
	if !ok {
		return deployment.InspectContainer{}, fmt.Errorf("%w: %s/%s", utils.ErrNodeNotFound, instanceName, nodeName)
	}

	return node, nil
}

func (p *Provider) Exec(
	ctx context.Context,
	instanceName string,
	nodeName string,
	cmd []string,
) (string, int, error) {
	container, err := findRunningNode(ctx, p.runtime, instanceName, nodeName)
	if err != nil {
		return "", 0, err
	}

	return p.runtime.exec(ctx, container, instanceName, nodeName, cmd)
}

func (p *Provider) ExecInteractive(
	ctx context.Context,
	instanceName string,
	nodeName string,
	cmd []string,
) (deployment.ShellExecSession, error) {
	if _, err := findRunningNode(ctx, p.runtime, instanceName, nodeName); err != nil {
		return nil, err
	}

	return session.Start(ctx, cmd, func(ctx context.Context, streams clablabruntime.AttachStreams) error {
		return p.shared.ExecAttached(ctx, cmd, true, streams, nodeListOptions(instanceName, nodeName)...)
	})
}

func (p *Provider) DialNode(ctx context.Context, instanceName string, nodeName string, port int) (net.Conn, error) {
	container, err := findRunningNode(ctx, p.runtime, instanceName, nodeName)
	if err != nil {
		return nil, err
	}

	return p.runtime.dialNode(ctx, container, instanceName, nodeName, port)
}

func (p *Provider) RegisterListener(
	ctx context.Context,
	onUpdate func(instanceName string, nodeName string),
) error {
	events := &utils.LineWriter{OnLine: func(line string) {
		var event clabEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			log.Warn("Failed to read a containerlab event", "err", err)
			return
		}

		// Containerlab labels the containers with their lab and node, which their events carry
		changesNode := nodeChangingEvents[event.Action] || strings.HasPrefix(event.Action, "health_status")
		if event.Type == "container" && changesNode {
			if nodeName := event.Attributes[clabconstants.NodeName]; nodeName != "" {
				onUpdate(event.Attributes[clabconstants.Containerlab], nodeName)
			}
		}
	}}

	for {
		// The stream ends when Docker restarts or the connection to it or the cluster breaks, so it is requested again
		err := clabevents.Stream(ctx, clabevents.Options{
			Format:      "json",
			Runtime:     p.runtimeName,
			ClabOptions: p.clabOptions(),
			Writer:      events,
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}

		log.Warn("Containerlab's event stream ended, requesting it again", "err", err)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(eventStreamRetryDelay):
		}
	}
}

func (p *Provider) ReadNodeStats(
	ctx context.Context,
	instanceName string,
	nodeName string,
) (*deployment.NodeStats, error) {
	return p.runtime.readStats(ctx, instanceName, nodeName)
}

func (p *Provider) OpenCapture(
	ctx context.Context,
	instanceName string,
	nodeName string,
	interfaceName string,
) (deployment.CaptureSource, error) {
	if _, err := findRunningNode(ctx, p.runtime, instanceName, nodeName); err != nil {
		return nil, err
	}

	clab, err := p.createClabForLab(instanceName)
	if err != nil {
		return nil, err
	}

	return capture.Open(ctx, func(ctx context.Context, w io.Writer) error {
		return clab.Capture(ctx, clablabruntime.CaptureRequest{
			Name:    instanceName,
			Targets: []clablabruntime.CaptureTarget{{Node: nodeName, Interface: interfaceName}},
		}, w)
	})
}

func (p *Provider) StartNode(ctx context.Context, instanceName string, nodeName string) error {
	return p.runNodeLifecycle(ctx, (*clabcore.CLab).StartNodes, instanceName, nodeName)
}

func (p *Provider) StopNode(ctx context.Context, instanceName string, nodeName string) error {
	return p.runNodeLifecycle(ctx, (*clabcore.CLab).StopNodes, instanceName, nodeName)
}

func (p *Provider) RestartNode(ctx context.Context, instanceName string, nodeName string) error {
	return p.runNodeLifecycle(ctx, (*clabcore.CLab).RestartNodes, instanceName, nodeName)
}

func (p *Provider) StreamContainerLogs(
	ctx context.Context,
	instanceName string,
	nodeName string,
	onLog deployment.LogFunc,
) error {
	if _, err := findNode(ctx, p.runtime, instanceName, nodeName); err != nil {
		return err
	}

	// Containerlab finds the node by the name of its lab
	clab, err := p.createClab(clabcore.WithTopologyName(instanceName))
	if err != nil {
		return err
	}

	go func() {
		output := &utils.LineWriter{OnLine: onLog.Log}
		options := clabcore.NodeLogOptions{NodeName: nodeName, Follow: true, Timestamps: true}

		if err := clab.NodeLogs(ctx, options, output, output); err != nil && ctx.Err() == nil {
			log.Warn("Log stream of a node ended", "instance", instanceName, "node", nodeName, "err", err)
		}
	}()

	return nil
}

func (p *Provider) GetNetworkInterfaces(
	ctx context.Context,
	instanceName string,
	nodeName string,
) ([]deployment.NodeInterface, error) {
	container, err := findRunningNode(ctx, p.runtime, instanceName, nodeName)
	if err != nil {
		return nil, err
	}

	return p.runtime.getInterfaces(ctx, container, instanceName, nodeName)
}

// mgmtAllocator is a clabRuntime that gives every lab a management network of its own.
type mgmtAllocator interface {
	mgmtNetwork(ctx context.Context, instanceName string) (mgmt.Subnets, error)
	removeMgmtNetwork(ctx context.Context, instanceName string) error
}

// MgmtNetwork returns the subnets of a lab's management network, which it creates if the lab doesn't have one yet.
// Programs that write the lab's topology themselves, like netlab, need them before the topology exists. Only the labs on
// Docker have a management network of their own, ok is false for the labs in the cluster.
func (p *Provider) MgmtNetwork(ctx context.Context, instanceName string) (mgmt.Subnets, bool, error) {
	allocator, ok := p.runtime.(mgmtAllocator)
	if !ok {
		return mgmt.Subnets{}, false, nil
	}

	subnets, err := allocator.mgmtNetwork(ctx, instanceName)
	return subnets, true, err
}

// RuntimeName is the name of containerlab's runtime the provider deploys the labs with.
func (p *Provider) RuntimeName() string {
	return p.runtimeName
}

// createClab creates a containerlab instance with the provider's clabRuntime.
func (p *Provider) createClab(options ...clabcore.ClabOption) (*clabcore.CLab, error) {
	return clabcore.NewContainerLab(append(p.clabOptions(), options...)...)
}

// clabOptions are the options of every containerlab instance, its clabRuntime.
func (p *Provider) clabOptions() []clabcore.ClabOption {
	return []clabcore.ClabOption{
		clabcore.WithTimeout(p.timeout),
		clabcore.WithRuntime(p.runtimeName, &clabruntime.RuntimeConfig{Timeout: p.timeout}),
	}
}

// createClabForLab creates a containerlab instance for a deployed lab.
func (p *Provider) createClabForLab(instanceName string) (*clabcore.CLab, error) {
	return p.createClab(p.runtime.getLabOptions(instanceName)...)
}

// findNode returns the container of a node of a lab, running or not.
func findNode(
	ctx context.Context,
	runtime clabRuntime,
	instanceName string,
	nodeName string,
) (*clabruntime.GenericContainer, error) {
	containers, err := runtime.getContainers(ctx, instanceName)
	if err != nil {
		return nil, err
	}

	for i := range containers {
		if containers[i].Labels[clabconstants.NodeName] == nodeName {
			return &containers[i], nil
		}
	}

	return nil, fmt.Errorf("%w: %s/%s", utils.ErrNodeNotFound, instanceName, nodeName)
}

// findRunningNode returns the container of a node of a lab, which has to run.
func findRunningNode(
	ctx context.Context,
	runtime clabRuntime,
	instanceName string,
	nodeName string,
) (*clabruntime.GenericContainer, error) {
	container, err := findNode(ctx, runtime, instanceName, nodeName)
	if err != nil {
		return nil, err
	}

	if container.State != clablabruntime.ContainerStateRunning {
		return nil, fmt.Errorf("%w: %s/%s", utils.ErrNodeNotRunning, instanceName, nodeName)
	}

	return container, nil
}

// runNodeLifecycle runs a containerlab node lifecycle command, such as StartNodes, on a node of a lab.
func (p *Provider) runNodeLifecycle(
	ctx context.Context,
	command func(clab *clabcore.CLab, ctx context.Context, nodeNames []string) error,
	instanceName string,
	nodeName string,
) error {
	// Containerlab only reports an unknown node once it loaded the lab
	if _, err := findNode(ctx, p.runtime, instanceName, nodeName); err != nil {
		return err
	}

	clab, err := p.createClabForLab(instanceName)
	if err != nil {
		return err
	}

	return command(clab, ctx, []string{nodeName})
}

// containerStates maps the states containerlab reports for the containers of the nodes onto deployment.NodeState: Docker's
// container statuses, and with clabernetes the container states of the nodes or the states of the nodes themselves.
var containerStates = map[string]deployment.NodeState{
	"created":    deployment.NodeStates.Stopped,
	"exited":     deployment.NodeStates.Stopped,
	"dead":       deployment.NodeStates.Stopped,
	"paused":     deployment.NodeStates.Stopped,
	"stopped":    deployment.NodeStates.Stopped,
	"restarting": deployment.NodeStates.Starting,
	"partial":    deployment.NodeStates.Starting,
	"unknown":    deployment.NodeStates.Starting,
	"running":    deployment.NodeStates.Running,
	"removing":   deployment.NodeStates.Stopping,
	"stopping":   deployment.NodeStates.Stopping,
}

// parseContainerState maps the state containerlab reports for a container onto a deployment.NodeState.
func parseContainerState(raw string) deployment.NodeState {
	normalised := strings.ToLower(strings.TrimSpace(raw))
	if fields := strings.Fields(normalised); len(fields) > 0 {
		normalised = fields[0]
	}

	state, ok := containerStates[normalised]
	if !ok {
		log.Warn("Unknown container state, treating as stopped", "state", raw)

		return deployment.NodeStates.Stopped
	}

	return state
}

// nodeState is the state of the node of a container. A running container whose health check hasn't passed yet is
// still starting, the nodes in the cluster are reported like that until they are ready.
func nodeState(container *clabruntime.GenericContainer) deployment.NodeState {
	state := parseContainerState(container.State)
	if state == deployment.NodeStates.Running && strings.Contains(container.Status, "health: starting") {
		return deployment.NodeStates.Starting
	}

	return state
}

// toInspectContainer describes a container of a lab, named like the topology names its node. Internal containers, such
// as the namespace holders of SR Linux nodes, are named after their node, e.g. srl1-netns.
func toInspectContainer(container *clabruntime.GenericContainer) deployment.InspectContainer {
	inspect := deployment.InspectContainer{
		Name:        container.Labels[clabconstants.NodeName],
		LabName:     container.Labels[clabconstants.Containerlab],
		LabPath:     container.Labels[clabconstants.TopoFile],
		Image:       container.Image,
		State:       nodeState(container),
		ContainerId: container.ShortID,
		IPv4Address: extractIPAddress(container.GetContainerIPv4()),
		IPv6Address: extractIPAddress(container.GetContainerIPv6()),
	}

	if len(container.Names) > 0 {
		inspect.ContainerName = container.Names[0]
	}

	return inspect
}
