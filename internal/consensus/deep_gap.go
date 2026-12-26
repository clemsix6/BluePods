package consensus

const (
	// deepGapRangeThreshold is the round gap between the commit cursor and the highest
	// buffered round beyond which the wait-stall recovery fetches a whole range of
	// vertices rather than the single missing frontier layer. A gap this deep means a
	// block of rounds between the cursor and the buffered frontier never arrived, and
	// forward gossip never re-pushes an old vertex, so the layer-by-layer frontier walk
	// would close them one round per stalled tick.
	deepGapRangeThreshold = 10

	// MaxRangeVertices caps how many vertices a range response carries. The node that
	// asks sizes its span with it and the node that answers stops at it, so a request
	// never names rounds the response cannot reach.
	MaxRangeVertices = 256
)

// requestDeepGapRange asks peers for a span of rounds when a distant frontier is buffered
// far above the commit cursor. A node that far behind receives the frontier by gossip and
// buffers it, but nothing promotes it until the rounds beneath are filled, and those never
// arrive by gossip.
//
// The span starts at the first round this node lacks, never at the cursor: a response holds
// the lowest rounds first, and the undecided rounds the node already holds would fill it on
// their own in a large committee, so it would receive the same vertices forever. It holds
// what one response can carry, so a buffered vertex triggers the request without sizing it.
//
// It is a no-op when no fetcher is wired, when the gap is shallow, or when nothing below the
// buffered frontier is lacking. The fetcher deduplicates a span already in flight, so it
// retries safely each stalled tick. Runs under commitMu.
func (d *DAG) requestDeepGapRange(cursor uint64) {
	if d.vertexFetcher == nil {
		return
	}

	highest := d.highestPendingRound()
	if highest <= cursor || highest-cursor <= deepGapRangeThreshold {
		return
	}

	from := d.quorumFrontier(cursor)
	if from > highest {
		return
	}

	d.vertexFetcher.FetchRange(from, from+d.roundsPerRange(from)-1)
}

// roundsPerRange returns how many whole rounds one range response can carry from the given
// round, one at least, with a vertex from every member of its committee in each.
func (d *DAG) roundsPerRange(round uint64) uint64 {
	set, ok := d.HoldersForEpoch(d.commitEpochForRound(round))
	if !ok {
		set = d.validators
	}

	return uint64(max(1, MaxRangeVertices/max(1, set.Len())))
}
