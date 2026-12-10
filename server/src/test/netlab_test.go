package test

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/domain/serverconfig"
	"github.com/antimony-team/antimony/server/src/domain/topology"
	"github.com/antimony-team/antimony/server/src/runtime/instance"
	"github.com/antimony-team/antimony/server/src/transport"
)

// netlabTopology is a netlab topology whose LAN of three nodes becomes a bridge in the containerlab topology netlab
// generates, and whose node d only exists as a member of a group that netlab creates the nodes of.
const netlabTopology = `name: lan
defaults.device: linux
nodes: [a, b, c]
groups:
  hosts:
    _auto_create: true
    members: [d]
links: [a-b-c, a-d]
`

// netlabDefinitionFile is the definition file of the netlab topologies, in the run directories of their labs.
var netlabDefinitionFile = topology.Types.Netlab.DefinitionFileName()

func postNetlabTopology(h *Harness, definition string) *Response {
	return h.POST("/topologies", topology.TopologyIn{
		Definition:   ptr(definition),
		Annotations:  ptr(EmptyTopologyAnnotations),
		SyncUrl:      ptr(""),
		CollectionId: ptr(h.Seed.PublicBoth.UUID),
		Type:         topology.Types.Netlab,
	}, h.Seed.Admin.Token)
}

func createNetlabTopology(t *testing.T, h *Harness, definition string) string {
	t.Helper()

	var topologyId string
	postNetlabTopology(h, definition).RequireOk(&topologyId)

	return topologyId
}

// netlabRunDir is the run directory of a lab of a netlab topology, where netlab keeps what it generates.
func netlabRunDir(h *Harness, labId string) string {
	return filepath.Dir(h.Storage.GetLabFile(labId, netlabDefinitionFile))
}

// generatedTopologyFile is the containerlab topology netlab generated for a lab.
func generatedTopologyFile(h *Harness, labId string) string {
	return h.Storage.GetLabFile(labId, clabDefinitionFile)
}

// lanBridge returns the name of the bridge of the netlabTopology's LAN, the bridge node of the topology netlab
// generated.
func lanBridge(t *testing.T, generatedFile string) string {
	t.Helper()

	content, err := os.ReadFile(generatedFile)
	require.NoError(t, err)

	var generated struct {
		Topology struct {
			Nodes map[string]struct {
				Kind string `yaml:"kind"`
			} `yaml:"nodes"`
		} `yaml:"topology"`
	}
	require.NoError(t, yaml.Unmarshal(content, &generated))

	for name, node := range generated.Topology.Nodes {
		if node.Kind == "bridge" {
			return name
		}
	}

	require.FailNow(t, "netlab generated no bridge for the LAN")
	return ""
}

// netlabNodes are the nodes of a lab of the netlabTopology: d is only a group member, which netlab creates a node for,
// and the LAN of a, b and c is a bridge node.
func netlabNodes(t *testing.T, h *Harness, labId string) []string {
	t.Helper()

	nodes := []string{"a", "b", "c", "d", lanBridge(t, generatedTopologyFile(h, labId))}
	slices.Sort(nodes)

	return nodes
}

func nodeNamesOf(t *testing.T, target *instance.Instance) []string {
	t.Helper()
	require.NotNil(t, target)

	target.DataMutex.Lock()
	defer target.DataMutex.Unlock()

	names := make([]string, 0, len(target.Nodes))
	for name := range target.Nodes {
		names = append(names, name)
	}
	slices.Sort(names)

	return names
}

/*
 * netlab topologies
 */

func TestCreateTopology_NetlabTopologiesNeedNetlabToBeEnabled(t *testing.T) {
	h := NewHarness(t)

	postNetlabTopology(h, netlabTopology).RequireError(http.StatusBadRequest, netlabDisabledErrorCode)
}

func TestCreateTopology_KeepsTheTypeItWasCreatedWith(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	var netlabOut, clabOut transport.TopologyOut
	h.GET("/topologies/"+topologyId, h.Seed.Admin.Token).RequireOk(&netlabOut)
	h.GET("/topologies/"+TopologyAdminID, h.Seed.Admin.Token).RequireOk(&clabOut)

	assert.Equal(t, topology.Types.Netlab, netlabOut.Type)
	assert.Equal(t, netlabTopology, netlabOut.Definition, "the definition must be kept as it's written")
	assert.Equal(t, topology.Types.Containerlab, clabOut.Type,
		"a topology created without a type is a containerlab topology")
}

func TestCreateTopology_UnknownTypeIsRejected(t *testing.T) {
	h := NewHarness(t, WithNetlab())

	h.POST("/topologies", map[string]any{
		"definition":   netlabTopology,
		"annotations":  EmptyTopologyAnnotations,
		"syncUrl":      "",
		"collectionId": h.Seed.PublicBoth.UUID,
		"type":         "gns3",
	}, h.Seed.Admin.Token).RequireValidationError()
}

func TestCreateTopology_NetlabTopologyNeedsAValidName(t *testing.T) {
	h := NewHarness(t, WithNetlab())

	for name, definition := range map[string]string{
		"missing":      "nodes: [a]\n",
		"not a string": "name: [a]\nnodes: [a]\n",
		"invalid":      "name: has spaces\nnodes: [a]\n",
	} {
		t.Run(name, func(t *testing.T) {
			postNetlabTopology(h, definition).RequireError(http.StatusBadRequest, 3004)
		})
	}
}

func TestCreateTopology_NetlabTopologyMustBeAMapping(t *testing.T) {
	h := NewHarness(t, WithNetlab())

	postNetlabTopology(h, "- a\n- b\n").RequireError(http.StatusBadRequest, 3003)
}

func TestUpdateTopology_NetlabDefinitionIsCheckedAsNetlab(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	// Not a containerlab topology, which keeps its nodes under topology
	renamed := "name: renamed\nnodes: [x]\n"
	h.PATCH("/topologies/"+topologyId, topology.TopologyInPartial{Definition: ptr(renamed)}, h.Seed.Admin.Token).
		RequireOk(nil)

	var topologyOut transport.TopologyOut
	h.GET("/topologies/"+topologyId, h.Seed.Admin.Token).RequireOk(&topologyOut)
	assert.Equal(t, renamed, topologyOut.Definition)
	assert.Equal(t, topology.Types.Netlab, topologyOut.Type)
}

func TestCreateBindFile_TheTopologyNetlabGeneratesIsReserved(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	topologyId := createNetlabTopology(t, h, netlabTopology)

	h.POST(bindFileURL(topologyId), topology.BindFileIn{
		FilePath: ptr(clabDefinitionFile),
		Content:  ptr("name: shadow\n"),
	}, h.Seed.Admin.Token).RequireError(http.StatusBadRequest, 4002)
}

func TestGetServerConfig_ReflectsWhetherNetlabIsEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		options := []HarnessOption{}
		if enabled {
			options = append(options, WithNetlab())
		}
		h := NewHarness(t, options...)

		var serverConfig serverconfig.ServerConfig
		h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

		assert.Equal(t, enabled, serverConfig.DeploymentConfig.Netlab.Enabled)
	}
}

/*
 * Labs of netlab topologies
 */

// netlab runs code from the topology on the server, so only admins can create labs of netlab topologies
func TestTopologyPolicy_NetlabTopologiesAreAlwaysUnsafe(t *testing.T) {
	h := NewHarness(t, WithNetlab())
	requireNetlab(t)
	topologyId := createNetlabTopology(t, h, netlabTopology)

	assert.Equal(t, []string{"netlab@"}, findingsOf(t, h, topologyId))

	createLabOf(h, topologyId, "Member", h.Seed.Member.Token).
		RequireError(http.StatusBadRequest, unsafeTopologyErrorCode)
	createLabOf(h, topologyId, "Admin", h.Seed.Admin.Token).RequireOk(nil)
}

func TestCreateLab_NetlabTopologyNeedsNetlabToBeEnabled(t *testing.T) {
	h := NewHarness(t)
	topologyId := createNetlabTopologyWhileDisabled(h)

	createLabOf(h, topologyId, "netlab", h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, netlabDisabledErrorCode)
}

// createNetlabTopologyWhileDisabled stores a netlab topology the server has from when netlab was enabled.
func createNetlabTopologyWhileDisabled(h *Harness) string {
	topologyId := uuid.NewString()
	h.createTopologyOfType(
		topology.Types.Netlab,
		topologyId,
		netlabTopology,
		EmptyTopologyAnnotations,
		h.Seed.PublicBoth,
		h.Seed.Admin,
	)

	return topologyId
}
