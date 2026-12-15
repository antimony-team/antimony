package test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/dummy"
	"github.com/antimony-team/antimony/server/src/deployment/netlab"
	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/domain/statusmessage"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/runtime/instance"
	"github.com/antimony-team/antimony/server/src/socket"
	"github.com/antimony-team/antimony/server/src/transport"
	"github.com/antimony-team/antimony/server/src/utils"
)

/*
 * Labs of netlab topologies on the dummy. They run the real netlab create when the lab is created, and the stub stands
 * in for netlab up and netlab down (see TestMain), whose calls it logs in the lab's run directory.
 */

// requireNetlab skips the test without the netlab stub, which the e2e runs don't use, and fails it if netlab isn't
// installed, which the stub runs netlab create with.
func requireNetlab(t *testing.T) {
	t.Helper()

	if path, err := exec.LookPath("netlab"); err != nil || filepath.Base(filepath.Dir(path)) != "netlab-stub" {
		t.Skip("the netlab tests on the dummy need the netlab stub, which the e2e runs don't use")
	}
	if err := exec.CommandContext(t.Context(), "netlab", "version").Run(); err != nil {
		t.Fatal("the netlab tests need netlab, install it with pip install networklab")
	}
}

// deployNetlabLab creates a lab of a new topology with the netlabTopology and deploys it.
func deployNetlabLab(t *testing.T, h *Harness) string {
	t.Helper()
	requireNetlab(t)

	var labId string
	createLabOf(h, createNetlabTopology(t, h, netlabTopology), "netlab", h.Seed.Admin.Token).RequireOk(&labId)
	h.DeployLab(labId)

	return labId
}

// netlabCalls are the calls of netlab up and netlab down so far in a run directory, which the stub logs there.
func netlabCalls(runDir string) []string {
	// No log means no calls yet
	content, _ := os.ReadFile(filepath.Join(runDir, "netlab-calls.log"))

	return slices.DeleteFunc(strings.Split(string(content), "\n"), func(line string) bool { return line == "" })
}

// failNetlabCall makes the stub fail a call of netlab up or netlab down in a run directory.
func failNetlabCall(t *testing.T, runDir string, call string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(runDir, "netlab-fail"), []byte(call+"\n"), 0o600))
}

// phaseRecorder is the dummy, which also records the netlab calls that ran before it deployed and destroyed a lab.
type phaseRecorder struct {
	*dummy.Provider

	mu            sync.Mutex
	beforeDeploy  []string
	beforeDestroy []string
}

func (r *phaseRecorder) Deploy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	r.mu.Lock()
	r.beforeDeploy = netlabCalls(filepath.Dir(topologyFile))
	r.mu.Unlock()

	return r.Provider.Deploy(ctx, topologyFile, instanceName, onLog)
}

func (r *phaseRecorder) Destroy(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	r.mu.Lock()
	r.beforeDestroy = netlabCalls(filepath.Dir(topologyFile))
	r.mu.Unlock()

	return r.Provider.Destroy(ctx, topologyFile, instanceName, onLog)
}

func labLogLines(t *testing.T, h *Harness, labId string) []string {
	t.Helper()

	var lines []string
	decodeInto(t, h.Dial("/logs/"+labId, h.Seed.Admin.Token).NextBacklog(), &lines)

	return lines
}

func containsLine(lines []string, text string) bool {
	return slices.ContainsFunc(lines, func(line string) bool {
		return strings.Contains(line, text)
	})
}

func TestCreateLab_NetlabLabGetsTheTopologyNetlabGenerates(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	created := createLab(t, h, createNetlabTopology(t, h, netlabTopology), "netlab")

	assert.Equal(t, labMgmt{
		Network:    created.InstanceName,
		IPv4Subnet: "10.200.0.0/24",
		IPv6Subnet: "fd00:200::/64",
	}, runMgmt(t, h, created.UUID, clabDefinitionFile), "netlab must use the lab's management network")
	assert.Empty(t, netlabCalls(netlabRunDir(h, created.UUID)), "netlab up must not run before the lab is deployed")
}

func TestCreateLab_NetlabLabServesTheTopologyNetlabGenerates(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	created := createLab(t, h, createNetlabTopology(t, h, netlabTopology), "netlab")

	generated, err := os.ReadFile(generatedTopologyFile(h, created.UUID))
	require.NoError(t, err)

	var labOut transport.LabOut
	h.GET("/labs/"+created.UUID, h.Seed.Admin.Token).RequireOk(&labOut)

	assert.Equal(t, string(generated), labOut.TopologyDefinition, "the lab must serve the topology it deploys")
	assert.JSONEq(t, EmptyTopologyAnnotations, labOut.TopologyAnnotations, "the lab keeps its topology's annotations")
}

func TestCreateLab_NetlabLabKeepsTheManagementSubnetOfItsTopology(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	own := createLab(t, h, createNetlabTopology(t, h, netlabTopology+"addressing.mgmt.ipv4: 192.168.77.0/24\n"), "Own")

	assert.Equal(t, labMgmt{
		Network:    own.InstanceName,
		IPv4Subnet: "192.168.77.0/24",
		IPv6Subnet: "fd00:200::/64",
	}, runMgmt(t, h, own.UUID, clabDefinitionFile))

	// The lab didn't take the first IPv4 subnet of the pool
	next := createLab(t, h, TopologyAdminID, "Next")
	assert.Equal(t, "10.200.0.0/24", runMgmt(t, h, next.UUID, clabDefinitionFile).IPv4Subnet)
}

func TestCreateLab_NetlabManagementSubnetInThePoolIsRejected(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	topologyId := createNetlabTopology(t, h, netlabTopology+"addressing.mgmt.ipv4: 10.200.9.0/24\n")

	createLabOf(h, topologyId, "Overlapping", h.Seed.Admin.Token).RequireError(http.StatusBadRequest, 3003)
	assert.Zero(t, labsOfTopology(t, h, topologyId))
}

func TestCreateLab_NetlabLabFailsIfNetlabCreateFails(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	runDirs, err := os.ReadDir(h.Config.FileSystem.Run)
	require.NoError(t, err)

	topologyId := createNetlabTopology(t, h, "name: broken\ndefaults.device: linux\nnodes: [a]\nlinks: [a-x]\n")

	response := createLabOf(h, topologyId, "Broken", h.Seed.Admin.Token)
	response.RequireError(http.StatusBadRequest, netlabCreateFailedErrorCode)
	assert.Contains(t, response.Body(), "refers to an unknown node x", "the error must tell what netlab didn't like")
	assert.NotContains(t, response.Body(), h.Config.FileSystem.Run, "the error mustn't tell the server's paths")

	assert.Zero(t, labsOfTopology(t, h, topologyId))
	runDirsAfter, err := os.ReadDir(h.Config.FileSystem.Run)
	require.NoError(t, err)
	assert.Len(t, runDirsAfter, len(runDirs), "the run directory of the lab must be removed")
}

func TestCreateLab_NetlabLabsHaveHostLinksOfTheirOwn(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	first := createLab(t, h, topologyId, "first")
	second := createLab(t, h, topologyId, "second")

	// netlab names the host side of the links to the LAN's bridge after the multilab id, the same in both labs otherwise
	assert.NotEqual(t, hostLinkPrefix(first.InstanceName), hostLinkPrefix(second.InstanceName))
	for _, created := range []*lab.Lab{first, second} {
		content, err := os.ReadFile(generatedTopologyFile(h, created.UUID))
		require.NoError(t, err)
		assert.Contains(t, string(content), hostLinkPrefix(created.InstanceName))
	}
}

func TestCreateLab_OnlyNetlabLabsKeepTheirMultilabIdsApart(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	netlabLab := createLab(t, h, createNetlabTopology(t, h, netlabTopology), "netlab")
	createLab(t, h, TopologyAdminID, "containerlab")

	// The names a new netlab lab's multilab id must differ from
	names, err := h.LabRepo.GetNetlabInstanceNames(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{netlabLab.InstanceName}, names)
}

// hostLinkPrefix is how netlab starts the names of the host side of a lab's links to a LAN's bridge. netlab drops the
// leading zeros of a multilab id of only digits.
func hostLinkPrefix(instanceName string) string {
	multilabId := netlab.GetMultilabId(instanceName)
	if number, err := strconv.Atoi(multilabId); err == nil {
		multilabId = strconv.Itoa(number)
	}

	return ":bni" + multilabId + "n"
}

func TestCreateLab_NetlabLabRenamesTheBridgesOfItsAnnotations(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	// The topology's annotations have the names of the topology's netlab output
	annotations := `{"nodeAnnotations": [{"id": %q, "position": {"x": 35, "y": 70}}, {"id": "a", "position": {"x": 0, "y": 0}}]}`
	var topologyId string
	h.POST("/topologies", topology.TopologyIn{
		Definition:   ptr(netlabTopology),
		Annotations:  ptr(fmt.Sprintf(annotations, netlab.GetBridgeName(netlab.OutputBridgePrefix, "1"))),
		SyncUrl:      ptr(""),
		CollectionId: ptr(h.Seed.PublicBoth.UUID),
		Type:         topology.Types.Netlab,
	}, h.Seed.Admin.Token).RequireOk(&topologyId)

	created := createLab(t, h, topologyId, "netlab")

	bridge := lanBridge(t, generatedTopologyFile(h, created.UUID))
	assert.Equal(t, netlab.GetBridgeName(created.InstanceName, "1"), bridge)
	assert.JSONEq(t, fmt.Sprintf(annotations, bridge), created.TopologyAnnotations)
}

func TestDeployLab_NetlabLabHasTheNodesNetlabGenerates(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	labId := deployNetlabLab(t, h)

	deployed := h.InstanceService.GetInstance(labId)

	assert.Equal(t, netlabNodes(t, h, labId), nodeNamesOf(t, deployed))
	assert.Equal(t, instance.InstanceStates.Running, deployed.State)
}

func TestDeployLab_NetlabLabWithNodesInNoGroupIsDeployed(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	// netlab puts linux nodes in groups of its own, and writes an empty group for the other nodes
	labId := createLab(t, h, createNetlabTopology(t, h, "name: groups\nnodes:\n  r:\n    device: frr\n  h:\n    "+
		"device: linux\nlinks: [r-h]\n"), "groups").UUID
	h.DeployLab(labId)

	assert.Equal(t, instance.InstanceStates.Running, h.InstanceService.GetInstance(labId).State)
}

func TestDeployLab_NetlabLabIsDeployedBetweenTheStartPhases(t *testing.T) {
	recorder := &phaseRecorder{Provider: dummy.CreateProvider()}
	h := NewHarness(t, WithNetlab(), WithRuntimeProvider(recorder))
	labId := deployNetlabLab(t, h)

	assert.Equal(t, generatedTopologyFile(h, labId), recorder.LastCall("Deploy").Args["topologyFile"],
		"the provider must deploy the containerlab topology netlab generated")

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	assert.Equal(t, []string{"up --snapshot --phase pre-start"}, recorder.beforeDeploy)
	assert.Equal(t, []string{
		"up --snapshot --phase pre-start",
		"up --snapshot --phase post-start,config",
	}, netlabCalls(netlabRunDir(h, labId)))
}

func TestDeployLab_NetlabLabLogsNetlabsOutput(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	labId := deployNetlabLab(t, h)

	lines := labLogLines(t, h, labId)
	assert.True(t, containsLine(lines, "netlab stub: up --snapshot --phase pre-start"), "netlab's output: %v", lines)
}

func TestDeployLab_NetlabLabCanBeRedeployed(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	labId := deployNetlabLab(t, h)

	h.DeployLab(labId)

	redeployed := h.InstanceService.GetInstance(labId)
	assert.Equal(t, netlabNodes(t, h, labId), nodeNamesOf(t, redeployed))
	assert.Equal(t, instance.InstanceStates.Running, redeployed.State)
	assert.Equal(t, 2, h.Provider.CallCount("Deploy"))
	assert.Equal(t, 1, h.Provider.CallCount("Destroy"))
}

func TestDestroyLab_NetlabLabIsDestroyedBetweenTheStopPhases(t *testing.T) {
	recorder := &phaseRecorder{Provider: dummy.CreateProvider()}
	h := NewHarness(t, WithNetlab(), WithRuntimeProvider(recorder))
	labId := deployNetlabLab(t, h)

	h.DestroyLab(labId)

	assert.False(t, h.InstanceService.IsRunning(labId))
	assert.Equal(t, generatedTopologyFile(h, labId), recorder.LastCall("Destroy").Args["topologyFile"],
		"the provider must destroy the containerlab topology netlab generated")

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	calls := netlabCalls(netlabRunDir(h, labId))
	require.Len(t, calls, 4)
	assert.Equal(t, []string{"down --phase pre-stop", "down --phase post-stop"}, calls[2:])
	assert.Equal(t, calls[:3], recorder.beforeDestroy, "pre-stop must be the last call before the destroy")
}

func TestDestroyLab_NetlabLabIsDestroyedWhenNetlabFails(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	labId := deployNetlabLab(t, h)
	failNetlabCall(t, netlabRunDir(h, labId), "down --phase pre-stop")

	instanceLab, err := h.LabRepo.GetByUuid(t.Context(), labId)
	require.NoError(t, err)
	err = h.InstanceService.DestroyLab(instanceLab)
	require.ErrorIs(t, err, utils.ErrProvider, "netlab's failure must be reported")

	assert.Equal(t, 1, h.Provider.CallCount("Destroy"), "the nodes must not stay behind")
	assert.Contains(t, netlabCalls(netlabRunDir(h, labId)), "down --phase post-stop")
}

func TestRevive_NetlabLabIsRestoredWithTheNodesNetlabGenerated(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	labId := deployNetlabLab(t, h)

	// A second instance service on the same database stands in for a restarted server
	sockets := socket.CreateManager(h.Auth)
	restarted := instance.CreateService(
		h.Config, h.SchemaService, h.DeviceService, h.LabRepo, h.TopologyService, h.Storage, sockets,
		utils.CreateEventBus[*lab.Lab](),
		socket.CreateOutputNamespace[statusmessage.Message](sockets, false, nil, false, nil, "status-messages"),
		h.Runtime, netlab.CreateClabProvider(h.Runtime),
	)
	t.Cleanup(restarted.Close)
	t.Cleanup(func() { sockets.Server().Close(nil) })

	restarted.Revive()

	assert.Equal(t, netlabNodes(t, h, labId), nodeNamesOf(t, restarted.GetInstance(labId)))
}
