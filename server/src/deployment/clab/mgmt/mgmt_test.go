package mgmt

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/utils"
)

/*
 * The management networks of the labs.
 *
 * Every lab on Docker gets subnets of the pool when it's created, which are written into the containerlab topology it
 * deploys. A topology can set its own subnets, outside the pool.
 */

// testMgmt holds the ranges of the default config
var testMgmt = config.MgmtConfig{
	IPv4:       netip.MustParsePrefix("10.200.0.0/16"),
	IPv4Prefix: 24,
	IPv6:       netip.MustParsePrefix("fd00:200::/48"),
	IPv6Prefix: 64,
}

var testSubnets = Subnets{
	IPv4: netip.MustParsePrefix("10.200.3.0/24"),
	IPv6: netip.MustParsePrefix("fd00:200:0:3::/64"),
}

func prefixes(subnets ...string) []netip.Prefix {
	result := make([]netip.Prefix, 0, len(subnets))
	for _, subnet := range subnets {
		result = append(result, netip.MustParsePrefix(subnet))
	}

	return result
}

func readMgmt(t *testing.T, definition string) map[string]any {
	t.Helper()

	var topology struct {
		Mgmt map[string]any `yaml:"mgmt"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(definition), &topology))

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

func TestFree_ReturnsTheFirstSubnetsOfThePool(t *testing.T) {
	subnets, err := Free(testMgmt, nil)
	require.NoError(t, err)

	assert.Equal(t, "10.200.0.0/24", subnets.IPv4.String())
	assert.Equal(t, "fd00:200::/64", subnets.IPv6.String())
}

func TestFree_SkipsTheSubnetsOfOtherLabs(t *testing.T) {
	subnets, err := Free(testMgmt, prefixes("10.200.0.0/24", "10.200.1.0/24", "fd00:200::/64"))
	require.NoError(t, err)

	assert.Equal(t, "10.200.2.0/24", subnets.IPv4.String())
	assert.Equal(t, "fd00:200:0:1::/64", subnets.IPv6.String(), "the families are taken independently")
}

func TestFree_SkipsTheSubnetsOfLabsOfAnEarlierConfig(t *testing.T) {
	// The labs got /23 and /25 networks before the config changed to /24
	subnets, err := Free(testMgmt, prefixes("10.200.0.0/23", "10.200.2.128/25", "10.200.4.0/23"))
	require.NoError(t, err)

	assert.Equal(t, "10.200.3.0/24", subnets.IPv4.String())
}

func TestFree_FailsWhenThePoolIsExhausted(t *testing.T) {
	pool := testMgmt
	pool.IPv4 = netip.MustParsePrefix("10.200.0.0/23")

	_, err := Free(pool, prefixes("10.200.0.0/24", "10.200.1.0/24"))
	assert.ErrorIs(t, err, utils.ErrMgmtPoolExhausted)
}

func TestSet_NamesTheNetworkAfterTheLabAndGivesItTheSubnets(t *testing.T) {
	definition, err := Set("name: sb-demo\ntopology: {}\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"network":     "sb-demo",
		"ipv4-subnet": "10.200.3.0/24",
		"ipv6-subnet": "fd00:200:0:3::/64",
	}, readMgmt(t, definition))
}

func TestSet_KeepsTheSubnetsOfTheTopology(t *testing.T) {
	definition, err := Set("name: sb-demo\nmgmt:\n  ipv4-subnet: 192.168.50.0/24\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	mgmt := readMgmt(t, definition)
	assert.Equal(t, "192.168.50.0/24", mgmt["ipv4-subnet"])
	assert.Equal(t, "fd00:200:0:3::/64", mgmt["ipv6-subnet"], "a family the topology doesn't set gets the lab's subnet")
}

func TestSet_GivesAnEmptySubnetTheLabsOne(t *testing.T) {
	definition, err := Set("name: sb-demo\nmgmt:\n  ipv4-subnet: \"\"\n  ipv6-subnet:\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	mgmt := readMgmt(t, definition)
	assert.Equal(t, "10.200.3.0/24", mgmt["ipv4-subnet"])
	assert.Equal(t, "fd00:200:0:3::/64", mgmt["ipv6-subnet"])
}

func TestSet_ReplacesTheNetworkOfTheTopology(t *testing.T) {
	definition, err := Set("name: sb-demo\nmgmt:\n  network: shared\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	assert.Equal(t, "sb-demo", readMgmt(t, definition)["network"])
}

func TestSet_KeepsOtherManagementSettings(t *testing.T) {
	definition, err := Set("# kept\nname: sb-demo\nmgmt:\n  mtu: 9000\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	assert.Equal(t, 9000, readMgmt(t, definition)["mtu"])
	assert.Contains(t, definition, "# kept")
}

func TestSet_FailsForATopologyThatIsNoMapping(t *testing.T) {
	_, err := Set("- a\n- b\n", "sb-demo", testSubnets)
	assert.ErrorIs(t, err, utils.ErrInvalidTopology)
}

func TestReserved_KeepsTheSubnetsTheTopologyUses(t *testing.T) {
	definition, err := Set("name: sb-demo\n", "sb-demo", testSubnets)
	require.NoError(t, err)

	reserved, err := Reserved(testMgmt, testSubnets, definition)
	require.NoError(t, err)
	assert.Equal(t, testSubnets, reserved)
}

func TestReserved_HasNoSubnetForAFamilyTheTopologySetsItself(t *testing.T) {
	definition := "name: sb-demo\nmgmt:\n  ipv4-subnet: 192.168.50.0/24\n  ipv6-subnet: fd00:200:0:3::/64\n"

	reserved, err := Reserved(testMgmt, testSubnets, definition)
	require.NoError(t, err)

	assert.False(t, reserved.IPv4.IsValid())
	assert.Equal(t, testSubnets.IPv6, reserved.IPv6)
}

func TestReserved_AcceptsSubnetsDockerPicks(t *testing.T) {
	reserved, err := Reserved(testMgmt, testSubnets, "name: sb-demo\nmgmt:\n  ipv4-subnet: auto\n  ipv6-subnet: auto\n")
	require.NoError(t, err)

	assert.Equal(t, Subnets{}, reserved)
}

func TestReserved_RejectsASubnetOfThePool(t *testing.T) {
	for _, definition := range []string{
		"name: sb-demo\nmgmt:\n  ipv4-subnet: 10.200.7.0/24\n",
		"name: sb-demo\nmgmt:\n  ipv4-subnet: 10.0.0.0/8\n",
		"name: sb-demo\nmgmt:\n  ipv6-subnet: fd00:200:0:7::/64\n",
	} {
		_, err := Reserved(testMgmt, testSubnets, definition)
		assert.ErrorIs(t, err, utils.ErrInvalidTopology, definition)
	}
}
