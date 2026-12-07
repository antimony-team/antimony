package clab

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/charmbracelet/log"
	clabcore "github.com/srl-labs/containerlab/core"
	clabexec "github.com/srl-labs/containerlab/exec"
	clabruntime "github.com/srl-labs/containerlab/runtime"
	clabdocker "github.com/srl-labs/containerlab/runtime/docker"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab/mgmt"
	"github.com/antimony-team/antimony/server/src/deployment/clab/stats"
	"github.com/antimony-team/antimony/server/src/utils"
	"github.com/antimony-team/antimony/server/src/utils/serverlog"
)

// dockerRuntime deploys the labs to this host's Docker. The nodes are containers on this host, Antimony reaches them on
// their management addresses and reads their stats from the host.
type dockerRuntime struct {
	clab *clabcore.CLab
	// createClab creates a containerlab instance with the provider's runtime
	createClab func(options ...clabcore.ClabOption) (*clabcore.CLab, error)

	// mgmt gives the labs management networks of their own
	mgmt *mgmt.Allocator

	stats *stats.Reader[stats.NodeRef]
}

// CreateDockerProvider creates a provider that deploys the labs on this host's Docker.
func CreateDockerProvider(mgmtConfig config.MgmtConfig) *Provider {
	provider := createProvider(clabdocker.RuntimeName, 2*time.Minute)

	docker, ok := provider.shared.Runtimes[clabdocker.RuntimeName].(*clabdocker.DockerRuntime)
	if !ok || docker.Client == nil {
		log.Fatalf("Failed to get the Docker client of containerlab")
	}

	runtime := &dockerRuntime{
		clab:       provider.shared,
		createClab: provider.createClab,
		mgmt:       mgmt.CreateAllocator(docker.Client, mgmtConfig),
	}
	runtime.stats = stats.CreateReader(stats.CreateDockerSampler(runtime.targetResolver))
	provider.runtime = runtime

	return provider
}

// deploy for docker gives the lab a management network of its own before containerlab deploys it.
// Containerlab expands the environment variables of the topology, only with the ones of topologyEnvironment.
func (r *dockerRuntime) deploy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	if err := r.mgmt.Ensure(ctx, topologyFile, instanceName, onLog); err != nil {
		return err
	}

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
// Containerlab leaves the lab's management network, which is removed afterward. If another lab still uses it as its
// management network, it stays until the lab is deleted.
func (r *dockerRuntime) destroy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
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

	if err := clab.Destroy(withClabLog(ctx, onLog)); err != nil {
		return err
	}

	if err := r.mgmt.Remove(ctx, instanceName); err != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.WarningLevel,
			"Failed to remove management network",
			"network", instanceName,
			"err", err.Error(),
		))
	}

	return nil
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

	return r.clab.ListContainers(ctx, options...)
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

// mgmtNetwork returns the subnets of a lab's management network, which it creates if the lab doesn't have one yet.
func (r *dockerRuntime) mgmtNetwork(ctx context.Context, instanceName string) (mgmt.Subnets, error) {
	return r.mgmt.Network(ctx, instanceName)
}

// removeMgmtNetwork removes the lab's management network, if destroying the lab left it.
func (r *dockerRuntime) removeMgmtNetwork(ctx context.Context, instanceName string) error {
	return r.mgmt.Remove(ctx, instanceName)
}
