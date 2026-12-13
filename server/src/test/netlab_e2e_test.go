//go:build e2e

package test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vishvananda/netlink"

	"github.com/antimony-team/antimony/server/src/runtime/instance"
)

/*
 * netlab labs on a real provider. Antimony deploys the containerlab topology netlab generates itself, netlab up and
 * netlab down do everything before and after it.
 *
 * Run them with "task test-e2e-netlab". They need netlab with netlab up --phase, which isn't in a netlab release yet,
 * so the provider e2e tests leave them out.
 */

// newNetlabE2EEnv is a harness with netlab on a real provider. netlab must run the phases of netlab up and netlab down.
func newNetlabE2EEnv(t *testing.T) *e2eEnv {
	t.Helper()

	e := newE2EEnv(t, WithNetlab())
	if e.providerName != "containerlab" {
		t.Skip("netlab's c9s provider isn't released yet, so the config doesn't allow netlab with clabernetes")
	}
	require.NoError(t, e.Netlab.Check(t.Context()), "the netlab e2e tests need netlab with netlab up --phase")

	return e
}

// createNetlabLab creates a lab of a netlab topology through the API and returns its id. The lab is destroyed when the
// test ends.
func (e *e2eEnv) createNetlabLab(t *testing.T, topologyId string, name string) string {
	t.Helper()

	var labId string
	createLabOf(e.Harness, topologyId, name, e.Seed.Admin.Token).RequireOk(&labId)

	instanceName := e.instanceName(t, labId)
	topologyFile := e.Storage.GetLabFile(labId, clabDefinitionFile)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), e.timeout)
		defer cancel()

		if err := e.Netlab.Destroy(ctx, topologyFile, instanceName, nil); err != nil {
			t.Logf("cleaning up lab %s failed: %v", instanceName, err)
		}
	})

	return labId
}

// deployNetlabLab deploys a lab of the netlabTopology and waits until its nodes are ready.
func (e *e2eEnv) deployNetlabLab(t *testing.T, labId string) {
	t.Helper()

	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("log of lab %s:\n%s", labId, strings.Join(labLogLines(t, e.Harness, labId), "\n"))
		}
	})

	e.DeployLab(labId)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		nodes := e.nodes(labId)
		require.Len(c, nodes, 5)
		for _, node := range nodes {
			// The LAN's bridge has no container that could get ready
			if node.Kind != "bridge" {
				assert.Truef(c, node.IsReady, "%s isn't ready", node.Name)
			}
		}
	}, e.timeout, time.Second)
}

var ipv4AddressPattern = regexp.MustCompile(`inet (\d+\.\d+\.\d+\.\d+)/`)

// interfaceAddress returns the IPv4 address of a node's interface.
func (e *e2eEnv) interfaceAddress(t *testing.T, labId string, node string, intf string) string {
	t.Helper()

	out, code, err := e.Runtime.Exec(
		t.Context(),
		e.instanceName(t, labId),
		node,
		[]string{"ip", "-4", "addr", "show", intf},
	)
	require.NoError(t, err)
	require.Equalf(t, 0, code, "ip addr in %s failed: %s", node, out)

	match := ipv4AddressPattern.FindStringSubmatch(out)
	require.NotNilf(t, match, "%s of %s has no IPv4 address: %s", intf, node, out)

	return match[1]
}

func TestNetlabE2E_LabIsDeployedAndConfigured(t *testing.T) {
	e := newNetlabE2EEnv(t)
	labId := e.createNetlabLab(t, createNetlabTopology(t, e.Harness, netlabTopology), "netlab")

	e.deployNetlabLab(t, labId)

	assert.Equal(t, netlabNodes(t, e.Harness, labId), nodeNamesOf(t, e.InstanceService.GetInstance(labId)))
	assert.Equal(t, instance.InstanceStates.Running, e.InstanceService.GetInstance(labId).State)

	bridge := lanBridge(t, generatedTopologyFile(e.Harness, labId))
	link, err := netlink.LinkByName(bridge)
	require.NoError(t, err, "netlab must create the bridge of the LAN before the deploy")
	assert.Equal(t, "bridge", link.Type())

	// netlab configured the addresses of the LAN, which connects a and b through the bridge
	e.mustExec(t, labId, "a", "ping", "-c", "1", "-W", "2", e.interfaceAddress(t, labId, "b", "eth1"))

	e.DestroyLab(labId)
	assert.False(t, e.InstanceService.IsRunning(labId))

	_, err = netlink.LinkByName(bridge)
	var notFound netlink.LinkNotFoundError
	assert.ErrorAs(t, err, &notFound, "netlab must remove the bridge of the LAN once the lab is destroyed")
}

func TestNetlabE2E_LabCanBeRedeployed(t *testing.T) {
	e := newNetlabE2EEnv(t)
	labId := e.createNetlabLab(t, createNetlabTopology(t, e.Harness, netlabTopology), "netlab")
	e.deployNetlabLab(t, labId)

	e.deployNetlabLab(t, labId)

	assert.Equal(t, netlabNodes(t, e.Harness, labId), nodeNamesOf(t, e.InstanceService.GetInstance(labId)))
	assert.Equal(t, instance.InstanceStates.Running, e.InstanceService.GetInstance(labId).State)
	e.mustExec(t, labId, "a", "ping", "-c", "1", "-W", "2", e.interfaceAddress(t, labId, "b", "eth1"))
}

func TestNetlabE2E_LabsWithALanRunSideBySide(t *testing.T) {
	e := newNetlabE2EEnv(t)
	topologyId := createNetlabTopology(t, e.Harness, netlabTopology)
	first := e.createNetlabLab(t, topologyId, "first")
	second := e.createNetlabLab(t, topologyId, "second")

	// The links of both labs to their LAN's bridge have a side on the host, for the same nodes and interfaces
	e.deployNetlabLab(t, first)
	e.deployNetlabLab(t, second)

	for _, labId := range []string{first, second} {
		e.mustExec(t, labId, "a", "ping", "-c", "1", "-W", "2", e.interfaceAddress(t, labId, "b", "eth1"))
	}
}
