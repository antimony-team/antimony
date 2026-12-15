package clab

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	clabconstants "github.com/srl-labs/containerlab/constants"
	clabcore "github.com/srl-labs/containerlab/core"
	clabexec "github.com/srl-labs/containerlab/exec"
	clabruntime "github.com/srl-labs/containerlab/runtime"
	clabdocker "github.com/srl-labs/containerlab/runtime/docker"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab/stats"
	"github.com/antimony-team/antimony/server/src/utils"
)

// dockerRuntime deploys the labs to this host's Docker. The nodes are containers on this host, Antimony reaches them on
// their management addresses and reads their stats from the host.
type dockerRuntime struct {
	clab *clabcore.CLab
	// createClab creates a containerlab instance with the provider's runtime
	createClab func(options ...clabcore.ClabOption) (*clabcore.CLab, error)

	stats *stats.Reader[stats.NodeRef]
}

// CreateDockerProvider creates a provider that deploys the labs on this host's Docker.
func CreateDockerProvider() *Provider {
	provider := createProvider(clabdocker.RuntimeName, 2*time.Minute)

	runtime := &dockerRuntime{
		clab:       provider.shared,
		createClab: provider.createClab,
	}
	runtime.stats = stats.CreateReader(stats.CreateDockerSampler(runtime.targetResolver))
	provider.runtime = runtime

	return provider
}

// deploy for docker deploys the lab with containerlab, which creates the lab's management network the topology sets.
// Containerlab expands the environment variables of the topology, only with the ones of topologyEnvironment.
func (r *dockerRuntime) deploy(
	ctx context.Context,
	topologyFile string,
	_ string,
	onLog deployment.LogFunc,
) error {
	clab, err := r.createClab(
		clabcore.WithTopologyEnv(topologyEnv()),
		clabcore.WithTopoPath(topologyFile, nil),
	)
	if err != nil {
		return err
	}

	// No limit means one worker per CPU
	options, err := clabcore.NewDeployOptions(0)
	if err != nil {
		return err
	}

	_, err = clab.Deploy(withClabLog(ctx, onLog), options)
	return err
}

// destroy loads the lab from its topology. The bind mounts of a lab that is destroyed don't have to exist anymore.
// Containerlab removes the lab's management network with it.
func (r *dockerRuntime) destroy(
	ctx context.Context,
	topologyFile string,
	_ string,
	onLog deployment.LogFunc,
) error {
	clab, err := r.createClab(
		clabcore.WithTopologyEnv(topologyEnv()),
		clabcore.WithTopoPath(topologyFile, nil),
		clabcore.WithSkippedBindsPathsCheck(),
	)
	if err != nil {
		return err
	}

	return clab.Destroy(withClabLog(ctx, onLog))
}

// getLabOptions load the topology file the lab's containers were deployed from, their label holds its path. The file's
// name is the lab's name, without the file containerlab only sets the name. Containerlab expands the environment
// variables of the topology, only with the ones of topologyEnvironment, the nodes' exec commands run again when they
// start.
func (*dockerRuntime) getLabOptions(instanceName string) []clabcore.ClabOption {
	return []clabcore.ClabOption{
		clabcore.WithTopologyEnv(topologyEnv()),
		clabcore.WithTopologyFromLab(instanceName, nil),
	}
}

// getContainers finds the containers of the labs by their labels, with the internal ones, like "containerlab inspect".
func (r *dockerRuntime) getContainers(
	ctx context.Context,
	instanceName string,
) ([]clabruntime.GenericContainer, error) {
	options := []clabcore.ListOption{clabcore.WithListclabLabelExists()}
	if instanceName != "" {
		options = append(options, clabcore.WithListLabName(instanceName))
	}

	containers, err := r.clab.ListContainers(ctx, options...)
	if err != nil {
		return nil, err
	}

	return withHolderAddresses(containers), nil
}

// withHolderAddresses gives the nodes that run in the network namespace of an internal holder container, like SR Linux,
// the management addresses of their holder. Their own containers share the holder's network and have none.
func withHolderAddresses(containers []clabruntime.GenericContainer) []clabruntime.GenericContainer {
	// Node names are only unique within a lab
	type nodeKey struct{ lab, node string }

	holders := map[nodeKey]clabruntime.GenericMgmtIPs{}
	for i := range containers {
		labels := containers[i].Labels
		if labels[clabconstants.InternalNode] == "true" && labels[clabconstants.RootNodeName] != "" {
			holders[nodeKey{labels[clabconstants.Containerlab], labels[clabconstants.RootNodeName]}] =
				containers[i].NetworkSettings
		}
	}

	for i := range containers {
		labels := containers[i].Labels
		addresses, ok := holders[nodeKey{labels[clabconstants.Containerlab], labels[clabconstants.NodeName]}]
		if ok && labels[clabconstants.InternalNode] != "true" {
			containers[i].NetworkSettings = addresses
		}
	}

	return containers
}

func (r *dockerRuntime) getInterfaces(
	ctx context.Context,
	container *clabruntime.GenericContainer,
	_ string,
	_ string,
) ([]deployment.NodeInterface, error) {
	interfaces, err := r.clab.ListContainerInterfaces(ctx, container)
	if err != nil {
		return nil, err
	}

	return toNodeInterfaces(interfaces.Interfaces), nil
}

func (*dockerRuntime) exec(
	ctx context.Context,
	container *clabruntime.GenericContainer,
	_ string,
	_ string,
	cmd []string,
) (string, int, error) {
	result, err := container.RunExec(ctx, clabexec.NewExecCmdFromSlice(cmd))
	if err != nil {
		return "", 0, err
	}

	return execResultOutput(result), result.GetReturnCode(), nil
}

// dialNode reaches the node on its management address, which containerlab knows even when the container is attached to
// more networks than its management network.
func (*dockerRuntime) dialNode(
	ctx context.Context,
	container *clabruntime.GenericContainer,
	instanceName string,
	nodeName string,
	port int,
) (net.Conn, error) {
	address := extractIPAddress(container.GetContainerIPv4())
	if address == "" {
		address = extractIPAddress(container.GetContainerIPv6())
	}
	if address == "" {
		return nil, fmt.Errorf("%w: %s/%s has no management address", utils.ErrNodeNotRunning, instanceName, nodeName)
	}

	return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)))
}

// readStats reads the stats of a node from the host's cgroups and /proc.
func (r *dockerRuntime) readStats(
	ctx context.Context,
	instanceName string,
	nodeName string,
) (*deployment.NodeStats, error) {
	return r.stats.Read(ctx, instanceName+"/"+nodeName, stats.NodeRef{InstanceName: instanceName, NodeName: nodeName})
}

// targetResolver gets the container of a running node and its process, which the stats of the node are read from.
func (r *dockerRuntime) targetResolver(
	ctx context.Context,
	instanceName string,
	nodeName string,
) (stats.DockerTarget, error) {
	container, err := findRunningNode(ctx, r, instanceName, nodeName)
	if err != nil {
		return stats.DockerTarget{}, err
	}

	if container.Pid <= 0 {
		return stats.DockerTarget{}, fmt.Errorf("%w: %s/%s", utils.ErrNodeNotRunning, instanceName, nodeName)
	}

	return stats.DockerTarget{ContainerID: container.ID, PID: container.Pid}, nil
}
