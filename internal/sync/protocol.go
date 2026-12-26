package sync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"BluePods/internal/logger"
	"BluePods/internal/network"
)

const (
	// requestTimeout is the timeout for snapshot requests, the ones asked again
	// included.
	requestTimeout = 60 * time.Second

	// snapshotRetryInterval is the wait before asking again a peer that has no
	// snapshot yet.
	snapshotRetryInterval = time.Second
)

// Requester can send requests and receive responses.
type Requester interface {
	Request(ctx context.Context, data []byte) ([]byte, error)
}

// RequestSnapshot requests a snapshot from a remote peer, waiting for its first one if
// need be. Returns the decompressed snapshot data.
func RequestSnapshot(peer Requester) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	resp, err := awaitSnapshot(ctx, peer)
	if err != nil {
		return nil, fmt.Errorf("send request:\n%w", err)
	}

	if len(resp) < 2 || resp[0] != network.MsgTagGetSnapshotResp {
		return nil, fmt.Errorf("not a snapshot response")
	}

	logger.Debug("received snapshot", "compressed_size", len(resp)-1)

	data, err := DecompressSnapshot(resp[1:])
	if err != nil {
		return nil, fmt.Errorf("decompress snapshot:\n%w", err)
	}

	return data, nil
}

// awaitSnapshot asks a peer for its snapshot until it gets an answer. A node cuts none
// before its first decided round, and ends the stream without a word when asked: that
// alone is asked again, within the context's bound. Any other failure is final.
func awaitSnapshot(ctx context.Context, peer Requester) ([]byte, error) {
	for {
		resp, err := peer.Request(ctx, []byte{network.MsgTagGetSnapshot})
		if !errors.Is(err, io.EOF) {
			return resp, err
		}

		logger.Debug("peer has no snapshot yet")

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("the peer has no snapshot:\n%w", err)
		case <-time.After(snapshotRetryInterval):
		}
	}
}

// HandleSnapshotRequest returns the response carrying the manager's latest snapshot.
// Format: [1B tag] [compressed snapshot].
func HandleSnapshotRequest(manager *SnapshotManager) ([]byte, error) {
	compressed, round := manager.Latest()
	if compressed == nil {
		return nil, fmt.Errorf("no snapshot available")
	}

	logger.Debug("sending snapshot", "round", round, "size", len(compressed))

	return append([]byte{network.MsgTagGetSnapshotResp}, compressed...), nil
}
