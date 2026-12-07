package capture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/google/gopacket"
	clabcapture "github.com/srl-labs/containerlab/capture"

	"github.com/antimony-team/antimony/server/src/deployment"
)

// captureFunc writes a capture to w as pcapng until ctx ends.
type captureFunc func(ctx context.Context, w io.Writer) error

// pcapngCapture reads the packets of a capture that containerlab writes as pcapng.
type pcapngCapture struct {
	cancel context.CancelFunc
	reader *clabcapture.Reader
	pipe   *io.PipeReader

	// done is closed once the capture ended, err is why it ended
	done   chan struct{}
	err    error
	closed atomic.Bool
}

// Open starts a capture, which writes pcapng, and waits until it captures. A capture that fails before, e.g. for an unknown
// interface, returns its error.
func Open(ctx context.Context, capture captureFunc) (deployment.CaptureSource, error) {
	ctx, cancel := context.WithCancel(ctx)
	pipeReader, pipeWriter := io.Pipe()

	c := &pcapngCapture{
		cancel: cancel,
		reader: clabcapture.NewReader(pipeReader),
		pipe:   pipeReader,
		done:   make(chan struct{}),
	}

	go func() {
		defer close(c.done)

		c.err = capture(ctx, pipeWriter)
		_ = pipeWriter.CloseWithError(c.err)
	}()

	// The capture describes its interface before the first packet, once it captures
	event, err := c.reader.Next()
	if err != nil || event.Interface == nil {
		c.Close()

		if c.err != nil {
			return nil, c.err
		}
		if err == nil {
			err = errors.New("the capture did not describe its interface")
		}

		return nil, fmt.Errorf("open capture: %w", err)
	}

	return c, nil
}

func (c *pcapngCapture) ReadPacketData() ([]byte, gopacket.CaptureInfo, error) {
	for {
		event, err := c.reader.Next()
		if err != nil {
			// A closed capture ends like a capture that ran out of packets
			if c.closed.Load() {
				err = io.EOF
			}

			return nil, gopacket.CaptureInfo{}, err
		}

		if packet := event.Packet; packet != nil {
			return packet.Data, gopacket.CaptureInfo{
				Timestamp:      time.Unix(0, packet.Timestamp),
				CaptureLength:  len(packet.Data),
				Length:         int(packet.OriginalLength),
				InterfaceIndex: int(packet.InterfaceID),
			}, nil
		}
	}
}

// Close ends the capture, a waiting read returns.
func (c *pcapngCapture) Close() {
	c.closed.Store(true)
	c.cancel()
	_ = c.pipe.Close()
	<-c.done
}
