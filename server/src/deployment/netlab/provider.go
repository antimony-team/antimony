// Package netlab deploys netlab topologies. It isn't a runtime of its own but wraps the server's deployment provider
// (containerlab on Docker or clabernetes, or the dummy): netlab create turns a netlab topology into a containerlab
// topology that the wrapped provider deploys, and netlab up and netlab down do what's needed before and after the
// deploy and the destroy. Only the labs of netlab topologies use it.
package netlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/storage"
	"github.com/antimony-team/antimony/server/src/utils"
)

const (
	// statusFileName is netlab's status file of a lab, in its run directory. netlab keeps the labs it starts in one status
	// file per user by default, where every lab has the same instance id and the second lab would conflict with the first.
	statusFileName = "netlab.status.yaml"

	// OutputBridgePrefix starts the names of the bridges in a topology's netlab output, e.g. topology_1 for the first LAN.
	// netlab names bridges after the lab, and the output has no lab, so it's created with this as the lab name. The
	// names then don't depend on the topology's name, and a lab of the topology can rename them to its own.
	OutputBridgePrefix = "topology"

	// bridgePrefixLength is how much of the lab name netlab puts in the names of the bridges, since the name of a Linux
	// interface has at most 15 characters.
	bridgePrefixLength = 10

	// multilabIdLength is how much of the lab name is the lab's multilab id. netlab names the host side of every link to
	// a LAN's bridge bni<id>n<node>i<interface>, which leaves 4 of the 15 characters for the id.
	multilabIdLength = 4
)

type (
	// Provider deploys netlab topologies with the provider it wraps, which deploys the containerlab topology netlab
	// generates. A deployed netlab lab is a containerlab lab, so everything but deploying and destroying it, such as
	// inspecting, exec, shells, stats and captures, is the wrapped provider's.
	Provider struct {
		deployment.Provider

		// netlabProvider is the name of netlab's provider that generates the containerlab topology for the runtime.
		netlabProvider string
	}

	// LabOptions are what netlab create gets for a lab.
	LabOptions struct {
		InstanceName string

		// Subnets are the lab's own management subnets, if it has any
		Subnets deployment.MgmtSubnets
	}
)

// Check reports an error if netlab doesn't run on the server.
func (p *Provider) Check(ctx context.Context) error {
	if output, err := exec.CommandContext(ctx, "netlab", "version").CombinedOutput(); err != nil {
		return fmt.Errorf("netlab version: %w: %s", err, output)
	}

	output, err := exec.CommandContext(ctx, "netlab", "up", "--help").CombinedOutput()
	if err != nil {
		return fmt.Errorf("netlab up --help: %w: %s", err, output)
	}

	return nil
}

// Create runs netlab create in a directory, where netlab writes the containerlab topology, its transformed topology
// without its defaults to netlab.json, and its other files. netlab finds the topology's templates and plugins next to
// the netlab topology file. netlab failing is the topology's fault, the error has netlab's output.
//
// A lab runs it once when it's created, in its run directory, and its nodes are the nodes of the generated topology.
// netlab names the containers and bridges after the lab's instance name. A lab with management subnets of its own gets
// a network named after it and the subnets as netlab's defaults, which the netlab topology can override. netlab's
// default network would be the same for every lab. Without a lab, the topology is named OutputBridgePrefix, so that its
// bridges always have the same names, and keeps its own network.
func (p *Provider) Create(
	ctx context.Context,
	netlabTopologyFile string,
	directory string,
	lab *LabOptions,
) error {
	args := []string{
		"create", netlabTopologyFile,
		"-p", p.netlabProvider,
		"-s", "defaults.lab_status_file=" + filepath.Join(directory, statusFileName),
		"-s", "defaults.providers." + p.netlabProvider + ".config=" + storage.ClabTopologyFile,
		"-s", "defaults.netlab.create.output.json.options=nodefault",
		"-s", "defaults.netlab.create.output.json.output=" + storage.NetlabJsonFile,
	}

	if lab == nil {
		args = append(args, "-s", "name="+OutputBridgePrefix)
	} else {
		args = append(args,
			"-s", "name="+lab.InstanceName,
			"-s", "defaults.multilab.id="+GetMultilabId(lab.InstanceName),
		)

		if lab.Subnets.IPv4.IsValid() {
			args = append(args,
				"-s", "addressing.mgmt._network="+lab.InstanceName,
				"-s", "defaults.addressing.mgmt.ipv4="+lab.Subnets.IPv4.String(),
			)
		}

		if lab.Subnets.IPv6.IsValid() {
			args = append(args, "-s", "defaults.addressing.mgmt.ipv6="+lab.Subnets.IPv6.String())
		}
	}

	var output []string
	if err := runNetlabCmd(ctx, directory, func(line string) {
		output = append(output, line)
	}, args...); err != nil {
		// netlab exits with an error when it fails on the topology, anything else is a problem of the server
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &utils.NetlabCreateError{Output: strings.Join(output, "\n")}
		}

		return err
	}

	return nil
}

// Deploy deploys the containerlab topology and calls the necessary netlab up phases.
func (p *Provider) Deploy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	runDir := filepath.Dir(topologyFile)
	netlabPreStartArgs := []string{"up", "--snapshot", "--phase", "pre-start"}
	netlabPostStartArgs := []string{"up", "--snapshot", "--phase", "post-start,config"}

	// Netlab's pre-start call
	if err := runNetlabCmd(ctx, runDir, onLog, netlabPreStartArgs...); err != nil {
		return err
	}

	if err := p.Provider.Deploy(ctx, topologyFile, instanceName, onLog); err != nil {
		return err
	}

	// Netlab's post-start call
	if err := runNetlabCmd(ctx, runDir, onLog, netlabPostStartArgs...); err != nil {
		return err
	}

	return nil
}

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

// Destroy destroys the containerlab topology and calls the necessary netlab down phases.
// Note: The lab is destroyed even if netlab fails, so that its nodes don't stay behind. netlab's errors are returned
// afterwards.
func (p *Provider) Destroy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	runDir := filepath.Dir(topologyFile)

	// Netlab's pre-stop call
	preStopErr := runNetlabCmd(ctx, runDir, onLog, "down", "--phase", "pre-stop")

	if err := p.Provider.Destroy(ctx, topologyFile, instanceName, onLog); err != nil {
		return errors.Join(preStopErr, err)
	}

	// Netlab's post-stop call
	postStopErr := runNetlabCmd(ctx, runDir, onLog, "down", "--phase", "post-stop")

	return errors.Join(preStopErr, postStopErr)
}

// GetBridgePrefix returns the part of a lab's name that netlab names the bridges of the lab's LANs after. The bridges
// are on the host, so two labs whose names share it would share their bridges.
func GetBridgePrefix(labName string) string {
	return labName[:min(len(labName), bridgePrefixLength)]
}

// GetMultilabId returns the multilab id of a lab, the end of its bridge prefix. netlab names the host side of every
// link to a LAN's bridge after it, so labs need different ones, and labs with different ones have different bridges
// too. netlab drops the leading zeros of an id of only digits, which keeps the ids different.
func GetMultilabId(labName string) string {
	prefix := GetBridgePrefix(labName)
	return prefix[max(len(prefix)-multilabIdLength, 0):]
}

// GetBridgeName returns the name netlab gives the bridge of the LAN with the link index in a lab.
func GetBridgeName(labName string, linkIndex string) string {
	return GetBridgePrefix(labName) + "_" + linkIndex
}

// StripInput removes the input from netlab's transformed topology, the paths of the files netlab read, which are paths
// on the server. The keys stay sorted, like netlab sorts them.
func StripInput(netlabJson []byte) (json.RawMessage, error) {
	var topology map[string]json.RawMessage
	if err := json.Unmarshal(netlabJson, &topology); err != nil {
		return nil, err
	}

	delete(topology, "input")

	return json.Marshal(topology)
}

func runNetlabCmd(ctx context.Context, dir string, onLog deployment.LogFunc, args ...string) error {
	cmd := exec.CommandContext(ctx, "netlab", args...)
	cmd.Dir = dir
	// netlab writes its messages with rich, which has a format of its own for terminals, wrapped at their width. Its
	// output goes to a pipe, but FORCE_COLOR in the server's environment would make rich write for a terminal anyway,
	// and the interface reads netlab's errors from the plain format.
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TTY_COMPATIBLE=0")

	output := &utils.LineWriter{OnLine: onLog.Log}
	cmd.Stdout = output
	cmd.Stderr = output

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("netlab %s: %w", strings.Join(args, " "), err)
	}

	return nil
}
