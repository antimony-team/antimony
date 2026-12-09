package device

import (
	"bytes"
	_ "embed"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/log"
	clabcore "github.com/srl-labs/containerlab/core"
	clabnodes "github.com/srl-labs/containerlab/nodes"
	"gopkg.in/yaml.v3"

	"github.com/antimony-team/antimony/server/src/config"
)

// The settings Antimony ships for each kind, see the file for what's in it
//
//go:embed kinds.yml
var builtinKinds []byte

// The username terminals log in with if neither kinds.conf.yml nor containerlab knows one
const defaultSSHUsername = "admin"

type (
	Service struct {
		kinds   map[string]KindConfig
		devices []DeviceConfig

		// containerlab's node registry, for the default logins of the kinds
		registry *clabnodes.NodeRegistry
	}
)

func CreateService(config *config.AntimonyConfig) *Service {
	kinds, err := parseKinds(builtinKinds)
	if err != nil {
		log.Fatal("Failed to parse the built-in kinds", "err", err)
	}

	for kind, override := range readKindsConfig(config.Containerlab.KindsConfig) {
		kinds[kind] = kinds[kind].overriddenBy(override)
	}

	devices := make([]DeviceConfig, 0, len(kinds))
	for kind, kindConfig := range kinds {
		if len(kindConfig.Interfaces) > 0 {
			devices = append(devices, DeviceConfig{Kind: kind, Interfaces: kindConfig.Interfaces})
		}
	}
	slices.SortFunc(devices, func(a, b DeviceConfig) int { return strings.Compare(a.Kind, b.Kind) })

	clab := &clabcore.CLab{Reg: clabnodes.NewNodeRegistry()}
	clab.RegisterNodes()

	return &Service{
		kinds:    kinds,
		devices:  devices,
		registry: clab.Reg,
	}
}

// Get returns how the editor names the interfaces of the kinds that don't use eth1, eth2, …
func (s *Service) Get() []DeviceConfig {
	return s.devices
}

// SSHNamespace returns the network namespace the SSH server of a kind runs in, nil if it's the node's own
func (s *Service) SSHNamespace(kind string) *string {
	return s.kinds[kind].SSHNamespace
}

// SSHLogin returns the username and password terminals log in to nodes of a kind with. Each comes from
// kinds.conf.yml, else from containerlab's default login of the kind. Without a password, the server's SSH keys
// are used.
func (s *Service) SSHLogin(kind string) (string, *string) {
	username := defaultSSHUsername
	var password *string

	// The registry also knows the old names of a kind, e.g., srl
	if entry := s.registry.Kind(kind); entry != nil {
		if credentials := entry.GetCredentials(); credentials != nil {
			if credentials.GetUsername() != "" {
				username = credentials.GetUsername()
			}
			if credentials.GetPassword() != "" {
				password = new(credentials.GetPassword())
			}
		}
	}

	kindConfig := s.kinds[kind]
	if kindConfig.SSHUsername != nil {
		username = *kindConfig.SSHUsername
	}
	if kindConfig.SSHPassword != nil {
		password = kindConfig.SSHPassword
	}

	return username, password
}

// readKindsConfig reads the admin's overrides, none if the file is missing or invalid
func readKindsConfig(path string) map[string]KindConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Info("No kinds config file, the kinds use their defaults", "file", path, "err", err)
		return nil
	}

	kinds, err := parseKinds(data)
	if err != nil {
		log.Warn("Failed to parse the kinds config file, the kinds use their defaults", "file", path, "err", err)
		return nil
	}

	log.Info("Loaded the kinds config file", "file", path)
	return kinds
}

// parseKinds reads the settings of kinds by kind name, rejecting unknown fields so a typo doesn't go unnoticed
func parseKinds(data []byte) (map[string]KindConfig, error) {
	kinds := make(map[string]KindConfig)

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	// A file without any kinds, e.g., only comments, is empty
	if err := decoder.Decode(&kinds); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	return kinds, nil
}
