//go:build e2e

package clab

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/samber/lo"
	clabdocker "github.com/srl-labs/containerlab/runtime/docker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/antimony-team/antimony/server/src/config"
	"github.com/antimony-team/antimony/server/src/deployment"
	"github.com/antimony-team/antimony/server/src/utils"
)

/*
 * Provider e2e tests.
 *
 * One suite runs against a real provider: containerlab on the local Docker host, or clabernetes in
 * the cluster of the current kubeconfig. It deploys a lab of two linked alpine nodes and walks
 * through every provider method, so the subtests run in order and share the lab.
 *
 * Run them with "task test-e2e-containerlab" or "task test-e2e-clabernetes". ANTIMONY_E2E_PROVIDER
 * selects the provider. Containerlab needs root, since capturing, reading a node's interfaces and
 * its stats enter the node's namespaces.
 */

const (
	e2eProviderEnv = "ANTIMONY_E2E_PROVIDER"
	e2eImageEnv    = "ANTIMONY_E2E_IMAGE"
	// e2eKeepFailedEnv keeps the lab of a failed run, so CI can show what it looked like
	e2eKeepFailedEnv = "ANTIMONY_E2E_KEEP_FAILED"
	// e2eSecretEnv stands for the server's secrets, which the topology mustn't be able to read
	e2eSecretEnv = "ANTIMONY_E2E_SECRET"

	// e2eLogMarker is what the nodes print when they start, the log stream has to deliver it
	e2eLogMarker = "antimony-e2e-started"

	e2eHost1Address = "10.99.0.1"
	e2eHost2Address = "10.99.0.2"
	e2eDialPort     = 4567
)

const e2eTopologyTemplate = `name: %[1]s
topology:
  nodes:
    host1:
      kind: linux
      image: %[2]s
      cmd: sh -c "echo %[3]s; exec sleep infinity"
      env:
        E2E_SECRET: ${%[4]s:=unset}
    host2:
      kind: linux
      image: %[2]s
      cmd: sh -c "echo %[3]s; exec sleep infinity"
  links:
    - endpoints: ["host1:eth1", "host2:eth1"]
`

// e2eMgmt holds the ranges of the default config.
var e2eMgmt = config.MgmtConfig{
	IPv4:       netip.MustParsePrefix("10.200.0.0/16"),
	IPv4Prefix: 24,
	IPv6:       netip.MustParsePrefix("fd00:200::/48"),
	IPv6Prefix: 64,
}

type e2eLab struct {
	provider     deployment.Provider
	providerName string

	name         string
	topologyFile string

	// deployTimeout bounds a deployment, clabernetes has to schedule pods and pull into them
	deployTimeout time.Duration

	// keep leaves the lab deployed after the test
	keep bool
}

func TestProviderE2E(t *testing.T) {
	lab := createE2ELab(t)

	if !t.Run("Deploy", lab.testDeploy) {
		lab.keep = os.Getenv(e2eKeepFailedEnv) != ""
		t.Fatal("the lab didn't deploy, the other tests need it")
	}

	t.Run("Inspect", lab.testInspect)
	t.Run("Exec", lab.testExec)
	t.Run("TopologyEnv", lab.testTopologyEnv)
	t.Run("NetworkInterfaces", lab.testNetworkInterfaces)
	t.Run("LinkBetweenNodes", lab.testLinkBetweenNodes)
	t.Run("DialNode", lab.testDialNode)
	t.Run("ExecInteractive", lab.testExecInteractive)
	t.Run("ReadNodeStats", lab.testReadNodeStats)
	t.Run("OpenCapture", lab.testOpenCapture)
	t.Run("StreamContainerLogs", lab.testStreamContainerLogs)
	t.Run("NodeLifecycle", lab.testNodeLifecycle)
	t.Run("Redeploy", lab.testRedeploy)
	t.Run("MissingNodeContainer", lab.testMissingNodeContainer)

	if t.Failed() && os.Getenv(e2eKeepFailedEnv) != "" {
		lab.keep = true
		t.Logf("keeping lab %s for inspection", lab.name)
		return
	}

	t.Run("Destroy", lab.testDestroy)
	t.Run("Release", lab.testRelease)
}

func createE2ELab(t *testing.T) *e2eLab {
	t.Helper()

	lab := &e2eLab{name: "e2e-" + randomSuffix(t), providerName: os.Getenv(e2eProviderEnv)}

	switch lab.providerName {
	case "containerlab":
		if os.Geteuid() != 0 {
			t.Fatal("the containerlab e2e tests need root, run them with task test-e2e-containerlab")
		}
		lab.provider = CreateDockerProvider(e2eMgmt)
		lab.deployTimeout = 3 * time.Minute
	case "clabernetes":
		lab.provider = CreateC9sProvider()
		lab.deployTimeout = 10 * time.Minute
	default:
		t.Skipf("%s is %q, set it to containerlab or clabernetes", e2eProviderEnv, lab.providerName)
	}

	image := os.Getenv(e2eImageEnv)
	if image == "" {
		image = "alpine:latest"
	}

	// Containerlab puts the lab directory next to the topology file
	lab.topologyFile = filepath.Join(t.TempDir(), "topology.clab.yaml")
	topology := fmt.Sprintf(e2eTopologyTemplate, lab.name, image, e2eLogMarker, e2eSecretEnv)
	t.Setenv(e2eSecretEnv, "leaked")
	require.NoError(t, os.WriteFile(lab.topologyFile, []byte(topology), 0o600))

	t.Cleanup(func() {
		if lab.keep {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()

		if err := lab.provider.Destroy(ctx, lab.topologyFile, lab.name, nil); err != nil {
			t.Logf("cleaning up lab %s failed: %v", lab.name, err)
		}
		if err := lab.provider.Release(ctx, lab.name); err != nil {
			t.Logf("releasing lab %s failed: %v", lab.name, err)
		}
	})

	return lab
}

func (l *e2eLab) testDeploy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), l.deployTimeout)
	defer cancel()

	logs := &logCollector{}
	err := l.provider.Deploy(ctx, l.topologyFile, l.name, logs.log)
	for _, line := range logs.all() {
		t.Log(line)
	}
	require.NoError(t, err)

	assert.NotEmpty(t, logs.all(), "the deployment should report its progress")

	// The nodes may still be starting once the deployment returns
	l.waitForNodeState(t, "host1", deployment.NodeStates.Running)
	l.waitForNodeState(t, "host2", deployment.NodeStates.Running)
}

func (l *e2eLab) testInspect(t *testing.T) {
	ctx := t.Context()

	labs, err := l.provider.InspectLabs(ctx, nil)
	require.NoError(t, err)
	require.Contains(t, labs, l.name)
	assert.ElementsMatch(t, []string{"host1", "host2"}, nodeNames(labs[l.name]))

	nodes, err := l.provider.InspectLab(ctx, l.topologyFile, l.name, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"host1", "host2"}, nodeNames(nodes))

	for _, node := range nodes {
		assert.Equal(t, l.name, node.LabName, "node %s", node.Name)
		assert.Equal(t, deployment.NodeStates.Running, node.State, "node %s", node.Name)
		assert.NotEmpty(t, node.ContainerId, "node %s", node.Name)
		assert.NotEmpty(t, node.ContainerName, "node %s", node.Name)
		assert.Contains(t, node.Image, "alpine", "node %s", node.Name)
		// Every provider reports bare addresses, without a prefix length
		_, err := netip.ParseAddr(node.IPv4Address)
		require.NoError(t, err, "node %s has no valid IPv4 address", node.Name)
		if node.IPv6Address != "" {
			_, err := netip.ParseAddr(node.IPv6Address)
			require.NoError(t, err, "node %s has no valid IPv6 address", node.Name)
		}
	}

	host1, err := l.provider.InspectNode(ctx, l.topologyFile, l.name, "host1", nil)
	require.NoError(t, err)
	assert.Equal(t, "host1", host1.Name)
	assert.Equal(t, deployment.NodeStates.Running, host1.State)

	t.Run("an unknown node is not found", func(t *testing.T) {
		_, err := l.provider.InspectNode(ctx, l.topologyFile, l.name, "missing", nil)
		assert.ErrorIs(t, err, utils.ErrNodeNotFound)
	})

	t.Run("a lab that isn't deployed is not running", func(t *testing.T) {
		missing := "e2e-missing-" + randomSuffix(t)
		file := filepath.Join(t.TempDir(), "topology.clab.yaml")
		topology := fmt.Sprintf(e2eTopologyTemplate, missing, "alpine:latest", e2eLogMarker, e2eSecretEnv)
		require.NoError(t, os.WriteFile(file, []byte(topology), 0o600))

		_, err := l.provider.InspectLab(ctx, file, missing, nil)
		require.ErrorIs(t, err, utils.ErrLabNotRunning)

		labs, err := l.provider.InspectLabs(ctx, nil)
		require.NoError(t, err)
		assert.NotContains(t, labs, missing)
	})
}

func (l *e2eLab) testExec(t *testing.T) {
	ctx := t.Context()

	t.Run("returns the output and a zero exit code", func(t *testing.T) {
		out, code, err := l.provider.Exec(ctx, l.name, "host1", []string{"echo", "hello from host1"})
		require.NoError(t, err)
		assert.Equal(t, 0, code)
		assert.Equal(t, "hello from host1\n", out)
	})

	t.Run("returns the output of stderr too", func(t *testing.T) {
		out, code, err := l.provider.Exec(
			ctx,
			l.name,
			"host1",
			[]string{"sh", "-c", "echo to-stdout; echo to-stderr >&2"},
		)
		require.NoError(t, err)
		assert.Equal(t, 0, code)
		assert.Contains(t, out, "to-stdout")
		assert.Contains(t, out, "to-stderr")
	})

	t.Run("returns the exit code of a failing command", func(t *testing.T) {
		_, code, err := l.provider.Exec(ctx, l.name, "host1", []string{"sh", "-c", "exit 3"})
		require.NoError(t, err)
		assert.Equal(t, 3, code)
	})

	t.Run("runs in the right node", func(t *testing.T) {
		out, _, err := l.provider.Exec(ctx, l.name, "host2", []string{"hostname"})
		require.NoError(t, err)
		assert.Contains(t, strings.TrimSpace(out), "host2")
	})

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, _, err := l.provider.Exec(ctx, l.name, "missing", []string{"true"})
		assertNodeUnavailable(t, err)
	})
}

func (l *e2eLab) testNetworkInterfaces(t *testing.T) {
	interfaces, err := l.provider.GetNetworkInterfaces(t.Context(), l.name, "host1")
	require.NoError(t, err)

	names := lo.Map(interfaces, func(i deployment.NodeInterface, _ int) string { return i.Name })
	assert.NotContains(t, names, "lo")
	require.Contains(t, names, "eth1", "the link's interface is missing")

	eth1, _ := lo.Find(interfaces, func(i deployment.NodeInterface) bool { return i.Name == "eth1" })
	assert.Positive(t, eth1.MTU)
	assert.Regexp(t, `^([0-9a-f]{2}:){5}[0-9a-f]{2}$`, eth1.Address)
	assert.NotEmpty(t, eth1.State)

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, err := l.provider.GetNetworkInterfaces(t.Context(), l.name, "missing")
		assertNodeUnavailable(t, err)
	})
}

// testLinkBetweenNodes addresses the link, the tests after it send traffic over it.
func (l *e2eLab) testLinkBetweenNodes(t *testing.T) {
	l.assertLinkCarriesTraffic(t)
}

// assertLinkCarriesTraffic addresses both ends of the link between the nodes and pings across it. A node
// that was stopped loses the addresses, so they're set again every time.
func (l *e2eLab) assertLinkCarriesTraffic(t *testing.T) {
	t.Helper()

	l.mustExec(t, "host1", "ip", "addr", "replace", e2eHost1Address+"/30", "dev", "eth1")
	l.mustExec(t, "host2", "ip", "addr", "replace", e2eHost2Address+"/30", "dev", "eth1")
	l.mustExec(t, "host1", "ip", "link", "set", "eth1", "up")
	l.mustExec(t, "host2", "ip", "link", "set", "eth1", "up")

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, code, err := l.provider.Exec(
			t.Context(),
			l.name,
			"host1",
			[]string{"ping", "-c", "1", "-W", "1", e2eHost2Address},
		)
		require.NoError(c, err)
		assert.Equal(c, 0, code)
	}, 30*time.Second, time.Second, "host1 can't reach host2 over the link")
}

func (l *e2eLab) testDialNode(t *testing.T) {
	// The listener answers one connection with a greeting and prints what it receives
	listener := fmt.Sprintf(
		"nohup sh -c 'echo dial-greeting | nc -l -p %d > /tmp/received' > /dev/null 2>&1 &", e2eDialPort,
	)
	l.mustExec(t, "host2", "sh", "-c", listener)

	var greeting string
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		conn, err := l.provider.DialNode(ctx, l.name, "host2", e2eDialPort)
		require.NoError(c, err)

		_, err = io.WriteString(conn, "dial-request\n")
		require.NoError(c, err)

		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		line, err := bufio.NewReader(conn).ReadString('\n')
		_ = conn.Close()

		require.NoError(c, err)
		greeting = line
	}, 30*time.Second, time.Second)

	assert.Equal(t, "dial-greeting\n", greeting)
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		out, _, err := l.provider.Exec(t.Context(), l.name, "host2", []string{"cat", "/tmp/received"})
		require.NoError(c, err)
		assert.Equal(c, "dial-request\n", out)
	}, 10*time.Second, 200*time.Millisecond, "the node didn't receive what was sent")

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, err := l.provider.DialNode(t.Context(), l.name, "missing", e2eDialPort)
		assertNodeUnavailable(t, err)
	})
}

func (l *e2eLab) testExecInteractive(t *testing.T) {
	session, err := l.provider.ExecInteractive(t.Context(), l.name, "host1", []string{"sh"})
	require.NoError(t, err)

	output := createOutputReader(session)

	require.NoError(t, session.Resize(100, 40))

	// The marker is computed by the shell, so the echoed input doesn't match it
	_, err = io.WriteString(session, "echo e2e-$((6*7))\n")
	require.NoError(t, err)
	output.waitFor(t, "e2e-42")

	_, err = io.WriteString(session, "stty size\n")
	require.NoError(t, err)
	output.waitFor(t, "40 100")

	require.NoError(t, session.Resize(120, 50))
	_, err = io.WriteString(session, "stty size\n")
	require.NoError(t, err)
	output.waitFor(t, "50 120")

	t.Run("closing ends the session", func(t *testing.T) {
		require.NoError(t, session.Close())
		output.waitForEnd(t)
	})

	// The shell service can resize or close a session while another goroutine closes it
	t.Run("resizing or closing a closed session is harmless", func(t *testing.T) {
		assert.NotPanics(t, func() { _ = session.Resize(80, 24) })
		assert.NotPanics(t, func() { _ = session.Close() })
	})

	t.Run("exiting the shell ends the session", func(t *testing.T) {
		session, err := l.provider.ExecInteractive(t.Context(), l.name, "host1", []string{"sh"})
		require.NoError(t, err)
		defer session.Close()

		output := createOutputReader(session)
		_, err = io.WriteString(session, "exit\n")
		require.NoError(t, err)
		output.waitForEnd(t)
	})

	// Every provider treats a command that ran and exited on its own as started, only one that can't run fails
	t.Run("a command that exits at once ends its session", func(t *testing.T) {
		session, err := l.provider.ExecInteractive(
			t.Context(),
			l.name,
			"host1",
			[]string{"sh", "-c", "echo bye; exit 3"},
		)
		require.NoError(t, err)
		defer session.Close()

		output := createOutputReader(session)
		output.waitForEnd(t)
		output.waitFor(t, "bye")
	})

	t.Run("fails for a command that doesn't exist", func(t *testing.T) {
		session, err := l.provider.ExecInteractive(t.Context(), l.name, "host1", []string{"antimony-no-such-shell"})
		if session != nil {
			_ = session.Close()
		}
		assert.Error(t, err)
	})

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, err := l.provider.ExecInteractive(t.Context(), l.name, "missing", []string{"sh"})
		assertNodeUnavailable(t, err)
	})
}

func (l *e2eLab) testReadNodeStats(t *testing.T) {
	ctx := t.Context()

	first, err := l.provider.ReadNodeStats(ctx, l.name, "host1")
	require.NoError(t, err)
	assert.Positive(t, first.MemoryUsage)
	assert.Positive(t, first.MemoryLimit)
	assert.GreaterOrEqual(t, first.MemoryLimit, first.MemoryUsage)
	require.Contains(t, first.Interfaces, "eth1")

	l.mustExec(t, "host1", "ping", "-c", "5", "-i", "0.2", "-s", "1000", e2eHost2Address)

	var second *deployment.NodeStats
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		second, err = l.provider.ReadNodeStats(ctx, l.name, "host1")
		require.NoError(c, err)
		require.Contains(c, second.Interfaces, "eth1")
		assert.Greater(c, second.Interfaces["eth1"].TxBytes, first.Interfaces["eth1"].TxBytes+5000)
	}, 15*time.Second, 500*time.Millisecond, "the ping doesn't show up in the interface counters")

	assert.True(t, second.Timestamp.After(first.Timestamp))
	assert.GreaterOrEqual(t, second.CPUUsage, first.CPUUsage)
	assert.GreaterOrEqual(t, second.CPUUsagePercent, 0.0)

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, err := l.provider.ReadNodeStats(ctx, l.name, "missing")
		assert.Error(t, err)
	})
}

func (l *e2eLab) testOpenCapture(t *testing.T) {
	ctx := t.Context()

	t.Run("fails for an unknown interface", func(t *testing.T) {
		capture, err := l.provider.OpenCapture(ctx, l.name, "host1", "eth9")
		if capture != nil {
			capture.Close()
		}
		assert.Error(t, err)
	})

	t.Run("fails for an unknown node", func(t *testing.T) {
		_, err := l.provider.OpenCapture(ctx, l.name, "missing", "eth1")
		assertNodeUnavailable(t, err)
	})

	capture, err := l.provider.OpenCapture(ctx, l.name, "host1", "eth1")
	require.NoError(t, err)
	defer capture.Close()

	packets := make(chan []byte, 64)
	readEnded := make(chan error, 1)
	go func() {
		for {
			data, _, err := capture.ReadPacketData()
			if err != nil {
				readEnded <- err
				return
			}
			select {
			case packets <- data:
			default:
			}
		}
	}()

	pinger, cancelPing := context.WithCancel(ctx)
	defer cancelPing()
	go func() {
		for pinger.Err() == nil {
			_, _, _ = l.provider.Exec(pinger, l.name, "host2", []string{"ping", "-c", "1", "-W", "1", e2eHost1Address})
		}
	}()

	found := false
	deadline := time.After(30 * time.Second)
	for !found {
		select {
		case data := <-packets:
			found = isICMPBetween(data, e2eHost2Address, e2eHost1Address)
		case err := <-readEnded:
			t.Fatalf("the capture ended before it saw the ping: %v", err)
		case <-deadline:
			t.Fatal("the capture didn't see the ping from host2")
		}
	}
	cancelPing()

	t.Run("closing ends a waiting read", func(t *testing.T) {
		capture.Close()

		select {
		case <-readEnded:
		case <-time.After(5 * time.Second):
			t.Fatal("the read didn't end after the capture was closed")
		}
	})
}

func (l *e2eLab) testStreamContainerLogs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	logs := &logCollector{}
	require.NoError(t, l.provider.StreamContainerLogs(ctx, l.name, "host1", logs.log))

	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.True(c, slices.ContainsFunc(logs.all(), func(line string) bool {
			return strings.Contains(line, e2eLogMarker)
		}))
	}, 15*time.Second, 200*time.Millisecond, "the node's output didn't arrive")

	t.Run("fails for an unknown node", func(t *testing.T) {
		err := l.provider.StreamContainerLogs(ctx, l.name, "missing", logs.log)
		assertNodeUnavailable(t, err)
	})
}

func (l *e2eLab) testNodeLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	events := &nodeEvents{}
	listenerEnded := make(chan error, 1)
	go func() {
		listenerEnded <- l.provider.RegisterListener(ctx, events.add)
	}()

	// The listener has no ready signal, an event that arrives before it listens would be lost
	time.Sleep(2 * time.Second)

	t.Run("a stopped node", func(t *testing.T) {
		events.reset()
		require.NoError(t, l.provider.StopNode(ctx, l.name, "host2"))

		l.waitForNodeState(t, "host2", deployment.NodeStates.Stopped)
		events.waitFor(t, l.name+"/host2")

		_, _, err := l.provider.Exec(ctx, l.name, "host2", []string{"true"})
		require.ErrorIs(t, err, utils.ErrNodeNotRunning)

		_, err = l.provider.GetNetworkInterfaces(ctx, l.name, "host2")
		require.ErrorIs(t, err, utils.ErrNodeNotRunning)

		_, err = l.provider.ReadNodeStats(ctx, l.name, "host2")
		require.Error(t, err)

		// The other node isn't affected
		host1, err := l.provider.InspectNode(ctx, l.topologyFile, l.name, "host1", nil)
		require.NoError(t, err)
		assert.Equal(t, deployment.NodeStates.Running, host1.State)
	})

	t.Run("a started node", func(t *testing.T) {
		events.reset()
		require.NoError(t, l.provider.StartNode(ctx, l.name, "host2"))

		l.waitForNodeState(t, "host2", deployment.NodeStates.Running)
		events.waitFor(t, l.name+"/host2")
		l.waitForExec(t, "host2")

		// The node gets its links back
		l.assertLinkCarriesTraffic(t)
	})

	t.Run("a restarted node", func(t *testing.T) {
		// The start time of the node's init process tells its runs apart
		startTime := []string{"sh", "-c", "cut -d' ' -f22 /proc/1/stat"}
		before := l.mustExec(t, "host1", startTime...)

		events.reset()
		require.NoError(t, l.provider.RestartNode(ctx, l.name, "host1"))

		events.waitFor(t, l.name+"/host1")
		l.waitForNodeState(t, "host1", deployment.NodeStates.Running)
		l.waitForExec(t, "host1")

		assert.NotEqual(t, before, l.mustExec(t, "host1", startTime...), "the node wasn't restarted")

		// The node keeps its links
		l.assertLinkCarriesTraffic(t)
	})

	t.Run("an unknown node", func(t *testing.T) {
		assertNodeUnavailable(t, l.provider.StopNode(ctx, l.name, "missing"))
		assertNodeUnavailable(t, l.provider.StartNode(ctx, l.name, "missing"))
		assertNodeUnavailable(t, l.provider.RestartNode(ctx, l.name, "missing"))
	})

	cancel()
	select {
	case <-listenerEnded:
	case <-time.After(10 * time.Second):
		t.Error("the listener didn't stop when its context ended")
	}
}

// testTopologyEnv checks that the topology can't read the server's environment, the variable gets its default.
func (l *e2eLab) testTopologyEnv(t *testing.T) {
	assert.Equal(t, "unset", strings.TrimSpace(l.mustExec(t, "host1", "sh", "-c", "echo $E2E_SECRET")))
}

func (l *e2eLab) testRedeploy(t *testing.T) {
	// Redeploying starts over, a file left in a node is gone afterward
	l.mustExec(t, "host1", "touch", "/tmp/before-redeploy")
	subnet := l.mgmtSubnet(t, "host1")

	ctx, cancel := context.WithTimeout(t.Context(), l.deployTimeout)
	defer cancel()

	logs := &logCollector{}
	require.NoError(t, l.provider.Redeploy(ctx, l.topologyFile, l.name, logs.log))

	l.waitForNodeState(t, "host1", deployment.NodeStates.Running)
	l.waitForNodeState(t, "host2", deployment.NodeStates.Running)
	l.waitForExec(t, "host1")

	_, code, err := l.provider.Exec(t.Context(), l.name, "host1", []string{"test", "-e", "/tmp/before-redeploy"})
	require.NoError(t, err)
	assert.Equal(t, 1, code, "the node wasn't recreated")

	// The lab gets its management network back, clabernetes gives the pods new addresses anywhere
	if l.dockerClient() != nil {
		assert.Equal(t, subnet, l.mgmtSubnet(t, "host1"), "the lab must get its management subnet back")
	}
}

// testMissingNodeContainer removes a node's container behind the provider's back, the rest of the lab stays usable.
func (l *e2eLab) testMissingNodeContainer(t *testing.T) {
	provider, ok := l.provider.(*Provider)
	if !ok {
		t.Skip("only containerlab nodes can lose their container")
	}
	docker, ok := provider.runtime.(*dockerRuntime)
	if !ok {
		t.Skip("only containerlab nodes can lose their container, clabernetes recreates a missing pod")
	}

	ctx := t.Context()

	node, err := findNode(ctx, docker, l.name, "host2")
	require.NoError(t, err)
	require.NoError(t, l.dockerClient().ContainerRemove(ctx, node.ID, container.RemoveOptions{Force: true}))

	nodes, err := l.provider.InspectLab(ctx, l.topologyFile, l.name, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"host1"}, nodeNames(nodes))

	host1, err := l.provider.InspectNode(ctx, l.topologyFile, l.name, "host1", nil)
	require.NoError(t, err)
	assert.Equal(t, deployment.NodeStates.Running, host1.State)

	_, err = l.provider.InspectNode(ctx, l.topologyFile, l.name, "host2", nil)
	assert.ErrorIs(t, err, utils.ErrNodeNotFound)
}

func (l *e2eLab) testDestroy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	// Only a lab on Docker has a management network of its own
	require.Equal(t, l.dockerClient() != nil, l.mgmtNetworkExists(t))

	logs := &logCollector{}
	require.NoError(t, l.provider.Destroy(ctx, l.topologyFile, l.name, logs.log))

	assert.False(t, l.mgmtNetworkExists(t), "destroying the lab must remove its management network")

	_, err := l.provider.InspectLab(ctx, l.topologyFile, l.name, nil)
	require.ErrorIs(t, err, utils.ErrLabNotRunning)

	labs, err := l.provider.InspectLabs(ctx, nil)
	require.NoError(t, err)
	assert.NotContains(t, labs, l.name)

	_, _, err = l.provider.Exec(ctx, l.name, "host1", []string{"true"})
	assertNodeUnavailable(t, err)

	t.Run("destroying it again succeeds", func(t *testing.T) {
		assert.NoError(t, l.provider.Destroy(ctx, l.topologyFile, l.name, nil))
	})
}

func (l *e2eLab) testRelease(t *testing.T) {
	ctx := t.Context()

	// A network that destroying the lab couldn't remove, because another lab still used it, or that an earlier version
	// left behind
	if client := l.dockerClient(); client != nil {
		_, err := client.NetworkCreate(ctx, l.name, network.CreateOptions{})
		require.NoError(t, err)
	}

	require.NoError(t, l.provider.Release(ctx, l.name))
	assert.False(t, l.mgmtNetworkExists(t), "releasing the lab must remove its management network")

	t.Run("releasing it again succeeds", func(t *testing.T) {
		assert.NoError(t, l.provider.Release(ctx, l.name))
	})
}

/*
 * Helpers
 */

// dockerClient returns containerlab's Docker client, or nil if the lab isn't on Docker.
func (l *e2eLab) dockerClient() client.APIClient {
	provider, ok := l.provider.(*Provider)
	if !ok {
		return nil
	}
	if _, ok := provider.runtime.(*dockerRuntime); !ok {
		return nil
	}

	return provider.shared.Runtimes[clabdocker.RuntimeName].(*clabdocker.DockerRuntime).Client
}

// mgmtNetworkExists reports whether the lab's management network exists, which only labs on Docker have.
func (l *e2eLab) mgmtNetworkExists(t *testing.T) bool {
	t.Helper()

	docker := l.dockerClient()
	if docker == nil {
		return false
	}

	_, err := docker.NetworkInspect(t.Context(), l.name, network.InspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)

	return true
}

// mgmtSubnet returns the IPv4 subnet of the management network the node is in.
func (l *e2eLab) mgmtSubnet(t *testing.T, node string) netip.Prefix {
	t.Helper()

	container, err := l.provider.InspectNode(t.Context(), l.topologyFile, l.name, node, nil)
	require.NoError(t, err)
	addr, err := netip.ParseAddr(container.IPv4Address)
	require.NoError(t, err)

	return netip.PrefixFrom(addr, e2eMgmt.IPv4Prefix).Masked()
}

func (l *e2eLab) mustExec(t *testing.T, node string, cmd ...string) string {
	t.Helper()

	out, code, err := l.provider.Exec(t.Context(), l.name, node, cmd)
	require.NoError(t, err)
	require.Equalf(t, 0, code, "%v in %s failed: %s", cmd, node, out)

	return out
}

func (l *e2eLab) waitForNodeState(t *testing.T, node string, state deployment.NodeState) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		inspect, err := l.provider.InspectNode(t.Context(), l.topologyFile, l.name, node, nil)
		require.NoError(c, err)
		assert.Equal(c, state, inspect.State)
	}, l.deployTimeout, time.Second, "%s didn't reach state %d", node, state)
}

// waitForExec waits until a node runs commands, which can take a moment after it reports running.
func (l *e2eLab) waitForExec(t *testing.T, node string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, code, err := l.provider.Exec(t.Context(), l.name, node, []string{"true"})
		require.NoError(c, err)
		assert.Equal(c, 0, code)
	}, time.Minute, time.Second, "%s doesn't run commands", node)
}

// assertNodeUnavailable accepts either error a provider uses for a node it can't act on.
func assertNodeUnavailable(t *testing.T, err error) {
	t.Helper()

	require.Error(t, err)
	assert.True(t,
		errors.Is(err, utils.ErrNodeNotFound) || errors.Is(err, utils.ErrNodeNotRunning),
		"expected the node to be reported as not found or not running, got: %v", err,
	)
}

func nodeNames(containers []deployment.InspectContainer) []string {
	return lo.Map(containers, func(c deployment.InspectContainer, _ int) string { return c.Name })
}

func randomSuffix(t *testing.T) string {
	t.Helper()

	b := make([]byte, 4)
	_, err := rand.Read(b)
	require.NoError(t, err)

	return hex.EncodeToString(b)
}

func isICMPBetween(data []byte, source, destination string) bool {
	packet := gopacket.NewPacket(data, layers.LayerTypeEthernet, gopacket.NoCopy)

	ip, ok := packet.Layer(layers.LayerTypeIPv4).(*layers.IPv4)
	if !ok || packet.Layer(layers.LayerTypeICMPv4) == nil {
		return false
	}

	return ip.SrcIP.String() == source && ip.DstIP.String() == destination
}

// nodeEvents records the nodes a provider's listener reports as "<instance>/<node>".
type nodeEvents struct {
	mu    sync.Mutex
	names []string
}

func (e *nodeEvents) add(instanceName string, nodeName string) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.names = append(e.names, instanceName+"/"+nodeName)
}

func (e *nodeEvents) reset() {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.names = nil
}

func (e *nodeEvents) waitFor(t *testing.T, name string) {
	t.Helper()

	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		e.mu.Lock()
		defer e.mu.Unlock()

		assert.Contains(c, e.names, name)
	}, time.Minute, 200*time.Millisecond, "the listener didn't report %s", name)
}

// outputReader collects the output of an interactive session in the background.
type outputReader struct {
	mu     sync.Mutex
	output strings.Builder
	ended  chan struct{}
}

func createOutputReader(r io.Reader) *outputReader {
	o := &outputReader{ended: make(chan struct{})}

	go func() {
		defer close(o.ended)

		buffer := make([]byte, 4096)
		for {
			n, err := r.Read(buffer)

			o.mu.Lock()
			o.output.Write(buffer[:n])
			o.mu.Unlock()

			if err != nil {
				return
			}
		}
	}()

	return o
}

func (o *outputReader) waitFor(t *testing.T, text string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		o.mu.Lock()
		defer o.mu.Unlock()

		assert.Contains(c, o.output.String(), text)
	}, 15*time.Second, 100*time.Millisecond)
}

func (o *outputReader) waitForEnd(t *testing.T) {
	t.Helper()

	select {
	case <-o.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the session's output didn't end")
	}
}
