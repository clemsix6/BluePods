package harness

// clusterOpts holds a Cluster's configuration, defaulted by resolveOptions and
// customized by Option values.
type clusterOpts struct {
	epochLength  uint64 // epochLength is rounds per epoch, written in the network file
	maxChurn     int    // maxChurn is the max validator changes per epoch, written in the network file (0 = unlimited)
	lateFounders int    // lateFounders is how many founders the network file names beyond the nodes started
}

// Option configures a Cluster at construction.
type Option func(*clusterOpts)

// resolveOptions applies opts over the defaults.
func resolveOptions(opts []Option) clusterOpts {
	o := clusterOpts{epochLength: defaultEpochLength}
	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// WithEpochLength sets the rounds per epoch, within what the network file allows.
func WithEpochLength(n uint64) Option {
	return func(o *clusterOpts) { o.epochLength = n }
}

// WithMaxChurn sets the max validator changes per epoch.
func WithMaxChurn(n int) Option {
	return func(o *clusterOpts) { o.maxChurn = n }
}

// WithLateFounders names n more founders in the network file than nodes are started.
// They take the indices after the cluster's size, hold the same stake as the others, and
// wait for StartFounder. The nodes that do start must hold a quorum without them.
func WithLateFounders(n int) Option {
	return func(o *clusterOpts) { o.lateFounders = n }
}
