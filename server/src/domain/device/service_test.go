package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/config"
)

// createService creates the service with a kinds config file of the given contents
func createService(t *testing.T, kindsConfig string) *Service {
	t.Helper()

	path := filepath.Join(t.TempDir(), "kinds.conf.yml")
	require.NoError(t, os.WriteFile(path, []byte(kindsConfig), 0o600))

	return CreateService(&config.AntimonyConfig{Containerlab: config.ClabConfig{KindsConfig: path}})
}

func TestBuiltinKinds_AreContainerlabKindsWithValidPatterns(t *testing.T) {
	service := createService(t, "")

	for kind, kindConfig := range service.kinds {
		assert.NotNil(t, service.registry.Kind(kind), "%s isn't a containerlab kind", kind)

		for _, pattern := range kindConfig.Interfaces {
			assert.Equal(t, 1, strings.Count(pattern.Pattern, "$"), "%s: %s needs one $", kind, pattern.Pattern)
		}
	}
}

func TestGet_ListsTheKindsWithInterfacesByName(t *testing.T) {
	service := createService(t, "my_kind:\n  sshNamespace: test\n")

	devices := service.Get()
	require.NotEmpty(t, devices)

	assert.IsIncreasing(t, kindsOf(devices))
	assert.NotContains(t, kindsOf(devices), "my_kind", "a kind without interfaces uses eth1, eth2, …")
}

func TestKindsConfig_OverridesEachFieldOnItsOwn(t *testing.T) {
	service := createService(t, `
cisco_xrd:
  sshPassword: secret
nokia_srlinux:
  interfaces:
    - pattern: ethernet-1/$
      start: 1
`)

	assert.Equal(t, "vrf-default", *service.SSHNamespace("cisco_xrd"), "the built-in namespace stays")
	assert.Equal(t, []InterfacePattern{{Pattern: "Gi0-0-0-$", Start: 0}}, service.kinds["cisco_xrd"].Interfaces)
	assert.Equal(t, []InterfacePattern{{Pattern: "ethernet-1/$", Start: 1}}, service.kinds["nokia_srlinux"].Interfaces)
}

func TestKindsConfig_MissingOrInvalidFileKeepsTheBuiltInKinds(t *testing.T) {
	builtin := createService(t, "")

	missing := CreateService(&config.AntimonyConfig{
		Containerlab: config.ClabConfig{KindsConfig: filepath.Join(t.TempDir(), "missing.yml")},
	})
	assert.Equal(t, builtin.Get(), missing.Get())

	invalid := createService(t, "nokia_srlinux:\n  interfaces: [unclosed\n")
	assert.Equal(t, builtin.Get(), invalid.Get())

	// A typo would otherwise be ignored without a word
	unknownField := createService(t, "nokia_srlinux:\n  sshPasword: secret\n")
	assert.Equal(t, builtin.Get(), unknownField.Get())
	_, password := unknownField.SSHLogin("nokia_srlinux")
	assert.Equal(t, "NokiaSrl1!", *password)
}

func TestSSHLogin(t *testing.T) {
	service := createService(t, `
cisco_csr1000v:
  sshPassword: secret
juniper_vmx:
  sshUsername: operator
  sshPassword: secret
`)

	cases := []struct {
		kind     string
		username string
		password *string
	}{
		{kind: "nokia_srlinux", username: "admin", password: new("NokiaSrl1!")},
		{kind: "srl", username: "admin", password: new("NokiaSrl1!")},
		{kind: "cisco_xrd", username: "clab", password: new("clab@123")},
		{kind: "cisco_csr1000v", username: "admin", password: new("secret")},
		{kind: "juniper_vmx", username: "operator", password: new("secret")},
		{kind: "linux", username: "admin", password: nil},
		{kind: "unknown", username: "admin", password: nil},
	}

	for _, testCase := range cases {
		t.Run(testCase.kind, func(t *testing.T) {
			username, password := service.SSHLogin(testCase.kind)
			assert.Equal(t, testCase.username, username)
			assert.Equal(t, testCase.password, password)
		})
	}
}

func kindsOf(devices []DeviceConfig) []string {
	kinds := make([]string, 0, len(devices))
	for _, item := range devices {
		kinds = append(kinds, item.Kind)
	}

	return kinds
}
