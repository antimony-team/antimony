package test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/domain/device"
	"github.com/antimony-team/antimony/server/src/domain/serverconfig"
)

/*
 * GET /devices
 */

func TestGetDevices_ReturnsTheBuiltInKinds(t *testing.T) {
	h := NewHarness(t)

	var devices []device.DeviceConfig
	h.GET("/devices", h.Seed.Admin.Token).RequireOk(&devices)

	kinds := make([]string, 0, len(devices))
	for _, item := range devices {
		kinds = append(kinds, item.Kind)
	}

	assert.Contains(t, kinds, "nokia_srlinux")
	assert.Contains(t, kinds, "cisco_xrd")
	assert.NotContains(t, kinds, "linux", "kinds that name their interfaces eth1, eth2, … aren't listed")
}

func TestGetDevices_CarriesTheInterfaceNamingRules(t *testing.T) {
	h := NewHarness(t)

	var devices []device.DeviceConfig
	h.GET("/devices", h.Seed.Admin.Token).RequireOk(&devices)

	assert.Equal(t, []device.InterfacePattern{
		{Pattern: "e1-$", Start: 1},
		{Pattern: "ethernet-1/$", Start: 1},
	}, findDevice(t, devices, "nokia_srlinux").Interfaces)
}

func TestGetDevices_KindsConfigOverridesTheBuiltInKinds(t *testing.T) {
	h := NewHarness(t, WithKindsConfig(`
nokia_srlinux:
  interfaces:
    - pattern: ethernet-1/$
      start: 1
my_kind:
  interfaces:
    - pattern: port$
      start: 0
`))

	var devices []device.DeviceConfig
	h.GET("/devices", h.Seed.Admin.Token).RequireOk(&devices)

	assert.Equal(t, []device.InterfacePattern{{Pattern: "ethernet-1/$", Start: 1}},
		findDevice(t, devices, "nokia_srlinux").Interfaces, "the list replaces the built-in one")
	assert.Equal(t, []device.InterfacePattern{{Pattern: "port$", Start: 0}},
		findDevice(t, devices, "my_kind").Interfaces, "a kind that isn't built in is added")
}

func TestGetDevices_NeverSendsTheLogins(t *testing.T) {
	h := NewHarness(t, WithKindsConfig("nokia_srlinux:\n  sshUsername: operator\n  sshPassword: secret\n"))

	body := h.GET("/devices", h.Seed.Admin.Token).RequireStatus(http.StatusOK).Body()

	assert.NotContains(t, body, "operator")
	assert.NotContains(t, body, "secret")
	assert.NotContains(t, body, "NokiaSrl1!", "containerlab's default password")
}

func TestGetDevices_IsTheSameForEveryUser(t *testing.T) {
	h := NewHarness(t)

	// The device catalogue is static configuration, not per-user data.
	var asAdmin, asOutsider []device.DeviceConfig
	h.GET("/devices", h.Seed.Admin.Token).RequireOk(&asAdmin)
	h.GET("/devices", h.Seed.Outsider.Token).RequireOk(&asOutsider)

	assert.Equal(t, asAdmin, asOutsider)
}

func TestGetDevices_RequiresAuthentication(t *testing.T) {
	h := NewHarness(t)

	h.GET("/devices", "").RequireError(http.StatusUnauthorized, 401)
	h.GET("/devices", "garbage").RequireError(498, 498)
}

// findDevice returns the device of a kind from the response of GET /devices
func findDevice(t *testing.T, devices []device.DeviceConfig, kind string) device.DeviceConfig {
	t.Helper()

	for _, item := range devices {
		if item.Kind == kind {
			return item
		}
	}

	require.Failf(t, "missing device", "no device of the kind %s", kind)
	return device.DeviceConfig{}
}

/*
 * GET /clab-schema
 */

func TestGetClabSchema_IsPublic(t *testing.T) {
	h := NewHarness(t)

	// The schema is needed by the editor before the user has logged in, so it is deliberately
	// outside the authenticated route groups.
	h.GET("/clab-schema", "").RequireStatus(http.StatusOK)
}

func TestGetClabSchema_ReturnsAJsonSchemaObject(t *testing.T) {
	h := NewHarness(t)

	var schema map[string]any
	h.GET("/clab-schema", "").RequireOk(&schema)

	assert.NotEmpty(t, schema)
	assert.Contains(t, schema, "properties", "the payload must be the containerlab JSON schema")

	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, properties, "topology")
	assert.Contains(t, properties, "name")
}

func TestGetClabSchema_MatchesTheSchemaUsedForValidation(t *testing.T) {
	h := NewHarness(t)

	var overHttp map[string]any
	h.GET("/clab-schema", "").RequireOk(&overHttp)

	// The endpoint must serve the very schema the topology validator uses, otherwise the editor
	// would accept definitions the API then rejects.
	assert.JSONEq(t, h.SchemaService.Get(), toJSON(t, overHttp))
}

func TestGetClabSchema_IgnoresAnAccessToken(t *testing.T) {
	h := NewHarness(t)

	// A garbage token must not turn a public endpoint into a 498.
	h.GET("/clab-schema", "garbage").RequireStatus(http.StatusOK)
}

/*
 * GET /clab-schema/annotations
 */

func TestGetAnnotationsSchema_IsPublic(t *testing.T) {
	h := NewHarness(t)

	// Like the containerlab schema, the editor needs it before the user has logged in.
	h.GET("/clab-schema/annotations", "").RequireStatus(http.StatusOK)
	h.GET("/clab-schema/annotations", "garbage").RequireStatus(http.StatusOK)
}

func TestGetAnnotationsSchema_ReturnsTheAnnotationsSchema(t *testing.T) {
	h := NewHarness(t)

	var schema map[string]any
	h.GET("/clab-schema/annotations", "").RequireOk(&schema)

	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "the payload must be a JSON schema")
	assert.Contains(t, properties, "nodeAnnotations")
}

func TestGetAnnotationsSchema_MatchesTheSchemaUsedForValidation(t *testing.T) {
	h := NewHarness(t)

	var overHttp map[string]any
	h.GET("/clab-schema/annotations", "").RequireOk(&overHttp)

	// Otherwise the editor would accept annotations the API then rejects.
	assert.JSONEq(t, h.SchemaService.GetAnnotations(), toJSON(t, overHttp))
}

/*
 * GET /server-config
 */

func TestGetServerConfig_ReportsCaptureAndDeploymentSettings(t *testing.T) {
	h := NewHarness(t)

	var serverConfig serverconfig.ServerConfig
	h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

	assert.True(t, serverConfig.SSHConfig.Enabled)
	assert.Equal(t, 6969, serverConfig.SSHConfig.Port)
	assert.True(t, serverConfig.CaptureConfig.Enabled)
	assert.Equal(t, []string{"lo", "gway-*", "monit_in", "mgmt0*"},
		serverConfig.CaptureConfig.ExcludedInterfaces)
	assert.Equal(t, "containerlab", serverConfig.DeploymentConfig.Provider)
}

func TestGetServerConfig_ReflectsTheConfiguredProvider(t *testing.T) {
	for _, provider := range []config.DeploymentProvider{config.DeploymentProviders.Clabernetes, config.DeploymentProviders.Dummy} {
		t.Run(string(provider), func(t *testing.T) {
			h := NewHarness(t, WithDeploymentProvider(provider))

			var serverConfig serverconfig.ServerConfig
			h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

			assert.Equal(t, string(provider), serverConfig.DeploymentConfig.Provider)
		})
	}
}

func TestGetServerConfig_ReflectsDisabledCapture(t *testing.T) {
	h := NewHarness(t, WithCaptureEnabled(false))

	var serverConfig serverconfig.ServerConfig
	h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

	assert.False(t, serverConfig.CaptureConfig.Enabled)
	assert.True(t, serverConfig.SSHConfig.Enabled, "capture and the SSH server are switched separately")
}

func TestGetServerConfig_ReflectsADisabledSSHServer(t *testing.T) {
	h := NewHarness(t, WithSSHEnabled(false))

	var serverConfig serverconfig.ServerConfig
	h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

	assert.False(t, serverConfig.SSHConfig.Enabled)
	assert.True(t, serverConfig.CaptureConfig.Enabled, "capture and the SSH server are switched separately")
}

func TestGetServerConfig_ReflectsCustomExcludedInterfaces(t *testing.T) {
	h := NewHarness(t, WithExcludedInterfaces("eth9", "dummy*"))

	var serverConfig serverconfig.ServerConfig
	h.GET("/server-config", h.Seed.Admin.Token).RequireOk(&serverConfig)

	assert.Equal(t, []string{"eth9", "dummy*"}, serverConfig.CaptureConfig.ExcludedInterfaces)
}

func TestGetServerConfig_IsVisibleToNonAdmins(t *testing.T) {
	h := NewHarness(t)

	// Every authenticated client needs this to know whether capture is available.
	var serverConfig serverconfig.ServerConfig
	h.GET("/server-config", h.Seed.Outsider.Token).RequireOk(&serverConfig)

	assert.Equal(t, "containerlab", serverConfig.DeploymentConfig.Provider)
}

func TestGetServerConfig_RequiresAuthentication(t *testing.T) {
	h := NewHarness(t)

	h.GET("/server-config", "").RequireError(http.StatusUnauthorized, 401)
	h.GET("/server-config", "garbage").RequireError(498, 498)
}

/*
 * Route surface
 */

func TestRoutes_UnknownPathsAre404(t *testing.T) {
	h := NewHarness(t)

	for _, path := range []string{"/", "/nope", "/collections/extra/segments", "/labs/x/y/z"} {
		t.Run(path, func(t *testing.T) {
			h.GET(path, h.Seed.Admin.Token).RequireStatus(http.StatusNotFound)
		})
	}
}

func TestRoutes_WrongMethodIsRejected(t *testing.T) {
	h := NewHarness(t)

	// gin answers 404 rather than 405 by default, since HandleMethodNotAllowed is off.
	h.POST("/devices", map[string]any{}, h.Seed.Admin.Token).RequireStatus(http.StatusNotFound)
	h.DELETE("/clab-schema", "").RequireStatus(http.StatusNotFound)
}
