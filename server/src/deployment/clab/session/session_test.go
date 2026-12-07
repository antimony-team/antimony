package session

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	clablabruntime "github.com/srl-labs/containerlab/labruntime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
 * Interactive sessions
 */

func TestAttachSession_ConnectsTheCommandToTheSession(t *testing.T) {
	sizes := make(chan clablabruntime.TerminalSize, 1)
	attach := func(_ context.Context, streams clablabruntime.AttachStreams) error {
		_, _ = io.WriteString(streams.Stdout, "prompt$ ")
		sizes <- <-streams.Resize

		input := make([]byte, 5)
		_, _ = io.ReadFull(streams.Stdin, input)
		_, _ = streams.Stdout.Write(input)

		// The shell exited on its own
		return &clablabruntime.CommandExitError{Code: 0}
	}

	start := time.Now()
	session, err := Start(context.Background(), []string{"bash"}, attach)
	require.NoError(t, err)
	defer session.Close()

	assert.Less(t, time.Since(start), interactiveStartTimeout, "a shell that printed is handed out without waiting")

	require.NoError(t, session.Resize(120, 40))
	assert.Equal(t, clablabruntime.TerminalSize{Width: 120, Height: 40}, <-sizes)

	_, err = session.Write([]byte("exit\n"))
	require.NoError(t, err)

	output, err := io.ReadAll(session)
	require.NoError(t, err, "a shell that exited ends the output cleanly")
	assert.Equal(t, "prompt$ exit\n", string(output))
}

func TestAttachSession_FailsForACommandThatDoesNotStart(t *testing.T) {
	// Containerlab reports a command that can't start without printing anything
	attach := func(context.Context, clablabruntime.AttachStreams) error {
		return errors.New(`exec: "missing-shell": executable file not found in $PATH`)
	}

	_, err := Start(context.Background(), []string{"missing-shell"}, attach)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to start")
	assert.Contains(t, err.Error(), "executable file not found", "the error carries containerlab's reason")
}

func TestAttachSession_ACommandThatRanAndFailedStarted(t *testing.T) {
	attach := func(_ context.Context, streams clablabruntime.AttachStreams) error {
		_, _ = io.WriteString(streams.Stdout, "bye\r\n")
		return &clablabruntime.CommandExitError{Code: 3}
	}

	session, err := Start(context.Background(), []string{"sh", "-c", "echo bye; exit 3"}, attach)
	require.NoError(t, err, "only a command that can't be run failed to start")
	defer session.Close()

	output, err := io.ReadAll(session)
	require.NoError(t, err)
	assert.Equal(t, "bye\r\n", string(output))
}

func TestAttachSession_HandsOutACommandThatPrintsNothingAfterTheTimeout(t *testing.T) {
	late := make(chan struct{})
	attach := func(ctx context.Context, streams clablabruntime.AttachStreams) error {
		<-late
		_, _ = io.WriteString(streams.Stdout, "late")
		<-ctx.Done()
		return ctx.Err()
	}

	start := time.Now()
	session, err := Start(context.Background(), []string{"silent"}, attach)
	require.NoError(t, err)
	defer session.Close()

	assert.GreaterOrEqual(t, time.Since(start), interactiveStartTimeout)

	close(late)
	buffer := make([]byte, 4)
	_, err = io.ReadFull(session, buffer)
	require.NoError(t, err)
	assert.Equal(t, "late", string(buffer), "output that arrives later is still read")
}

func TestAttachSession_ACommandThatExitsCleanlyAtOnceEndsTheSession(t *testing.T) {
	attach := func(context.Context, clablabruntime.AttachStreams) error { return nil }

	session, err := Start(context.Background(), []string{"true"}, attach)
	require.NoError(t, err, "a command that ran and exited did start")
	defer session.Close()

	output, err := io.ReadAll(session)
	require.NoError(t, err)
	assert.Empty(t, output)
}

func TestAttachSession_ResizeKeepsOnlyTheLatestSizeAndCloseCanBeRepeated(t *testing.T) {
	_, stdin := io.Pipe()
	session := &attachSession{
		stdin:  stdin,
		resize: make(chan clablabruntime.TerminalSize, 1),
		cancel: func() {},
	}

	require.NoError(t, session.Resize(80, 24))
	require.NoError(t, session.Resize(100, 30))
	assert.Equal(t, clablabruntime.TerminalSize{Width: 100, Height: 30}, <-session.resize)

	require.NoError(t, session.Close())
	require.NoError(t, session.Close())
	require.NoError(t, session.Resize(80, 24), "resizing a closed session is harmless")
}
