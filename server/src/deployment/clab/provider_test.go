package clab

import (
	"context"
	"encoding"
	"encoding/json"
	"net/netip"
	"testing"

	"github.com/charmbracelet/log"
	clabconstants "github.com/srl-labs/containerlab/constants"
	clabruntime "github.com/srl-labs/containerlab/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/deployment"
)

/*
 * The provider mostly passes calls on to containerlab, which the e2e tests cover. These tests cover what Antimony
 * does itself: describing containerlab's containers, the logs, the interactive sessions and the topology deployed to
 * clabernetes. The management networks are in mgmt/mgmt_test.go.
 */

/*
 * Describing containerlab's containers.
 *
 * Containerlab lists the containers of the labs, which the provider describes as the shared
 * deployment.InspectContainer type. That translation is pure, so it is covered directly.
 */

// labContainer is a container of a node of a lab as containerlab lists it. The addresses carry their prefix length,
// an empty one means the container has none.
func labContainer(lab, node, state, ipv4, ipv6 string) clabruntime.GenericContainer {
	container := clabruntime.GenericContainer{
		Names:   []string{"clab-" + lab + "-" + node},
		ShortID: "c-" + node,
		Image:   "alpine:latest",
		State:   state,
		Labels: map[string]string{
			clabconstants.Containerlab: lab,
			clabconstants.NodeName:     node,
			clabconstants.TopoFile:     "/opt/antimony/run/" + lab + "/topology.clab.yaml",
		},
	}

	if prefix, err := netip.ParsePrefix(ipv4); err == nil {
		container.NetworkSettings.IPv4addr = prefix.Addr().String()
		container.NetworkSettings.IPv4pLen = prefix.Bits()
	}
	if prefix, err := netip.ParsePrefix(ipv6); err == nil {
		container.NetworkSettings.IPv6addr = prefix.Addr().String()
		container.NetworkSettings.IPv6pLen = prefix.Bits()
	}

	return container
}

/*
 * parseContainerState
 */

func TestParseContainerState_MapsEveryKnownDockerStatus(t *testing.T) {
	cases := map[string]deployment.NodeState{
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

	// Every entry in the lookup table must be covered, so a new status added there without a test
	// shows up as a missing case rather than passing silently.
	require.Len(t, cases, len(containerStates), "every containerStates entry must be covered here")

	for status, expected := range cases {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, expected, parseContainerState(status))
		})
	}
}

func TestParseContainerState_IsCaseInsensitive(t *testing.T) {
	for _, status := range []string{"RUNNING", "Running", "rUnNiNg"} {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, deployment.NodeStates.Running, parseContainerState(status))
		})
	}
}

func TestParseContainerState_TrimsSurroundingWhitespace(t *testing.T) {
	for _, status := range []string{" running", "running ", "\trunning\n"} {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, deployment.NodeStates.Running, parseContainerState(status))
		})
	}
}

func TestParseContainerState_UsesOnlyTheFirstWord(t *testing.T) {
	// Docker sometimes decorates the status with detail. Only the leading word is the state.
	cases := map[string]deployment.NodeState{
		"running (healthy)":         deployment.NodeStates.Running,
		"exited (0) 2 minutes ago":  deployment.NodeStates.Stopped,
		"restarting (1) 5 secs ago": deployment.NodeStates.Starting,
	}

	for status, expected := range cases {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, expected, parseContainerState(status))
		})
	}
}

func TestParseContainerState_UnknownStatusIsTreatedAsStopped(t *testing.T) {
	// Failing closed matters: an unrecognised status must not make a dead node look alive.
	for _, status := range []string{"", "   ", "nonsense", "up", "Up 2 hours"} {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, deployment.NodeStates.Stopped, parseContainerState(status))
		})
	}
}

/*
 * toInspectContainer
 */

func TestToInspectContainer_CarriesEveryField(t *testing.T) {
	container := labContainer("demo-lab", "srl1", "running", "172.20.20.3/24", "3fff:172:20:20::3/64")
	container.Image = "ghcr.io/nokia/srlinux:latest"

	assert.Equal(t, deployment.InspectContainer{
		Name:          "srl1",
		LabName:       "demo-lab",
		LabPath:       "/opt/antimony/run/demo-lab/topology.clab.yaml",
		Image:         "ghcr.io/nokia/srlinux:latest",
		State:         deployment.NodeStates.Running,
		ContainerId:   "c-srl1",
		ContainerName: "clab-demo-lab-srl1",
		IPv4Address:   "172.20.20.3",
		IPv6Address:   "3fff:172:20:20::3",
	}, toInspectContainer(&container), "the addresses are reported without their prefix length")
}

func TestToInspectContainer_NamesTheNodeByItsLabelNotItsContainer(t *testing.T) {
	// A custom prefix, or none, changes the container's name but not its node's
	container := labContainer("demo-lab", "srl1", "running", "", "")
	container.Names = []string{"my-prefix-srl1"}

	converted := toInspectContainer(&container)

	assert.Equal(t, "srl1", converted.Name)
	assert.Equal(t, "my-prefix-srl1", converted.ContainerName)
}

// holderContainer is the internal container that holds the network namespace of a node, like the one of an SR Linux node
func holderContainer(lab, node, ipv4, ipv6 string) clabruntime.GenericContainer {
	container := labContainer(lab, node+"-netns", "running", ipv4, ipv6)
	container.Labels[clabconstants.InternalNode] = "true"
	container.Labels[clabconstants.RootNodeName] = node

	return container
}

func TestWithHolderAddresses_NodeGetsTheAddressesOfItsHolder(t *testing.T) {
	containers := withHolderAddresses([]clabruntime.GenericContainer{
		labContainer("demo-lab", "srl1", "running", "", ""),
		holderContainer("demo-lab", "srl1", "172.20.20.3/24", "3fff:172:20:20::3/64"),
		labContainer("demo-lab", "host1", "running", "172.20.20.4/24", ""),
	})

	node := toInspectContainer(&containers[0])
	assert.Equal(t, "172.20.20.3", node.IPv4Address, "the node is reachable on the address of its holder")
	assert.Equal(t, "3fff:172:20:20::3", node.IPv6Address)
	assert.Equal(t, "172.20.20.3", toInspectContainer(&containers[1]).IPv4Address, "the holder keeps its addresses")
	assert.Equal(t, "172.20.20.4", toInspectContainer(&containers[2]).IPv4Address, "other nodes keep their own")
}

func TestWithHolderAddresses_TakesTheHolderOfTheNodesLab(t *testing.T) {
	containers := withHolderAddresses([]clabruntime.GenericContainer{
		labContainer("lab-a", "srl1", "running", "", ""),
		labContainer("lab-b", "srl1", "running", "", ""),
		holderContainer("lab-b", "srl1", "10.200.1.3/24", ""),
		holderContainer("lab-a", "srl1", "10.200.0.3/24", ""),
	})

	assert.Equal(t, "10.200.0.3", toInspectContainer(&containers[0]).IPv4Address)
	assert.Equal(t, "10.200.1.3", toInspectContainer(&containers[1]).IPv4Address)
}

func TestToInspectContainer_ReportsAContainerWithoutAddressesWithNone(t *testing.T) {
	container := labContainer("demo-lab", "host1", "exited", "", "")

	converted := toInspectContainer(&container)

	assert.Empty(t, converted.IPv4Address, `containerlab's "N/A" must become an empty address`)
	assert.Empty(t, converted.IPv6Address)
	assert.Equal(t, deployment.NodeStates.Stopped, converted.State, `"exited" must become stopped`)
}

func TestBareAddress_KeepsAddressesItCannotParse(t *testing.T) {
	assert.Equal(t, "172.20.20.3", extractIPAddress("172.20.20.3"), "an address without a prefix length stays")
	assert.Equal(t, "not an address", extractIPAddress("not an address"), "an unknown format is passed on unchanged")
}

/*
 * The invariant the refactor exists to protect.
 */

// TestInspectContainer_RoundTripsThroughJson is the regression guard for the bug that motivated
// moving the Docker status parsing into this package.
//
// deployment.NodeState used to carry an UnmarshalText (so containerlab's status strings could be decoded
// straight into deployment.InspectContainer) with no matching marshaller. encoding/json therefore wrote the
// state as a number and then refused to read that number back — "JSON value must be string type" —
// so a Go client could not decode the API's own response using the transport clabtypes, and
// transport.LabOut could not decode a payload it had produced itself.
func TestInspectContainer_RoundTripsThroughJson(t *testing.T) {
	original := deployment.InspectContainer{
		Name:          "srl1",
		LabName:       "demo-lab",
		LabPath:       "/opt/antimony/run/demo-lab/topology.clab.yaml",
		Image:         "ghcr.io/nokia/srlinux:latest",
		State:         deployment.NodeStates.Running,
		ContainerId:   "9f2a1c4e5b6d",
		ContainerName: "clab-demo-lab-srl1",
		IPv4Address:   "172.20.20.3/24",
		IPv6Address:   "3fff:172:20:20::3/64",
	}

	encoded, err := json.Marshal(original)
	require.NoError(t, err)

	// The wire format is the numeric enum, which is what the frontend already consumes.
	assert.Contains(t, string(encoded), `"state":2`)

	var decoded deployment.InspectContainer
	require.NoError(t, json.Unmarshal(encoded, &decoded),
		"the type must be able to decode its own output")

	assert.Equal(t, original, decoded)
}

func TestNodeState_RoundTripsForEveryState(t *testing.T) {
	for _, state := range []deployment.NodeState{
		deployment.NodeStates.Stopped,
		deployment.NodeStates.Starting,
		deployment.NodeStates.Running,
		deployment.NodeStates.Stopping,
	} {
		encoded, err := json.Marshal(state)
		require.NoError(t, err)

		var decoded deployment.NodeState
		require.NoErrorf(t, json.Unmarshal(encoded, &decoded), "state %d must round-trip", state)

		assert.Equal(t, state, decoded)
	}
}

// TestNodeState_TextMarshallingIsSymmetric pins the specific shape that caused the bug: a text
// unmarshaller without a matching marshaller.
//
// Either both or neither is fine. Implementing only UnmarshalText is what made encoding/json write
// a number and then refuse to read it, and this catches that combination directly rather than only
// through its symptom.
func TestNodeState_TextMarshallingIsSymmetric(t *testing.T) {
	var state deployment.NodeState

	_, hasUnmarshaler := any(&state).(encoding.TextUnmarshaler)
	_, hasMarshaler := any(&state).(encoding.TextMarshaler)

	assert.Falsef(
		t, hasUnmarshaler && !hasMarshaler,
		"deployment.NodeState implements TextUnmarshaler without TextMarshaler, which breaks JSON round-tripping",
	)
}

func TestNodeState_AHealthCheckThatHasNotPassedIsStillStarting(t *testing.T) {
	container := labContainer("demo", "srl1", "running", "", "")

	container.Status = "Up 3 seconds (health: starting)"
	assert.Equal(t, deployment.NodeStates.Starting, nodeState(&container), "Docker")

	container.Status = "health: starting"
	assert.Equal(t, deployment.NodeStates.Starting, nodeState(&container), "clabernetes before the node is ready")

	container.Status = "healthy"
	assert.Equal(t, deployment.NodeStates.Running, nodeState(&container))
}

/*
 * Containerlab's log
 */

func TestWithClabLog_SendsContainerlabsLogAsClabLines(t *testing.T) {
	logs := &logCollector{}
	ctx := withClabLog(context.Background(), logs.log)

	log.FromContext(ctx).Info("Creating lab directory", "path", "/run/demo")
	log.FromContext(ctx).Warn("Unable to load kernel module")
	log.FromContext(ctx).Debug("Not shown")

	lines := logs.all()
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], "INFO CLAB Creating lab directory path=/run/demo")
	assert.Contains(t, lines[1], "WARNING CLAB Unable to load kernel module")
}
