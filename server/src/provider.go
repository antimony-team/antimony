package main

import (
	"time"

	"github.com/charmbracelet/log"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab"
	"github.com/antimony-team/antimony/server/src/deployment/dummy"
)

// createDeploymentProvider creates the deployment provider the config selects.
func createDeploymentProvider(antimonyConfig *config.AntimonyConfig) deployment.Provider {
	switch antimonyConfig.Deployment.Provider {
	case config.DeploymentProviders.Clabernetes:
		log.Info("Using the Clabernetes deployment provider.")
		return clab.CreateC9sProvider()
	case config.DeploymentProviders.Dummy:
		log.Warn("Using the dummy deployment provider. Labs will not actually be deployed.")
		provider := dummy.CreateProvider()

		// Behave like a real provider where the interface can observe it.
		provider.DeployDelay = time.Second
		provider.EchoShells = true
		provider.EmitContainerLogs = true

		return provider
	default:
		log.Info("Using the Containerlab deployment provider.")
		return clab.CreateDockerProvider(antimonyConfig.Deployment.Mgmt)
	}
}
