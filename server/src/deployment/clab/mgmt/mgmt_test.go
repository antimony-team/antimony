package mgmt

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
)

/*
 * The management networks of the labs.
 *
 * Every lab on Docker gets a network of its own before containerlab deploys it, which is removed when the lab is
 * destroyed. The fake rejects subnets that overlap a network it knows, like Docker does.
 */

// testMgmt holds the ranges of the default config
var testMgmt = config.MgmtConfig{
	IPv4:       netip.MustParsePrefix("10.200.0.0/16"),
	IPv4Prefix: 24,
	IPv6:       netip.MustParsePrefix("fd00:200::/48"),
	IPv6Prefix: 64,
}

type fakeNetworks struct {
	client.APIClient

	mu sync.Mutex

	// taken holds the subnets of the networks that exist
	taken     []netip.Prefix
	created   map[string]network.CreateOptions
	removed   []string
	createErr error
	removeErr error
}

func createFakeNetworks(taken ...string) *fakeNetworks {
	networks := &fakeNetworks{created: map[string]network.CreateOptions{}}
	for _, subnet := range taken {
		networks.taken = append(networks.taken, netip.MustParsePrefix(subnet))
	}

	return networks
}

func (d *fakeNetworks) NetworkCreate(
	_ context.Context,
	name string,
	options network.CreateOptions,
) (network.CreateResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.createErr != nil {
		return network.CreateResponse{}, d.createErr
	}

	subnets := make([]netip.Prefix, 0)
	for _, ipam := range options.IPAM.Config {
		subnet := netip.MustParsePrefix(ipam.Subnet)
		if slices.ContainsFunc(d.taken, subnet.Overlaps) {
			return network.CreateResponse{}, errors.New(
				"Error response from daemon: invalid pool request: Pool overlaps with other one on this address space",
			)
		}
		subnets = append(subnets, subnet)
	}

	d.taken = append(d.taken, subnets...)
	d.created[name] = options

	return network.CreateResponse{ID: name}, nil
}

func (d *fakeNetworks) NetworkInspect(
	_ context.Context,
	name string,
	_ network.InspectOptions,
) (network.Inspect, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	options, ok := d.created[name]
	if !ok {
		return network.Inspect{}, fmt.Errorf("network %s not found: %w", name, cerrdefs.ErrNotFound)
	}

	return network.Inspect{Name: name, IPAM: *options.IPAM}, nil
}

func (d *fakeNetworks) NetworkRemove(_ context.Context, name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.removeErr != nil {
		return d.removeErr
	}

	options, ok := d.created[name]
	if !ok {
		return fmt.Errorf("network %s not found: %w", name, cerrdefs.ErrNotFound)
	}

	for _, ipam := range options.IPAM.Config {
		subnet := netip.MustParsePrefix(ipam.Subnet)
		d.taken = slices.DeleteFunc(d.taken, func(taken netip.Prefix) bool { return taken == subnet })
	}
	delete(d.created, name)
	d.removed = append(d.removed, name)

	return nil
}

func writeTopology(t *testing.T, definition string) string {
	t.Helper()

	topologyFile := filepath.Join(t.TempDir(), "topology.clab.yaml")
	require.NoError(t, os.WriteFile(topologyFile, []byte(definition), 0o600))

	return topologyFile
}

func readMgmt(t *testing.T, topologyFile string) map[string]any {
	t.Helper()

	content, err := os.ReadFile(topologyFile)
	require.NoError(t, err)

	var topology struct {
		Mgmt map[string]any `yaml:"mgmt"`
	}
	require.NoError(t, yaml.Unmarshal(content, &topology))

	return topology.Mgmt
}

func TestNthSubnet_ReturnsTheNetworksOfTheRangeInOrder(t *testing.T) {
	ipv4 := netip.MustParsePrefix("10.200.0.0/16")
	ipv6 := netip.MustParsePrefix("fd00:200::/48")

	assert.Equal(t, "10.200.0.0/24", nthSubnet(ipv4, 24, 0).String())
	assert.Equal(t, "10.200.3.0/24", nthSubnet(ipv4, 24, 3).String())
	assert.Equal(t, "10.200.255.0/24", nthSubnet(ipv4, 24, 255).String())
	assert.Equal(t, "10.200.1.128/25", nthSubnet(ipv4, 25, 3).String())
	assert.Equal(t, "fd00:200::/64", nthSubnet(ipv6, 64, 0).String())
	assert.Equal(t, "fd00:200:0:3::/64", nthSubnet(ipv6, 64, 3).String())
}

func TestEnsureMgmtNetwork_GivesTheLabAManagementNetworkOfItsOwn(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	logs := &logCollector{}
	topologyFile := writeTopology(t, "# The lab\nname: demo\ntopology:\n  nodes: {}\n")

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", logs.log))

	require.Contains(t, networks.created, "demo")
	assert.Equal(t, map[string]any{
		"network":     "demo",
		"ipv4-subnet": "10.200.0.0/24",
		"ipv6-subnet": "fd00:200::/64",
	}, readMgmt(t, topologyFile))

	content, err := os.ReadFile(topologyFile)
	require.NoError(t, err)
	assert.Contains(t, string(content), "# The lab")

	require.Len(t, logs.all(), 1)
	assert.Contains(t, logs.all()[0], "Created auto assigned management network")
}

func TestEnsureMgmtNetwork_SkipsSubnetsOtherNetworksUse(t *testing.T) {
	networks := createFakeNetworks("10.200.0.0/24", "10.200.1.0/25", "fd00:200:0:2::/64")
	allocator := &Allocator{client: networks, ranges: testMgmt}
	topologyFile := writeTopology(t, "name: demo\n")

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", nil))

	mgmt := readMgmt(t, topologyFile)
	assert.Equal(t, "10.200.3.0/24", mgmt["ipv4-subnet"])
	assert.Equal(t, "fd00:200:0:3::/64", mgmt["ipv6-subnet"])
}

func TestEnsureMgmtNetwork_LabsDeployedAtTheSameTimeGetDifferentNetworks(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	topologyFiles := []string{writeTopology(t, "name: one\n"), writeTopology(t, "name: two\n")}

	var wg sync.WaitGroup
	for i, topologyFile := range topologyFiles {
		wg.Go(func() {
			assert.NoError(
				t,
				allocator.Ensure(context.Background(), topologyFile, []string{"one", "two"}[i], nil),
			)
		})
	}
	wg.Wait()

	assert.NotEqual(t, readMgmt(t, topologyFiles[0])["ipv4-subnet"], readMgmt(t, topologyFiles[1])["ipv4-subnet"])
}

func TestEnsureMgmtNetwork_KeepsAManagementNetworkSetInTheTopology(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	logs := &logCollector{}
	topologyFile := writeTopology(t, "name: demo\nmgmt:\n  network: custom\n  ipv4-subnet: 172.100.100.0/24\n")

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", logs.log))

	assert.Empty(t, networks.created)
	assert.Equal(t, map[string]any{"network": "custom", "ipv4-subnet": "172.100.100.0/24"}, readMgmt(t, topologyFile))

	require.Len(t, logs.all(), 1)
	assert.Contains(t, logs.all()[0], "Using the lab's specified mgmt network")
	assert.Contains(t, logs.all()[0], "network=custom")
}

// labDeployedBefore is the topology of a lab whose earlier deployment wrote its management network into it
const labDeployedBefore = `name: demo
mgmt:
  network: demo
  ipv4-subnet: 10.200.5.0/24
  ipv6-subnet: fd00:200:0:5::/64
`

func TestEnsureMgmtNetwork_GivesALabDeployedBeforeItsSubnetsBack(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	topologyFile := writeTopology(t, labDeployedBefore)

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", nil))

	require.Contains(t, networks.created, "demo")
	assert.Equal(t, []network.IPAMConfig{
		{Subnet: "10.200.5.0/24"},
		{Subnet: "fd00:200:0:5::/64"},
	}, networks.created["demo"].IPAM.Config)
	assert.Equal(t, "10.200.5.0/24", readMgmt(t, topologyFile)["ipv4-subnet"])
}

func TestEnsureMgmtNetwork_GivesALabDeployedBeforeOtherSubnetsIfItsOnesAreTaken(t *testing.T) {
	networks := createFakeNetworks("10.200.5.0/24")
	allocator := &Allocator{client: networks, ranges: testMgmt}
	topologyFile := writeTopology(t, labDeployedBefore)

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", nil))

	assert.Equal(t, map[string]any{
		"network":     "demo",
		"ipv4-subnet": "10.200.0.0/24",
		"ipv6-subnet": "fd00:200::/64",
	}, readMgmt(t, topologyFile))
}

func TestEnsureMgmtNetwork_DoesNotReuseSubnetsOutsideTheRanges(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	topologyFile := writeTopology(t, strings.ReplaceAll(labDeployedBefore, "10.200.5.0/24", "172.31.5.0/24"))

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", nil))

	assert.Equal(t, "10.200.0.0/24", readMgmt(t, topologyFile)["ipv4-subnet"])
}

func TestEnsureMgmtNetwork_UsesTheLabsNetworkIfItStillExists(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	_, err := networks.NetworkCreate(context.Background(), "demo", network.CreateOptions{
		IPAM: &network.IPAM{Config: []network.IPAMConfig{{Subnet: "10.200.5.0/24"}}},
	})
	require.NoError(t, err)
	logs := &logCollector{}
	topologyFile := writeTopology(t, labDeployedBefore)

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", logs.log))

	assert.Len(t, networks.created, 1)
	content, err := os.ReadFile(topologyFile)
	require.NoError(t, err)
	assert.Equal(t, labDeployedBefore, string(content))

	require.Len(t, logs.all(), 1)
	assert.Contains(t, logs.all()[0], "Using the lab's management network")
}

func TestEnsureMgmtNetwork_KeepsOtherManagementSettings(t *testing.T) {
	allocator := &Allocator{client: createFakeNetworks(), ranges: testMgmt}
	topologyFile := writeTopology(t, "name: demo\nmgmt:\n  mtu: 9000\n")

	require.NoError(t, allocator.Ensure(context.Background(), topologyFile, "demo", nil))

	mgmt := readMgmt(t, topologyFile)
	assert.Equal(t, 9000, mgmt["mtu"])
	assert.Equal(t, "demo", mgmt["network"])
}

func TestEnsureMgmtNetwork_FailsWhenNoManagementNetworkIsLeft(t *testing.T) {
	networks := createFakeNetworks("10.200.0.0/16")
	allocator := &Allocator{client: networks, ranges: testMgmt}
	logs := &logCollector{}
	topologyFile := writeTopology(t, "name: demo\n")

	err := allocator.Ensure(context.Background(), topologyFile, "demo", logs.log)

	require.ErrorContains(t, err, "no free management network left in 10.200.0.0/16")
	assert.Nil(t, readMgmt(t, topologyFile))

	require.Len(t, logs.all(), 1)
	assert.Contains(t, logs.all()[0], "Failed to create management network")
	assert.Contains(t, logs.all()[0], "no free management network left")
}

func TestEnsureMgmtNetwork_ReportsOtherDockerErrorsRightAway(t *testing.T) {
	networks := createFakeNetworks()
	networks.createErr = errors.New("permission denied")
	allocator := &Allocator{client: networks, ranges: testMgmt}
	logs := &logCollector{}

	err := allocator.Ensure(context.Background(), writeTopology(t, "name: demo\n"), "demo", logs.log)

	require.ErrorContains(t, err, "permission denied")
	require.Len(t, logs.all(), 1)
	assert.Contains(t, logs.all()[0], "Failed to create management network")
}

func TestEnsureMgmtNetwork_FailsForATopologyThatIsNoMapping(t *testing.T) {
	allocator := &Allocator{client: createFakeNetworks(), ranges: testMgmt}

	err := allocator.Ensure(context.Background(), writeTopology(t, "- demo\n"), "demo", nil)

	require.Error(t, err)
}

func TestRemoveMgmtNetwork_FreesTheSubnetsOfTheLab(t *testing.T) {
	networks := createFakeNetworks()
	allocator := &Allocator{client: networks, ranges: testMgmt}
	first := writeTopology(t, "name: one\n")
	require.NoError(t, allocator.Ensure(context.Background(), first, "one", nil))

	require.NoError(t, allocator.Remove(context.Background(), "one"))

	assert.NotContains(t, networks.created, "one")

	second := writeTopology(t, "name: two\n")
	require.NoError(t, allocator.Ensure(context.Background(), second, "two", nil))
	assert.Equal(t, readMgmt(t, first)["ipv4-subnet"], readMgmt(t, second)["ipv4-subnet"])
	assert.Equal(t, readMgmt(t, first)["ipv6-subnet"], readMgmt(t, second)["ipv6-subnet"])
}

func TestRemoveMgmtNetwork_SucceedsForALabWithoutNetwork(t *testing.T) {
	allocator := &Allocator{client: createFakeNetworks(), ranges: testMgmt}

	assert.NoError(t, allocator.Remove(context.Background(), "demo"))
}

func TestRemoveMgmtNetwork_ReportsOtherDockerErrors(t *testing.T) {
	networks := createFakeNetworks()
	networks.removeErr = errors.New("error while removing network: network demo has active endpoints")
	allocator := &Allocator{client: networks, ranges: testMgmt}

	assert.ErrorContains(t, allocator.Remove(context.Background(), "demo"), "active endpoints")
}

// logCollector records the lines the allocator writes to a log stream.
type logCollector struct {
	mu    sync.Mutex
	lines []string
}

func (c *logCollector) log(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.lines = append(c.lines, line)
}

func (c *logCollector) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]string{}, c.lines...)
}
