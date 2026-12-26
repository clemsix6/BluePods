package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
	"BluePods/internal/network"
)

// A founder that lost its disk looks exactly like one that starts for the first time. Were
// it to start from the network file again, it would sign its first rounds twice. The other
// founders know the difference: they hold what it signed.

// questionLimits bounds the question a founder asks the others before its first start.
type questionLimits struct {
	request time.Duration // request bounds one page asked to one founder
	pause   time.Duration // pause is the wait between two tries of the same page
	tries   int           // tries is how many times a page is asked before giving up on it
	total   time.Duration // total bounds the whole question
}

// foundingLimits are the limits a node starts with. The total leaves a founder that starts
// late the time to read a long history, and ends the reading of a peer that would go on
// for ever.
var foundingLimits = questionLimits{
	request: vertexFetchTimeout,
	pause:   500 * time.Millisecond,
	tries:   3,
	total:   10 * time.Minute,
}

// answerHoldingNothing has the node answer the question of the other founders while it
// asks its own: it holds no vertex. It refuses any other request, and handles no gossip.
func (n *Node) answerHoldingNothing() {
	n.network.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) {
		if _, err := network.DecodeGetVertexRange(data); err != nil {
			return nil, errors.New("this node has not started yet")
		}

		return network.EncodeGetVertexRangeResp(&network.GetVertexRangeResponse{}), nil
	})
}

// askOtherFounders asks every other founder of the network file, all at once, for the
// vertices it holds. It returns an error as soon as one shows that this node may have
// signed before, or gives no answer to conclude from.
func (n *Node) askOtherFounders(limits questionLimits) error {
	ctx, cancel := context.WithTimeout(context.Background(), limits.total)
	defer cancel()

	founders := n.cfg.Network.Founders
	refusals := make(chan error, len(founders))

	var asked sync.WaitGroup
	for _, f := range founders {
		if f.Key == genesis.Hex32(n.myPubkey()) {
			continue
		}

		asked.Go(func() {
			if err := n.askFounder(ctx, f, limits); err != nil {
				refusals <- fmt.Errorf("founder %x at %s %w\nif this node has run before, pass --bootstrap-addr to sync from a node of the network", f.Key, f.Address, err)
				cancel()
			}
		})
	}

	asked.Wait()
	close(refusals)

	// The first one is the reason. The others may only be readings it interrupted.
	return <-refusals
}

// askFounder connects to a founder and reads what it holds. One that cannot be reached is
// no obstacle, or the first founder up would never start.
func (n *Node) askFounder(ctx context.Context, f genesis.Founder, limits questionLimits) error {
	peer, err := n.network.Connect(f.Address)
	if err == nil && !bytes.Equal(peer.PublicKey(), f.Key[:]) {
		return fmt.Errorf("is not there: key %x answers at that address", peer.PublicKey())
	}

	// A founder this node cannot dial may have dialed it.
	if err != nil && n.network.GetPeer(f.Key[:]) == nil {
		logger.Warn("founder not reached, starting without its answer", "founder", fmt.Sprintf("%x", f.Key), "addr", f.Address, "error", err)
		return nil
	}

	return n.readFounder(ctx, f, limits)
}

// readFounder reads the vertices a founder holds from round 0 to its last, page by page. A
// page can stop in the middle of a round, so the next one starts at the last round read.
func (n *Node) readFounder(ctx context.Context, f genesis.Founder, limits questionLimits) error {
	for from := uint64(0); ; {
		page, err := n.askPage(ctx, f, from, limits)
		if err != nil {
			return fmt.Errorf("was reached and gave no usable answer:\n%w", err)
		}

		last, err := n.checkPage(page, from)
		if err != nil {
			return err
		}

		// A short page is the end. Asking on until nothing comes would never finish with
		// a network that decides rounds faster than its answers travel.
		if len(page) < vertexRangeChunk {
			return nil
		}

		if last <= from {
			return fmt.Errorf("cannot be read past round %d: a whole page brings nothing after it", from)
		}

		from = last
	}
}

// checkPage looks in one page, asked from the given round, for a reason not to start. It
// returns the last round the page reaches. A vertex whose signature does not verify
// proves nothing, and is ignored.
func (n *Node) checkPage(page [][]byte, from uint64) (last uint64, err error) {
	first := uint64(math.MaxUint64)
	held := false

	for _, data := range page {
		author, round, ok := consensus.VertexAuthor(data)
		if !ok {
			continue
		}

		if author == n.myPubkey() {
			return 0, fmt.Errorf("holds a vertex signed by this node's key at round %d", round)
		}

		held, first, last = true, min(first, round), max(last, round)
	}

	if held && from == 0 && first > 0 {
		return 0, fmt.Errorf("holds vertices from round %d on, and cannot show whether this node signed any before", first)
	}

	return last, nil
}

// askPage asks a founder for one page, again after a failure as long as tries are left.
func (n *Node) askPage(ctx context.Context, f genesis.Founder, from uint64, limits questionLimits) ([][]byte, error) {
	for try := 1; ; try++ {
		page, err := n.requestPage(ctx, f, from, limits.request)
		if err == nil || try >= limits.tries {
			return page, err
		}

		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(limits.pause):
		}
	}
}

// requestPage asks a founder once for the vertices it holds from a round on. Unlike the
// fetcher of missing vertices, it tells an answer that holds nothing from no answer.
func (n *Node) requestPage(ctx context.Context, f genesis.Founder, from uint64, timeout time.Duration) ([][]byte, error) {
	peer := n.network.GetPeer(f.Key[:])
	if peer == nil {
		return nil, errors.New("connection lost")
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	data, err := peer.Request(ctx, network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: from, To: math.MaxUint64}))
	if err != nil {
		return nil, fmt.Errorf("request vertices from round %d:\n%w", from, err)
	}

	resp, err := network.DecodeWholeVertexRangeResp(data, vertexRangeChunk)
	if err != nil {
		return nil, fmt.Errorf("read vertices from round %d:\n%w", from, err)
	}

	return resp.Vertices, nil
}
