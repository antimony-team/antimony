package clab

import (
	"context"
	"net/netip"
	"os"
	"time"

	"github.com/charmbracelet/log"
	"github.com/samber/lo"
	clabconstants "github.com/srl-labs/containerlab/constants"
	clabcore "github.com/srl-labs/containerlab/core"
	clabexec "github.com/srl-labs/containerlab/exec"
	clabtypes "github.com/srl-labs/containerlab/types"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/utils"
	"github.com/antimony-team/antimony/server/src/utils/serverlog"
)

/*
 * Helpers of the provider, which runs containerlab as a library: on Docker and with its clabernetes lab runtime.
 */

// eventStreamRetryDelay is how long the listener waits before it requests an event stream that ended again.
var eventStreamRetryDelay = 2 * time.Second

// topologyEnvironment is the part of the server's environment that topologies can expand, the variables containerlab
// needs to run its helpers and to reach Docker with the server's registry logins. Containerlab expands environment
// variables in topologies, so anything else, such as the server's secrets, could be read through a topology.
var topologyEnvironment = []string{"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG"}

// topologyEnv creates the environment topologies expand their variables with, the variables of topologyEnvironment.
func topologyEnv() []string {
	return lo.FilterMap(topologyEnvironment, func(name string, _ int) (string, bool) {
		value, ok := os.LookupEnv(name)
		return name + "=" + value, ok
	})
}

// withClabLog returns a context whose logger sends what containerlab logs to the log of a lab, formatted like the
// output of containerlab's CLI.
func withClabLog(ctx context.Context, onLog deployment.LogFunc) context.Context {
	logger := log.NewWithOptions(&utils.LineWriter{OnLine: serverlog.FormatClabLog(onLog)}, log.Options{
		ReportTimestamp: true,
		TimeFormat:      time.TimeOnly,
		Level:           log.InfoLevel,
	})

	return log.WithContext(ctx, logger)
}

// extractIPAddress extracts IP address from containerlab's "<address>/<prefix length>".
// Containerlab's "N/A" becomes empty, anything else that isn't a prefix is kept as it is.
func extractIPAddress(raw string) string {
	if raw == "N/A" {
		return ""
	}

	if prefix, err := netip.ParsePrefix(raw); err == nil {
		return prefix.Addr().String()
	}

	return raw
}

// toNodeInterfaces turns containerlab's interfaces of a node into the shared ones, without the loopback.
func toNodeInterfaces(interfaces []*clabtypes.ContainerInterfaceDetails) []deployment.NodeInterface {
	result := make([]deployment.NodeInterface, 0, len(interfaces))
	for _, details := range interfaces {
		if details.InterfaceName == "lo" {
			continue
		}

		result = append(result, deployment.NodeInterface{
			Name:    details.InterfaceName,
			Address: details.InterfaceMAC,
			MTU:     details.InterfaceMTU,
			State:   details.InterfaceState,
		})
	}

	return result
}

// execResultOutput is the output of an exec, its stdout followed by its stderr.
func execResultOutput(result *clabexec.ExecResult) string {
	return result.GetStdOutString() + result.GetStdErrString()
}

// nodeListOptions select the container of a node of a lab. WithListNodeName matches the long name of a node, its
// container's name, so the node is found by its label.
func nodeListOptions(instanceName, nodeName string) []clabcore.ListOption {
	return []clabcore.ListOption{
		clabcore.WithListLabName(instanceName),
		clabcore.WithListFilter([]*clabtypes.GenericFilter{{
			FilterType: "label",
			Field:      clabconstants.NodeName,
			Operator:   "=",
			Match:      nodeName,
		}}),
	}
}
