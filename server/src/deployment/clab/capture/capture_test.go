package capture

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	clabcapture "github.com/srl-labs/containerlab/capture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writePcapng writes a capture of one interface with the given packets, like containerlab does.
func writePcapng(w io.Writer, packets ...[]byte) error {
	writer := clabcapture.NewWriter(w)
	if err := writer.WriteHeader([]string{"eth1"}, 65535); err != nil {
		return err
	}

	for i, data := range packets {
		err := writer.WritePacket(0, &clabcapture.Packet{
			Timestamp:      time.Date(2026, 1, 1, 12, 0, i, 0, time.UTC).UnixNano(),
			OriginalLength: uint32(len(data)),
			Data:           data,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func TestPcapngCapture_ReadsThePacketsOfTheCapture(t *testing.T) {
	source, err := Open(context.Background(), func(_ context.Context, w io.Writer) error {
		return writePcapng(w, []byte{1, 2, 3}, []byte{4, 5})
	})
	require.NoError(t, err)
	defer source.Close()

	data, info, err := source.ReadPacketData()
	require.NoError(t, err)
	assert.Equal(t, []byte{1, 2, 3}, data)
	assert.Equal(t, 3, info.CaptureLength)
	assert.Equal(t, 3, info.Length)
	assert.True(t, info.Timestamp.Equal(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)))

	data, _, err = source.ReadPacketData()
	require.NoError(t, err)
	assert.Equal(t, []byte{4, 5}, data)

	// The capture ended
	_, _, err = source.ReadPacketData()
	assert.Error(t, err)
}

func TestPcapngCapture_ReportsACaptureThatFailsToStart(t *testing.T) {
	failure := errors.New(`interface "eth9" of node "srl1" is not a capturable link interface`)

	_, err := Open(context.Background(), func(context.Context, io.Writer) error {
		return failure
	})

	assert.ErrorIs(t, err, failure)
}

func TestPcapngCapture_CloseEndsAWaitingRead(t *testing.T) {
	source, err := Open(context.Background(), func(ctx context.Context, w io.Writer) error {
		if err := writePcapng(w); err != nil {
			return err
		}

		// A quiet interface, the capture runs until it is closed
		<-ctx.Done()
		return nil
	})
	require.NoError(t, err)

	readErr := make(chan error, 1)
	go func() {
		_, _, err := source.ReadPacketData()
		readErr <- err
	}()

	time.Sleep(50 * time.Millisecond)
	source.Close()

	select {
	case err := <-readErr:
		require.ErrorIs(t, err, io.EOF)
	case <-time.After(5 * time.Second):
		t.Fatal("the read didn't end after the capture was closed")
	}
}
