package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment/dummy"
)

// Only the dummy branch is exercised here, the other providers need a Docker or Kubernetes
// environment and call log.Fatal when it is missing.
func TestCreateDeploymentProvider_SelectsTheDummyProvider(t *testing.T) {
	provider := createDeploymentProvider(&config.AntimonyConfig{
		Deployment: config.DeploymentConfig{Provider: config.DeploymentProviders.Dummy},
	})

	require.IsType(t, &dummy.Provider{}, provider)

	// The server uses the realistic behaviour, the Go test suite the instant and silent defaults.
	dummyProvider := provider.(*dummy.Provider)
	assert.Positive(t, dummyProvider.DeployDelay)
	assert.True(t, dummyProvider.EchoShells)
	assert.True(t, dummyProvider.EmitContainerLogs)

	assert.Zero(t, dummy.CreateProvider().DeployDelay)
	assert.False(t, dummy.CreateProvider().EchoShells)
	assert.False(t, dummy.CreateProvider().EmitContainerLogs)
}
