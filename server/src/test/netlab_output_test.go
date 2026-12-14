package test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/deployment/netlab"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/storage"
)

const (
	netlabDisabledErrorCode     = 6001
	notNetlabTopologyErrorCode  = 6002
	netlabCreateFailedErrorCode = 6003
)

func netlabOutputURL(topologyId string) string {
	return "/topologies/" + topologyId + "/netlab/generated"
}

func generateNetlabOutput(h *Harness, topologyId string, token string) *Response {
	return h.POST(netlabOutputURL(topologyId), nil, token)
}

func deleteNetlabOutput(h *Harness, topologyId string, token string) *Response {
	return h.DELETE(netlabOutputURL(topologyId), token)
}

func saveDefinition(h *Harness, topologyId string, definition string) {
	h.PATCH("/topologies/"+topologyId, topology.TopologyInPartial{Definition: ptr(definition)}, h.Seed.Admin.Token).
		RequireOk(nil)
}

func getNetlabOutput(t *testing.T, h *Harness, topologyId string) *topology.NetlabGenerateOut {
	t.Helper()

	var output *topology.NetlabGenerateOut
	h.GET(netlabOutputURL(topologyId), h.Seed.Admin.Token).RequireOk(&output)

	return output
}

// replaceGeneratedClabTopology replaces the containerlab topology that netlab generated with "kept", which netlab
// overwrites if it runs again.
func replaceGeneratedClabTopology(t *testing.T, h *Harness, topologyId string) {
	t.Helper()

	clabTopologyFile := filepath.Join(storage.NetlabTopologyOutputDirectory, storage.ClabTopologyFile)
	require.NoError(t, h.Storage.WriteTopologyFile(topologyId, clabTopologyFile, "kept"))
}

// clabNodesOf returns the nodes of a containerlab topology with their kinds.
func clabNodesOf(t *testing.T, clabTopology string) map[string]string {
	t.Helper()

	var parsed struct {
		Topology struct {
			Nodes map[string]struct {
				Kind string `yaml:"kind"`
			} `yaml:"nodes"`
		} `yaml:"topology"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(clabTopology), &parsed))

	nodes := make(map[string]string, len(parsed.Topology.Nodes))
	for name, node := range parsed.Topology.Nodes {
		nodes[name] = node.Kind
	}

	return nodes
}

func TestGetNetlabOutput_IsNullUntilNetlabGeneratedOne(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	assert.Nil(t, getNetlabOutput(t, h, topologyId))
}

func TestGenerateNetlabOutput_ReturnsWhatNetlabGeneratedAndKeepsIt(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	before := time.Now()
	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	assert.Equal(t, netlabTopology, generated.OriginalDefinition)
	assert.WithinRange(t, generated.GeneratedAt, before, time.Now(), "the output must say when netlab generated it")
	nodes := clabNodesOf(t, generated.GeneratedClabTopology)
	for _, node := range []string{"a", "b", "c", "d"} {
		assert.Equal(t, "linux", nodes[node], "node %s must be in the containerlab topology", node)
	}
	assert.Contains(t, nodes, netlab.GetBridgeName(netlab.OutputBridgePrefix, "1"),
		"the LAN must be a bridge with the name it has in every output")

	var netlabJson map[string]any
	require.NoError(t, json.Unmarshal(generated.GeneratedNetlabTopology, &netlabJson))
	assert.Equal(t, netlab.OutputBridgePrefix, netlabJson["name"])
	assert.NotContains(t, netlabJson, "defaults", "netlab's defaults must be left out")
	assert.NotContains(t, netlabJson, "input", "the files netlab read must be left out, their paths are server paths")

	assert.Equal(t, &generated, getNetlabOutput(t, h, topologyId), "the output must be kept")
}

func TestGenerateNetlabOutput_GeneratesFromTheSavedDefinition(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)

	changed := "name: lan\ndefaults.device: linux\nnodes: [x, y]\nlinks: [x-y]\n"
	saveDefinition(h, topologyId, changed)

	assert.Equal(t, netlabTopology, getNetlabOutput(t, h, topologyId).OriginalDefinition,
		"saving must keep the output, which is out of date until netlab generates it again")

	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	assert.Equal(t, changed, generated.OriginalDefinition)
	assert.Equal(t, map[string]string{"x": "linux", "y": "linux"}, clabNodesOf(t, generated.GeneratedClabTopology))
}

func TestGenerateNetlabOutput_NetlabDoesntRunAgainForTheSameDefinition(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	var first topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&first)
	replaceGeneratedClabTopology(t, h, topologyId)

	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	assert.Equal(t, "kept", generated.GeneratedClabTopology, "the output must be returned without running netlab")
	assert.True(t, generated.GeneratedAt.Equal(first.GeneratedAt), "the output must keep the time netlab generated it")
}

func TestGenerateNetlabOutput_NetlabRunsAgainOnceAFileOfTheTopologyChanged(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	var first topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&first)
	replaceGeneratedClabTopology(t, h, topologyId)

	h.POST(bindFileURL(topologyId), topology.BindFileIn{
		FilePath: ptr("custom.j2"),
		Content:  ptr("hostname\n"),
	}, h.Seed.Admin.Token).RequireOk(nil)

	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	assert.Contains(t, clabNodesOf(t, generated.GeneratedClabTopology), "a", "netlab must generate the output again")
	assert.True(t, generated.GeneratedAt.After(first.GeneratedAt), "the output must say when netlab generated it again")
}

func TestGenerateNetlabOutput_NetlabDoesntRunAgainForChangedAnnotations(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)
	replaceGeneratedClabTopology(t, h, topologyId)

	h.PATCH("/topologies/"+topologyId, topology.TopologyInPartial{
		Annotations: ptr(`{"nodeAnnotations": [{"id": "a", "position": {"x": 35, "y": 70}}]}`),
	}, h.Seed.Admin.Token).RequireOk(nil)

	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	assert.Equal(t, "kept", generated.GeneratedClabTopology, "moving nodes in the graph doesn't change netlab's output")
}

func TestNetlabOutput_IsWholeWhenGeneratedAndReadAtTheSameTime(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	const count = 4

	generations := make([]*Response, count)
	reads := make([]*Response, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() { generations[i] = generateNetlabOutput(h, topologyId, h.Seed.Admin.Token) })
		wg.Go(func() { reads[i] = h.GET(netlabOutputURL(topologyId), h.Seed.Admin.Token) })
	}
	wg.Wait()

	output := getNetlabOutput(t, h, topologyId)
	require.NotNil(t, output)

	for _, response := range generations {
		var generated topology.NetlabGenerateOut
		response.RequireOk(&generated)
		assert.Equal(t, output, &generated)
	}

	for _, response := range reads {
		var read *topology.NetlabGenerateOut
		response.RequireOk(&read)
		if read != nil {
			assert.Equal(t, output, read, "a read while netlab generates must wait for the whole output")
		}
	}
}

func TestGenerateNetlabOutput_NetlabFailingKeepsTheLastOutput(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)

	saveDefinition(h, topologyId, "name: lan\ndefaults.device: linux\nnodes: [a]\nlinks: [a-z]\n")
	errorResponse := generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabCreateFailedErrorCode)
	assert.Contains(t, errorResponse.Message, "refers to an unknown node z", "netlab's output must tell why")
	assert.NotContains(t, errorResponse.Message, h.Config.FileSystem.Storage,
		"the error must be only netlab's output, without the server's paths")

	assert.Equal(t, &generated, getNetlabOutput(t, h, topologyId))
}

func TestGenerateNetlabOutput_NetlabFailingWritesItsPlainOutput(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, "name: lan\ndefaults.device: linux\nnodes: [a]\nlinks: [a-z]\n")

	// Like Playwright sets it for the server of the interface's e2e tests
	t.Setenv("FORCE_COLOR", "1")

	errorResponse := generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabCreateFailedErrorCode)
	assert.Contains(t, errorResponse.Message, "Errors encountered while processing",
		"netlab's output must be in the plain format the interface reads, not the one for terminals")
}

func TestGenerateNetlabOutput_UsesTheFilesOfTheTopology(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)

	withTemplate := "name: tmpl\ndefaults.device: linux\nnodes:\n  a:\n    config: [ custom ]\n"
	topologyId := createNetlabTopology(t, h, withTemplate)

	errorResponse := generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabCreateFailedErrorCode)
	assert.Contains(t, errorResponse.Message, "Cannot find custom configuration template")

	h.POST(bindFileURL(topologyId), topology.BindFileIn{
		FilePath: ptr("custom.j2"),
		Content:  ptr("hostname\n"),
	}, h.Seed.Admin.Token).RequireOk(nil)

	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)
}

func TestGenerateNetlabOutput_NetlabNotStartingIsAServerError(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	// Without netlab on the PATH
	t.Setenv("PATH", t.TempDir())

	response := generateNetlabOutput(h, topologyId, h.Seed.Admin.Token)
	response.RequireError(http.StatusInternalServerError, -1)
	assert.NotContains(t, response.Body(), h.Config.FileSystem.Storage, "the error mustn't tell the server's paths")
}

func TestDeleteNetlabOutput_DeletesItAndNetlabGeneratesItAgain(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)

	deleteNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)

	assert.Nil(t, getNetlabOutput(t, h, topologyId))
	var generated topology.NetlabGenerateOut
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(&generated)
	assert.NotEmpty(t, generated.GeneratedClabTopology)
}

func TestDeleteNetlabOutput_DoesNothingBeforeNetlabGeneratedAny(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	deleteNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)
	assert.Nil(t, getNetlabOutput(t, h, topologyId))
}

// A lab generates its own output, with its own names and management network
func TestGenerateNetlabOutput_LabsDontGetTheOutputOfTheirTopology(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)

	var labId string
	createLabOf(h, topologyId, "netlab", h.Seed.Admin.Token).RequireOk(&labId)

	assert.NoDirExists(t, filepath.Join(netlabRunDir(h, labId), storage.NetlabTopologyOutputDirectory))
}

func TestGenerateNetlabOutput_ContainerlabTopologiesHaveNone(t *testing.T) {
	h := NewHarness(t, WithNetlab())

	h.GET(netlabOutputURL(TopologyAdminID), h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, notNetlabTopologyErrorCode)
	generateNetlabOutput(h, TopologyAdminID, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, notNetlabTopologyErrorCode)
	deleteNetlabOutput(h, TopologyAdminID, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, notNetlabTopologyErrorCode)
}

func TestGetNetlabOutput_OnlyForUsersWhoSeeTheTopology(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	h.GET(netlabOutputURL(topologyId), h.Seed.Member.Token).RequireOk(nil)
	h.GET(netlabOutputURL(topologyId), h.Seed.Outsider.Token).RequireStatus(http.StatusNotFound)
}

func TestGenerateNetlabOutput_NeedsWriteAccessToTheTopology(t *testing.T) {
	h := NewHarness(t, WithNetlab(), WithTopologyPolicy(false))
	topologyId := createNetlabTopology(t, h, netlabTopology)

	generateNetlabOutput(h, topologyId, h.Seed.Member.Token).RequireStatus(http.StatusForbidden)
	deleteNetlabOutput(h, topologyId, h.Seed.Member.Token).RequireStatus(http.StatusForbidden)
}

// netlab runs code from the topology on the server, so generating is restricted like creating a lab of the topology
func TestGenerateNetlabOutput_IsRestrictedLikeCreatingALab(t *testing.T) {
	for _, policyEnabled := range []bool{true, false} {
		h := NewHarness(t, WithNetlab(), WithTopologyPolicy(policyEnabled))
		requireNetlab(t)

		var topologyId string
		h.POST("/topologies", topology.TopologyIn{
			Definition:   ptr(netlabTopology),
			Annotations:  ptr(EmptyTopologyAnnotations),
			SyncUrl:      ptr(""),
			CollectionId: ptr(h.Seed.PublicBoth.UUID),
			Type:         topology.Types.Netlab,
		}, h.Seed.Member.Token).RequireOk(&topologyId)

		response := generateNetlabOutput(h, topologyId, h.Seed.Member.Token)
		if policyEnabled {
			response.RequireError(http.StatusBadRequest, unsafeTopologyErrorCode)
			generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).RequireOk(nil)
		} else {
			response.RequireOk(nil)
		}
	}
}

func TestNetlabOutput_NeedsNetlabToBeEnabled(t *testing.T) {
	h := NewHarness(t)
	topologyId := createNetlabTopologyWhileDisabled(h)

	h.GET(netlabOutputURL(topologyId), h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabDisabledErrorCode)
	generateNetlabOutput(h, topologyId, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabDisabledErrorCode)
	deleteNetlabOutput(h, topologyId, h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabDisabledErrorCode)
}
