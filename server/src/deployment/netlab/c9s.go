package netlab

import (
	"github.com/antimony-team/antimony/server/src/deployment"
)

// CreateC9sProvider creates a netlab provider for the labs containerlab deploys to clabernetes.
func CreateC9sProvider(provider deployment.Provider) *Provider {
	return &Provider{
		Provider:       provider,
		netlabProvider: "c9s",
	}
}
