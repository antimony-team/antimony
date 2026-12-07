package clab

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/samber/lo"
	clabcore "github.com/srl-labs/containerlab/core"
	clablabruntime "github.com/srl-labs/containerlab/labruntime"
	clabruntime "github.com/srl-labs/containerlab/runtime"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab/stats"
)

// c9sRuntime deploys the labs to clabernetes in a Kubernetes cluster with containerlab's lab clabRuntime. The nodes run in
// pods, Antimony reaches them through the cluster.
type c9sRuntime struct {
	clab *clabcore.CLab

	// createClab creates a containerlab instance with the provider's runtime
	createClab func(options ...clabcore.ClabOption) (*clabcore.CLab, error)

	stats *stats.Reader[stats.NodeRef]
}

// CreateC9sProvider creates a provider that deploys the labs to clabernetes in the cluster of the current kubeconfig.
func CreateC9sProvider() *Provider {
	provider := createProvider(clablabruntime.ClabernetesRuntimeName, 15*time.Minute)

	c9s := &c9sRuntime{clab: provider.shared, createClab: provider.createClab}
	c9s.stats = stats.CreateReader[stats.NodeRef](stats.CreateRemoteSampler(c9s.startExecStream))
	provider.runtime = c9s

	return provider
}

// deploy deploys the nodes without services of their own, Antimony reaches them through the cluster. Nodes start fresh
// on every deployment, like on Docker, so they keep no storage that a destroy would leave behind. Containerlab expands
// the environment variables of the topology, only with the ones of topologyEnvironment. Clabernetes evaluates the
// startup-config templates and __IMPORT_ENVS in the cluster, with the environment of the lab's pods.
func (r *c9sRuntime) deploy(
	ctx context.Context,
	topologyFile string,
	_ string,
	onLog deployment.LogFunc,
) error {
	clab, err := r.createClab(
		clabcore.WithTopologyFileEnv(topologyEnv()),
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
	options.SetExposeType("None").SetNoPersistence(true)

	_, err = clab.Deploy(withClabLog(ctx, onLog), options)
	return err
}

// destroy finds the lab by its name. Cleanup also deletes the storage of the nodes and with it the lab's namespace,
// nothing of the lab is left.
func (r *c9sRuntime) destroy(
	ctx context.Context,
	_ string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	clab, err := r.createClab(clabcore.WithTopologyName(instanceName))
	if err != nil {
		return err
	}

	return clab.Destroy(withClabLog(ctx, onLog), clabcore.WithDestroyCleanup())
}

// getLabOptions find the lab by its name, the cluster knows its topology.
func (*c9sRuntime) getLabOptions(instanceName string) []clabcore.ClabOption {
	return []clabcore.ClabOption{clabcore.WithTopologyName(instanceName)}
}

func (r *c9sRuntime) getContainers(ctx context.Context, instanceName string) ([]clabruntime.GenericContainer, error) {
	if instanceName == "" {
		return r.clab.ListLabRuntimeContainers(ctx, true)
	}

	runtime := r.clab.LabRuntime
	request := clablabruntime.InspectRequest{Name: instanceName}

	if checker, ok := runtime.(clablabruntime.LabExistenceChecker); ok {
		exists, err := checker.LabExists(ctx, request)
		if err != nil || !exists {
			return nil, err
		}
	}

	lab, err := runtime.Inspect(ctx, request)
	if err != nil {
		return nil, err
	}

	return lo.Map(lab.Nodes, func(node clablabruntime.NodeState, _ int) clabruntime.GenericContainer {
		return r.clab.LabRuntimeContainer(lab, node)
	}), nil
}

func (r *c9sRuntime) exec(
	ctx context.Context,
	_ *clabruntime.GenericContainer,
	instanceName string,
	nodeName string,
	cmd []string,
) (string, int, error) {
	result, err := r.clab.LabRuntime.Exec(ctx, clablabruntime.ExecRequest{
		Name:     instanceName,
		NodeName: nodeName,
		Command:  cmd,
	})
	if err != nil {
		return "", 0, err
	}

	return execResultOutput(result), result.GetReturnCode(), nil
}

// dial reaches the node through a port forward.
func (r *c9sRuntime) dialNode(
	ctx context.Context,
	_ *clabruntime.GenericContainer,
	instanceName string,
	nodeName string,
	port int,
) (net.Conn, error) {
	forwarder, err := getLabRuntimeCapability[clablabruntime.NodePortForwarder](r.clab.LabRuntime, "dialing nodes")
	if err != nil {
		return nil, err
	}

	return forwarder.DialPort(ctx, clablabruntime.NodeRequest{Name: instanceName, Nodes: []string{nodeName}}, port)
}

func (r *c9sRuntime) getInterfaces(
	ctx context.Context,
	_ *clabruntime.GenericContainer,
	instanceName string,
	nodeName string,
) ([]deployment.NodeInterface, error) {
	inspector, err := getLabRuntimeCapability[clablabruntime.InterfaceInspector](
		r.clab.LabRuntime,
		"inspecting interfaces",
	)
	if err != nil {
		return nil, err
	}

	containers, err := inspector.InspectInterfaces(ctx, clablabruntime.NodeRequest{
		Name:  instanceName,
		Nodes: []string{nodeName},
	})
	if err != nil {
		return nil, err
	}

	var interfaces []deployment.NodeInterface
	for _, container := range containers {
		interfaces = append(interfaces, toNodeInterfaces(container.Interfaces)...)
	}

	return interfaces, nil
}

// readStats reads the stats of a node from a stream of samples that a script in the node writes.
func (r *c9sRuntime) readStats(
	ctx context.Context,
	instanceName string,
	nodeName string,
) (*deployment.NodeStats, error) {
	if _, err := findRunningNode(ctx, r, instanceName, nodeName); err != nil {
		return nil, err
	}

	return r.stats.Read(ctx, instanceName+"/"+nodeName, stats.NodeRef{InstanceName: instanceName, NodeName: nodeName})
}

// startExecStream runs cmd in a node and writes its output to w until it ends, for the stats sampler.
func (r *c9sRuntime) startExecStream(
	ctx context.Context,
	instanceName string,
	nodeName string,
	cmd []string,
	w io.Writer,
) error {
	attacher, err := getLabRuntimeCapability[clablabruntime.NodeAttacher](r.clab.LabRuntime, "attaching to nodes")
	if err != nil {
		return err
	}

	return attacher.Attach(ctx, clablabruntime.AttachRequest{
		Name:     instanceName,
		NodeName: nodeName,
		Command:  cmd,
	}, clablabruntime.AttachStreams{Stdout: w, Stderr: io.Discard})
}

// getLabRuntimeCapability returns the lab clabRuntime as the capability T, which not every lab clabRuntime has.
func getLabRuntimeCapability[T any](runtime clablabruntime.LabRuntime, what string) (T, error) {
	capability, ok := runtime.(T)
	if !ok {
		return capability, fmt.Errorf("the lab runtime does not support %s", what)
	}

	return capability, nil
}
