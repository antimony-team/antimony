package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	clablabruntime "github.com/srl-labs/containerlab/labruntime"

	"github.com/antimony-team/antimony/server/src/deployment"
)

// interactiveStartTimeout bounds how long opening an interactive session waits for the command to print its first
// output. A shell prints its prompt right away, a command that prints nothing is handed out after this.
const interactiveStartTimeout = time.Second

type (
	// startedReader reads an interactive session's output. Its first read starts right away, to tell whether the command
	// started before the session is handed out, and its result is delivered to the first Read.
	startedReader struct {
		reader io.Reader

		// started is closed once the first read returned, first and firstErr hold its result
		started  chan struct{}
		first    []byte
		firstErr error
		consumed bool
	}

	// attachSession is an interactive command in a node, attached with containerlab.
	attachSession struct {
		io.Reader

		stdin   *io.PipeWriter
		resize  chan clablabruntime.TerminalSize
		cancel  context.CancelFunc
		closing sync.Once
	}
)

func createStartedReader(reader io.Reader) *startedReader {
	output := &startedReader{reader: reader, started: make(chan struct{})}
	go output.readFirst()

	return output
}

// waitForStart waits until the command printed something, its output ended, timeout passed or ctx ended. It returns
// the error the output ended with before anything was printed, unless that was a clean EOF. It must not run
// concurrently with Read.
func (r *startedReader) waitForStart(ctx context.Context, timeout time.Duration) error {
	select {
	case <-r.started:
		if len(r.first) > 0 || r.firstErr == nil || errors.Is(r.firstErr, io.EOF) {
			return nil
		}
		return r.firstErr
	case <-time.After(timeout):
		// The command started without printing anything, or it is still starting
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// readFirst does the first read of the output and stores its result for the first Read.
func (r *startedReader) readFirst() {
	buffer := make([]byte, 4096)
	n, err := r.reader.Read(buffer)

	r.first = buffer[:n]
	r.firstErr = err
	close(r.started)
}

func (r *startedReader) Read(p []byte) (int, error) {
	if !r.consumed {
		<-r.started

		if len(r.first) > 0 {
			n := copy(p, r.first)
			r.first = r.first[n:]
			return n, nil
		}

		r.consumed = true
		if r.firstErr != nil {
			return 0, r.firstErr
		}
	}

	return r.reader.Read(p)
}

// Start runs an interactive command with attach, which blocks until the command ends, and returns the
// session once the command started.
func Start(
	ctx context.Context,
	cmd []string,
	attach func(ctx context.Context, streams clablabruntime.AttachStreams) error,
) (deployment.ShellExecSession, error) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	sessionCtx, cancel := context.WithCancel(ctx)

	output := createStartedReader(stdoutR)
	session := &attachSession{
		Reader: output,
		stdin:  stdinW,
		resize: make(chan clablabruntime.TerminalSize, 1),
		cancel: cancel,
	}

	go func() {
		err := attach(sessionCtx, clablabruntime.AttachStreams{Stdin: stdinR, Stdout: stdoutW, Resize: session.resize})

		// The command exited on its own, that's a clean end of the output
		if _, ok := errors.AsType[*clablabruntime.CommandExitError](err); ok {
			err = nil
		}

		_ = stdoutW.CloseWithError(err)
	}()

	// The attach's error, such as a missing executable, ends the output before anything was printed
	if err := output.waitForStart(ctx, interactiveStartTimeout); err != nil {
		_ = session.Close()

		// An open that was cancelled didn't fail to start, the caller gets the context's error
		if ctx.Err() != nil {
			return nil, err
		}

		return nil, fmt.Errorf("command %v failed to start: %w", cmd, err)
	}

	return session, nil
}

func (s *attachSession) Write(data []byte) (int, error) {
	return s.stdin.Write(data)
}

// Resize keeps only the latest size that the attach hasn't taken yet.
func (s *attachSession) Resize(cols uint, rows uint) error {
	size := clablabruntime.TerminalSize{Width: uint16(cols), Height: uint16(rows)} //nolint:gosec // terminal sizes

	select {
	case <-s.resize:
	default:
	}

	select {
	case s.resize <- size:
	default:
	}

	return nil
}

func (s *attachSession) Close() error {
	s.closing.Do(func() {
		s.cancel()
		_ = s.stdin.Close()
	})

	return nil
}
