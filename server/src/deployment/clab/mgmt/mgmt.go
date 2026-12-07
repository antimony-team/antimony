package mgmt

import (
	"context"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/utils"
	"github.com/antimony-team/antimony/server/src/utils/serverlog"
)

// Subnets are the subnets of a lab's management network.
type Subnets struct {
	IPv4 netip.Prefix
	IPv6 netip.Prefix
}

// Allocator gives every lab on Docker a management network of its own, taken from the configured ranges. Containerlab
// has no way to allocate them from a range.
type Allocator struct {
	// client is containerlab's Docker client
	client client.APIClient
	// ranges holds the ranges the management networks of the labs are taken from
	ranges config.MgmtConfig
}

// CreateAllocator creates an allocator that creates the management networks with the Docker client.
func CreateAllocator(client client.APIClient, ranges config.MgmtConfig) *Allocator {
	return &Allocator{client: client, ranges: ranges}
}

// Ensure assigns the lab a management network of its own, unless its topology already defines one. The
// network is created in Docker and written into the topology, containerlab then uses the existing network.
func (a *Allocator) Ensure(
	ctx context.Context,
	topologyFile string,
	instanceName string,
	onLog deployment.LogFunc,
) error {
	definition, err := os.ReadFile(topologyFile)
	if err != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.ErrorLevel,
			"Failed to read topology for management network",
			"instance", instanceName,
			"err", err.Error(),
		))
		return err
	}

	var document yaml.Node
	if err := yaml.Unmarshal(definition, &document); err != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.ErrorLevel,
			"Failed to parse topology for management network",
			"instance", instanceName,
			"err", err.Error(),
		))
		return err
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.ErrorLevel,
			"Failed to parse topology for management network",
			"instance", instanceName,
			"err", utils.ErrInvalidTopology.Error(),
		))

		return utils.ErrInvalidTopology
	}
	root := document.Content[0]

	if hasMgmtNetwork(root, instanceName, onLog) {
		return nil
	}

	mgmt, err := a.createNetwork(ctx, instanceName)
	if err != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.ErrorLevel,
			"Failed to create management network",
			"instance", instanceName,
			"err", err.Error(),
		))
		return err
	}

	onLog.Log(serverlog.CreateAntimonyLog(
		serverlog.InfoLevel,
		"Created auto assigned management network",
		"network", instanceName,
		"ipv4", mgmt.IPv4.String(),
		"ipv6", mgmt.IPv6.String(),
	))

	setMgmtNetwork(root, instanceName, mgmt)

	encoded, err := utils.EncodeYaml(&document)
	if err == nil {
		err = os.WriteFile(topologyFile, []byte(encoded), 0o644)
	}

	if err != nil {
		// The network would otherwise block its subnets without the topology knowing about it
		_ = a.client.NetworkRemove(ctx, instanceName)

		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.ErrorLevel,
			"Failed to write management network into topology",
			"instance", instanceName,
			"err", err.Error(),
		))

		return err
	}

	return nil
}

// Network returns the subnets of a lab's management network, which it creates if the lab doesn't have one yet.
func (a *Allocator) Network(ctx context.Context, instanceName string) (Subnets, error) {
	existing, err := a.client.NetworkInspect(ctx, instanceName, network.InspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return a.createNetwork(ctx, instanceName)
	}
	if err != nil {
		return Subnets{}, err
	}

	var subnets Subnets
	for _, ipam := range existing.IPAM.Config {
		if prefix, err := netip.ParsePrefix(ipam.Subnet); err == nil {
			if prefix.Addr().Is4() {
				subnets.IPv4 = prefix
			} else {
				subnets.IPv6 = prefix
			}
		}
	}
	if !subnets.IPv4.IsValid() {
		return Subnets{}, fmt.Errorf("management network %s has no IPv4 subnet", instanceName)
	}

	return subnets, nil
}

// createNetwork creates the lab's management network with the first subnets of the ranges that Docker accepts. Docker
// rejects subnets that overlap any other network, so deploys that run at the same time can't get the same one.
func (a *Allocator) createNetwork(ctx context.Context, instanceName string) (Subnets, error) {
	count := 1 << (a.ranges.IPv4Prefix - a.ranges.IPv4.Bits())
	for i := range count {
		subnets := Subnets{
			IPv4: nthSubnet(a.ranges.IPv4, a.ranges.IPv4Prefix, i),
			IPv6: nthSubnet(a.ranges.IPv6, a.ranges.IPv6Prefix, i),
		}

		_, err := a.client.NetworkCreate(ctx, instanceName, network.CreateOptions{
			EnableIPv6: new(true),
			IPAM: &network.IPAM{Config: []network.IPAMConfig{
				{Subnet: subnets.IPv4.String()},
				{Subnet: subnets.IPv6.String()},
			}},
		})
		if err == nil {
			return subnets, nil
		}
		if !isPoolOverlap(err) {
			return Subnets{}, err
		}
	}

	return Subnets{}, fmt.Errorf("no free management network left in %s", a.ranges.IPv4)
}

// isPoolOverlap reports whether Docker rejected a network because a subnet overlaps another network.
func isPoolOverlap(err error) bool {
	return strings.Contains(err.Error(), "Pool overlaps with other one on this address space")
}

// nthSubnet returns the nth network with the given prefix length in the range.
func nthSubnet(pool netip.Prefix, bits int, n int) netip.Prefix {
	addr := pool.Addr().AsSlice()
	offset := new(big.Int).Lsh(big.NewInt(int64(n)), uint(len(addr)*8-bits))
	sum := new(big.Int).Add(new(big.Int).SetBytes(addr), offset).FillBytes(make([]byte, len(addr)))

	subnetAddr, _ := netip.AddrFromSlice(sum)
	return netip.PrefixFrom(subnetAddr, bits)
}

// hasMgmtNetwork reports whether the topology defines the network or a subnet of its management network.
// If a mgmt network is specified, it will be logged using the onLog function.
func hasMgmtNetwork(root *yaml.Node, instanceName string, onLog deployment.LogFunc) bool {
	mgmt := utils.MappingValue(root, "mgmt")
	if mgmt == nil || mgmt.Kind != yaml.MappingNode {
		return false
	}

	if mgmtNetwork := utils.MappingValue(mgmt, "network"); mgmtNetwork != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.InfoLevel,
			"Using the lab's specified mgmt network",
			"instance", instanceName,
			"network", mgmtNetwork.Value,
		))

		return true
	}

	if mgmtIpv4 := utils.MappingValue(mgmt, "ipv4-subnet"); mgmtIpv4 != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.InfoLevel,
			"Using the lab's specified mgmt IPv4 subnet",
			"instance", instanceName,
			"ipv4", mgmtIpv4.Value,
		))

		return true
	}

	if mgmtIpv6 := utils.MappingValue(mgmt, "ipv6-subnet"); mgmtIpv6 != nil {
		onLog.Log(serverlog.CreateAntimonyLog(
			serverlog.InfoLevel,
			"Using the lab's specified mgmt IPv6 subnet",
			"instance", instanceName,
			"ipv6", mgmtIpv6.Value,
		))

		return true
	}

	return false
}

// setMgmtNetwork writes the management network into the topology. Other keys of the mgmt block stay.
func setMgmtNetwork(root *yaml.Node, instanceName string, mgmt Subnets) {
	mgmtNode := utils.MappingValue(root, "mgmt")
	if mgmtNode == nil {
		mgmtNode = &yaml.Node{}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "mgmt"}, mgmtNode)
	}
	if mgmtNode.Kind != yaml.MappingNode {
		*mgmtNode = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}

	utils.SetMappingValue(mgmtNode, "network", instanceName)
	utils.SetMappingValue(mgmtNode, "ipv4-subnet", mgmt.IPv4.String())
	utils.SetMappingValue(mgmtNode, "ipv6-subnet", mgmt.IPv6.String())
}
