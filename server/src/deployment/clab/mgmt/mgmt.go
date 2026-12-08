// Package mgmt gives the labs on Docker management networks of their own. A lab gets subnets of the configured pool
// when it's created, which are written into the containerlab topology it deploys. Containerlab creates the network on
// the deploy and removes it on the destroy, the subnets stay the lab's until it's deleted.
package mgmt

import (
	"fmt"
	"math/big"
	"net/netip"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/utils"
)

// Subnets are the subnets of a lab's management network.
type Subnets = deployment.MgmtSubnets

// Free returns the first subnets of the pool, one of each family, that don't overlap a taken one.
func Free(pool config.MgmtConfig, taken []netip.Prefix) (Subnets, error) {
	ipv4, err := firstFree(pool.IPv4, pool.IPv4Prefix, taken)
	if err != nil {
		return Subnets{}, err
	}

	ipv6, err := firstFree(pool.IPv6, pool.IPv6Prefix, taken)
	if err != nil {
		return Subnets{}, err
	}

	return Subnets{IPv4: ipv4, IPv6: ipv6}, nil
}

// Set writes the lab's management network into its containerlab topology. The network is named after the lab, so that
// every lab has one of its own, and gets the subnets for the families the topology doesn't set itself. Other keys of
// the mgmt block stay.
func Set(definition string, instanceName string, subnets Subnets) (string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(definition), &document); err != nil {
		return "", err
	}

	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return "", utils.ErrInvalidTopology
	}
	root := document.Content[0]

	mgmtNode := utils.MappingValue(root, "mgmt")
	if mgmtNode == nil {
		mgmtNode = &yaml.Node{}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "mgmt"}, mgmtNode)
	}
	if mgmtNode.Kind != yaml.MappingNode {
		*mgmtNode = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}

	utils.SetMappingValue(mgmtNode, "network", instanceName)
	if !isSet(mgmtNode, "ipv4-subnet") {
		utils.SetMappingValue(mgmtNode, "ipv4-subnet", subnets.IPv4.String())
	}
	if !isSet(mgmtNode, "ipv6-subnet") {
		utils.SetMappingValue(mgmtNode, "ipv6-subnet", subnets.IPv6.String())
	}

	return utils.EncodeYaml(&document)
}

// Reserved returns the reserved subnets that a lab's containerlab topology uses, a family whose subnet the topology
// sets itself has none. The topology's own subnets mustn't overlap the pool, the other labs get their subnets from it.
func Reserved(pool config.MgmtConfig, reserved Subnets, definition string) (Subnets, error) {
	used, err := read(definition)
	if err != nil {
		return Subnets{}, err
	}

	ipv4, err := reservedSubnet(pool.IPv4, reserved.IPv4, used.IPv4)
	if err != nil {
		return Subnets{}, err
	}

	ipv6, err := reservedSubnet(pool.IPv6, reserved.IPv6, used.IPv6)
	if err != nil {
		return Subnets{}, err
	}

	return Subnets{IPv4: ipv4, IPv6: ipv6}, nil
}

func reservedSubnet(pool netip.Prefix, reserved netip.Prefix, used netip.Prefix) (netip.Prefix, error) {
	if used.Masked() == reserved {
		return reserved, nil
	}

	if used.IsValid() && used.Overlaps(pool) {
		return netip.Prefix{}, fmt.Errorf(
			"%w: the management subnet %s overlaps %s, which the management networks of the labs are taken from",
			utils.ErrInvalidTopology, used, pool,
		)
	}

	return netip.Prefix{}, nil
}

// read returns the subnets of the management network a containerlab topology sets. A family without one, or with one
// that isn't a prefix, like auto, has none.
func read(definition string) (Subnets, error) {
	var topology struct {
		Mgmt struct {
			IPv4Subnet string `yaml:"ipv4-subnet"`
			IPv6Subnet string `yaml:"ipv6-subnet"`
		} `yaml:"mgmt"`
	}
	if err := yaml.Unmarshal([]byte(definition), &topology); err != nil {
		return Subnets{}, err
	}

	var subnets Subnets
	subnets.IPv4, _ = netip.ParsePrefix(topology.Mgmt.IPv4Subnet)
	subnets.IPv6, _ = netip.ParsePrefix(topology.Mgmt.IPv6Subnet)

	return subnets, nil
}

// firstFree returns the first network of the pool with the prefix length that doesn't overlap a taken one. A taken
// subnet blocks the network it's in, or every network it holds if it's larger, which a lab of an earlier config can
// have. One of the first networks, one more than are blocked, is free, unless the pool has fewer.
func firstFree(pool netip.Prefix, bits int, taken []netip.Prefix) (netip.Prefix, error) {
	candidates := 1
	for _, subnet := range taken {
		if subnet.Addr().BitLen() == pool.Addr().BitLen() {
			candidates += 1 << min(max(bits-subnet.Bits(), 0), 30)
		}
	}

	if bits-pool.Bits() < 62 {
		candidates = min(candidates, 1<<(bits-pool.Bits()))
	}

	for n := range candidates {
		if subnet := nthSubnet(pool, bits, n); !slices.ContainsFunc(taken, subnet.Overlaps) {
			return subnet, nil
		}
	}

	return netip.Prefix{}, fmt.Errorf("%w: %s has no free /%d network", utils.ErrMgmtPoolExhausted, pool, bits)
}

// nthSubnet returns the nth network with the given prefix length in the range.
func nthSubnet(pool netip.Prefix, bits int, n int) netip.Prefix {
	addr := pool.Addr().AsSlice()
	offset := new(big.Int).Lsh(big.NewInt(int64(n)), uint(len(addr)*8-bits))
	sum := new(big.Int).Add(new(big.Int).SetBytes(addr), offset).FillBytes(make([]byte, len(addr)))

	subnetAddr, _ := netip.AddrFromSlice(sum)
	return netip.PrefixFrom(subnetAddr, bits)
}

// isSet reports whether the mapping sets the key to a value.
func isSet(mapping *yaml.Node, key string) bool {
	value := utils.MappingValue(mapping, key)
	return value != nil && value.Value != ""
}
