package consensus

// Outcome is what became of a decided transaction, as far as this node knows.
type Outcome uint8

const (
	OutcomeUnknown   Outcome = iota // OutcomeUnknown means this node neither executed the transaction nor learned what it gave
	OutcomeRefused                  // OutcomeRefused means it was refused before execution
	OutcomeSucceeded                // OutcomeSucceeded means it was executed and applied
	OutcomeFailed                   // OutcomeFailed means its pod failed: its changes are discarded and its fee is kept
)

// Scope says which nodes know the outcome of a transaction by themselves.
type Scope uint8

const (
	ScopeAll     Scope = iota // ScopeAll means every node knows the outcome
	ScopeHolders              // ScopeHolders means only the holders of the objects it modifies execute it
)

// String returns the label of the scope.
func (s Scope) String() string {
	if s == ScopeHolders {
		return "holders"
	}

	return "all"
}

// StoredVertex describes a vertex this node stored.
type StoredVertex struct {
	Hash     Hash   // Hash identifies the vertex
	Producer Hash   // Producer is the key of the validator that signed it
	Round    uint64 // Round is the round it belongs to
	Txs      uint32 // Txs is the number of transactions it carries, copies included
	Weight   uint64 // Weight is its producer's capped voting weight among the holders of the round's epoch, 0 when unknown
	Total    uint64 // Total is the sum of the capped weights of those holders, 0 when unknown
	At       int64  // At is when this node stored it, in Unix milliseconds of its own clock, 0 when unknown
}

// DecidedTx is a transaction the network will never apply again, with what this node knows of it.
type DecidedTx struct {
	Hash           Hash       // Hash identifies the transaction
	Vertex         Hash       // Vertex is the vertex it was decided from
	VertexRound    uint64     // VertexRound is the round of that vertex, never above the round that decides
	Index          uint32     // Index is its position in that vertex
	Sender         Hash       // Sender is the key that signed it
	Payer          Hash       // Payer is the key that pays its fee
	System         bool       // System is true when it calls the system pod: any other pod may name a function "split"
	Function       string     // Function is the name of the function it calls
	Operations     []byte     // Operations holds the kinds of its declared operations
	Object         Hash       // Object is the first object it modifies
	Fee            uint64     // Fee is what left the payer's coin, the deposit of created objects included
	Args           []byte     // Args is a bounded extract: the start of a call's arguments, or the detail of the first declared operation
	Created        uint16     // Created is the number of objects really created, 0 unless it succeeded
	Scope          Scope      // Scope says who knows its outcome
	Outcome        Outcome    // Outcome is what became of it
	Reason         FailReason // Reason explains a refusal or a failure
	AskObject      Hash       // AskObject is the modified object with the most holders, for ScopeHolders only
	AskReplication uint16     // AskReplication is the replication of AskObject, 0 when there is no such object
}

// RefusedCopy is a copy found bad before the network remembered its hash.
// It says nothing about another transaction that carries the same hash.
type RefusedCopy struct {
	Hash   Hash       // Hash is the hash the copy carried
	Reason FailReason // Reason is why it was refused
}

// PublishedState is the shared state after a decided round, for readers.
type PublishedState struct {
	Round         uint64 // Round is the last decided round
	OldestRound   uint64 // OldestRound is the oldest round whose vertices this node still has
	Epoch         uint64 // Epoch is the epoch in progress
	Objects       uint64 // Objects is the number of live objects
	Supply        uint64 // Supply is the total supply
	Clock         int64  // Clock is the time of the round, in Unix milliseconds of network time
	Registered    uint32 // Registered is the number of registered validators
	Committee     uint32 // Committee is the number of validators in the committee
	StrictStart   uint64 // StrictStart is the round the strict regime starts at
	StrictLatched bool   // StrictLatched is true once that round is settled
}

// DecidedRound is everything one decided round changed. Rounds are sent in order, without a
// gap. Once sent, it is never written again.
type DecidedRound struct {
	Round     uint64         // Round is the round decided
	Committed bool           // Committed is false when its anchor was skipped
	Anchor    Hash           // Anchor is the vertex committed
	Producer  Hash           // Producer is the validator that signed the anchor
	Clock     int64          // Clock is the clock its anchor signed, in Unix milliseconds, 0 when skipped
	At        int64          // At is when this node decided it, in Unix milliseconds of its own clock
	Epoch     uint64         // Epoch is the epoch the round belongs to
	Holders   *ValidatorSet  // Holders is the validator set frozen for Epoch
	Vertices  []StoredVertex // Vertices are the vertices the anchor applied
	Txs       []DecidedTx    // Txs are the transactions decided, each hash once and never one decided before
	Refused   []RefusedCopy  // Refused are the copies refused without a decision
	Repeated  []Hash         // Repeated are the hashes of copies of transactions decided before
	State     PublishedState // State is the shared state once the round is applied
}
