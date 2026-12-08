package netlab

import (
	"github.com/antimony-team/antimony/server/src/deployment"
)

// CreateClabProvider creates a netlab provider for the labs containerlab deploys on Docker, or the dummy deploys, which
// imitates containerlab on Docker.
func CreateClabProvider(provider deployment.Provider) *Provider {
	return &Provider{
		Provider:       provider,
		netlabProvider: "clab",
	}
}
