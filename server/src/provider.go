package main

import (
	"context"
	"time"

	"github.com/charmbracelet/log"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/deployment/clab"
	"github.com/antimony-team/antimony/server/src/deployment/dummy"
	"github.com/antimony-team/antimony/server/src/deployment/netlab"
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
		return clab.CreateDockerProvider()
	}
}

// createNetlabProvider creates the provider that deploys the netlab labs with the deployment provider, nil if netlab
// isn't enabled. The server doesn't start if netlab is enabled but doesn't run.
func createNetlabProvider(antimonyConfig *config.AntimonyConfig, provider deployment.Provider) *netlab.Provider {
	if !antimonyConfig.Deployment.Netlab.Enabled {
		return nil
	}

	var netlabProvider *netlab.Provider

	log.Info("Deployment of netlab topologies is enabled.")
	if antimonyConfig.Deployment.Provider == config.DeploymentProviders.Clabernetes {
		netlabProvider = netlab.CreateC9sProvider(provider)
	} else {
		netlabProvider = netlab.CreateClabProvider(provider)
	}

	if err := netlabProvider.Check(context.Background()); err != nil {
		log.Fatal("netlab was not able to run.", "err", err.Error())
	}

	return netlabProvider
}
