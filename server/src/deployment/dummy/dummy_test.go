package dummy

import (
	"github.com/antimony-team/antimony/server/src/deployment"
)

// The dummy provider is exercised by the Go test suite in the test package, this only makes sure it stays a
// complete provider.
var _ deployment.Provider = (*Provider)(nil)
