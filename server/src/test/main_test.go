package test

import (
	"os"
	"path/filepath"
	"testing"
)

// e2eProviderEnv selects the provider of the e2e tests, which deploy the labs for real.
const e2eProviderEnv = "ANTIMONY_E2E_PROVIDER"

// TestMain puts the netlab stub first on PATH, so that the labs of netlab topologies on the dummy run the real netlab
// create, but not netlab up and netlab down (see testdata/netlab-stub/netlab). The e2e tests run the real netlab.
func TestMain(m *testing.M) {
	if os.Getenv(e2eProviderEnv) == "" {
		stubDir, err := filepath.Abs(filepath.Join("testdata", "netlab-stub"))
		if err != nil {
			panic(err)
		}
		if err := os.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
			panic(err)
		}
	}

	os.Exit(m.Run())
}
