package test

import (
	"fmt"
	"net/http"
	"net/netip"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/domain/lab"
	"github.com/antimony-team/antimony/server/src/utils"
)

/*
 * The management networks of the labs on Docker. A lab gets subnets of its own from the pool when it's created, which
 * are written into the containerlab topology it deploys, and keeps them until it's deleted. A topology can set its own
 * subnets outside the pool.
 */

// mgmtPoolExhaustedErrorCode is the error of a lab that gets no management subnets because the pool has none left.
const mgmtPoolExhaustedErrorCode = 5004

// labMgmt is the management network of a lab's containerlab topology.
type labMgmt struct {
	Network    string `yaml:"network"`
	IPv4Subnet string `yaml:"ipv4-subnet"`
	IPv6Subnet string `yaml:"ipv6-subnet"`
}

// runMgmt returns the management network of the containerlab topology in the lab's run directory.
func runMgmt(t *testing.T, h *Harness, labId string, definitionFile string) labMgmt {
	t.Helper()

	var definition string
	_, err := h.Storage.ReadLabFile(labId, definitionFile, &definition)
	require.NoError(t, err)

	var parsed struct {
		Mgmt labMgmt `yaml:"mgmt"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(definition), &parsed))

	return parsed.Mgmt
}

// createTopologyWithMgmt creates a containerlab topology with the mgmt block.
func createTopologyWithMgmt(h *Harness, mgmt string) string {
	topologyId := utils.GenerateUuid()
	h.createTopology(
		topologyId,
		"name: with-mgmt\nmgmt:\n"+mgmt+"topology:\n  nodes:\n    a:\n      kind: linux\n      image: alpine:3.20\n",
		EmptyTopologyAnnotations,
		h.Seed.PublicBoth,
		h.Seed.Admin,
	)

	return topologyId
}

func createLab(t *testing.T, h *Harness, topologyId string, name string) *lab.Lab {
	t.Helper()

	var labId string
	createLabOf(h, topologyId, name, h.Seed.Admin.Token).RequireOk(&labId)

	created, err := h.LabRepo.GetByUuid(t.Context(), labId)
	require.NoError(t, err)

	return created
}

func TestCreateLab_LabsGetManagementNetworksOfTheirOwn(t *testing.T) {
	h := NewHarness(t)

	first := createLab(t, h, TopologyAdminID, "First")
	second := createLab(t, h, TopologyAdminID, "Second")

	assert.Equal(t, labMgmt{
		Network:    first.InstanceName,
		IPv4Subnet: "10.200.0.0/24",
		IPv6Subnet: "fd00:200::/64",
	}, runMgmt(t, h, first.UUID, clabDefinitionFile))
	assert.Equal(t, labMgmt{
		Network:    second.InstanceName,
		IPv4Subnet: "10.200.1.0/24",
		IPv6Subnet: "fd00:200:0:1::/64",
	}, runMgmt(t, h, second.UUID, clabDefinitionFile))
}

func TestCreateLab_LabsCreatedAtTheSameTimeGetDifferentSubnets(t *testing.T) {
	h := NewHarness(t)

	const count = 10

	responses := make([]*Response, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			responses[i] = createLabOf(h, TopologyAdminID, fmt.Sprintf("Parallel %d", i), h.Seed.Admin.Token)
		})
	}
	wg.Wait()

	subnets := make(map[string]bool)
	for _, response := range responses {
		var labId string
		response.RequireOk(&labId)

		mgmt := runMgmt(t, h, labId, clabDefinitionFile)
		subnets[mgmt.IPv4Subnet] = true
		subnets[mgmt.IPv6Subnet] = true
	}

	assert.Len(t, subnets, 2*count, "every lab must get subnets of its own")
}

func TestCreateLab_KeepsTheManagementSubnetOfTheTopology(t *testing.T) {
	h := NewHarness(t)

	own := createLab(t, h, createTopologyWithMgmt(h, "  ipv4-subnet: 192.168.50.0/24\n"), "Own")

	assert.Equal(t, labMgmt{
		Network:    own.InstanceName,
		IPv4Subnet: "192.168.50.0/24",
		IPv6Subnet: "fd00:200::/64",
	}, runMgmt(t, h, own.UUID, clabDefinitionFile), "a family the topology doesn't set gets a subnet of the pool")

	// The lab didn't take the first IPv4 subnet of the pool
	next := createLab(t, h, TopologyAdminID, "Next")
	assert.Equal(t, labMgmt{
		Network:    next.InstanceName,
		IPv4Subnet: "10.200.0.0/24",
		IPv6Subnet: "fd00:200:0:1::/64",
	}, runMgmt(t, h, next.UUID, clabDefinitionFile))
}

func TestCreateLab_ManagementSubnetInThePoolIsRejected(t *testing.T) {
	h := NewHarness(t)

	topologyId := createTopologyWithMgmt(h, "  ipv4-subnet: 10.200.0.0/16\n")

	createLabOf(h, topologyId, "Overlapping", h.Seed.Admin.Token).RequireError(http.StatusBadRequest, 3003)
	assert.Zero(t, labsOfTopology(t, h, topologyId))

	// Its subnets are free again
	next := createLab(t, h, TopologyAdminID, "Next")
	assert.Equal(t, "10.200.0.0/24", runMgmt(t, h, next.UUID, clabDefinitionFile).IPv4Subnet)
}

func TestCreateLab_FailsWhenNoManagementSubnetIsLeft(t *testing.T) {
	h := NewHarness(t, WithMgmtPool(config.MgmtConfig{
		IPv4:       netip.MustParsePrefix("10.200.0.0/23"),
		IPv4Prefix: 24,
		IPv6:       netip.MustParsePrefix("fd00:200::/48"),
		IPv6Prefix: 64,
	}))

	createLab(t, h, TopologyAdminID, "First")
	createLab(t, h, TopologyAdminID, "Second")

	createLabOf(h, TopologyAdminID, "Third", h.Seed.Admin.Token).
		RequireError(http.StatusBadRequest, mgmtPoolExhaustedErrorCode)
}

func TestDeleteLab_FreesTheManagementSubnets(t *testing.T) {
	h := NewHarness(t, WithMgmtPool(config.MgmtConfig{
		IPv4:       netip.MustParsePrefix("10.200.0.0/23"),
		IPv4Prefix: 24,
		IPv6:       netip.MustParsePrefix("fd00:200::/48"),
		IPv6Prefix: 64,
	}))

	first := createLab(t, h, TopologyAdminID, "First")
	createLab(t, h, TopologyAdminID, "Second")

	h.DELETE("/labs/"+first.UUID, h.Seed.Admin.Token).RequireOk(nil)

	third := createLab(t, h, TopologyAdminID, "Third")
	assert.Equal(t, labMgmt{
		Network:    third.InstanceName,
		IPv4Subnet: "10.200.0.0/24",
		IPv6Subnet: "fd00:200::/64",
	}, runMgmt(t, h, third.UUID, clabDefinitionFile))
}

func TestCreateLab_LabOnClabernetesGetsNoManagementNetwork(t *testing.T) {
	h := NewHarness(t, WithDeploymentProvider(config.DeploymentProviders.Clabernetes))

	created := createLab(t, h, TopologyAdminID, "Cluster")

	assert.Equal(t, labMgmt{}, runMgmt(t, h, created.UUID, clabDefinitionFile),
		"clabernetes runs every lab in a namespace of its own")
}
