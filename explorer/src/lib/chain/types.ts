// What a page knows of the network. The sample answers through these types, and so will the client library.
//
// Two clocks live here and are never subtracted from each other: the network time, agreed by all nodes, and the
// clock of the node that answers, which only dates what that node received. Each date says which one it follows.

/** What the answer rests on: signatures of the network, signatures of the holders, or the word of one node. */
export type Trust = 'proved' | 'signed' | 'told';

export interface Answer<T> {
  value: T;
  trust: Trust;
  /** The last decided round when the node answered. */
  round: bigint;
  /** The last value that was proved, when it is older than `value`. */
  proved?: { value: T; round: bigint };
}

/** Where a list goes on. Opaque: it is only ever given back. */
export type Position = string;

export interface Page<T> {
  items: T[];
  /** Given back as `before` to go on, `null` at the end of what the node remembers. */
  next: Position | bigint | null;
}

/** One stretch of the recent past. All stretches last as long, except the last one, still under way. */
export interface CurvePoint {
  /** Network time at which the stretch starts. */
  at: Date;
  /** Rounds decided during the stretch. */
  rounds: number;
  /** Transactions that the rules let through, which never says that their programs succeeded. */
  applied: number;
  refused: number;
  /** Median, in milliseconds. */
  timeToFinal: number | null;
}

export interface Status {
  /** The round being signed. */
  signing: bigint;
  /** The last decided round. */
  decided: bigint;
  /** The first round the node remembers. */
  since: bigint;
  /** Network time of `decided`. */
  decidedAt: Date | null;
  epoch: bigint;
  /** In rounds. */
  epochLength: bigint;
  systemPod: string;
  /** `null` until the node has seen enough to tell, never zero for that. */
  roundsPerSecond: number | null;
  /** `null` until the node has seen enough to tell, never zero for that. */
  transactionsPerSecond: number | null;
  /** Median, in milliseconds. `null` while the node catches up. */
  timeToFinal: number | null;
  liveObjects: bigint;
  /** In units, as every amount. */
  supply: bigint;
  /** Validators that have registered. */
  registered: number;
  /** Validators that sign. */
  committee: number;
  /** Oldest first. */
  curve: CurvePoint[];
}

export interface Validator {
  key: string;
  address: string;
  ownStake: bigint;
  delegatedStake: bigint;
  /** What its signature weighs. */
  weight: bigint;
  /** Excluded for a fault. */
  jailed: boolean;
  inCommittee: boolean;
  /** `null` when it signed none of the rounds the node remembers. */
  lastSigned: bigint | null;
  /** Rounds it signed, out of `decided`, among those the node remembers. */
  signed: number;
  decided: number;
}

/** The part of a round made by one validator. */
export interface Vertex {
  round: bigint;
  producer: string;
  /** Copies included: several vertices can carry the same transaction. */
  transactions: number;
  /** Clock of the node that answers, `null` when it does not know. */
  receivedAt: Date | null;
  /** Share of the stake that has signed the round once this vertex is counted, from 0 to 1. */
  signedShare: number;
  hash?: string;
}

export interface Round {
  number: bigint;
  /** In the order they arrived. */
  vertices: Vertex[];
  /** From 0 to 1. */
  signedShare: number;
  /** Its own anchor was skipped: another one made it final. */
  skipped: boolean;
  /** The round whose anchor made it final, `null` until then. */
  finalWith: bigint | null;
  /** Network time. */
  decidedAt: Date | null;
  /** In milliseconds, measured by the node. */
  timeToFinal: number | null;
  /**
   * Transactions that the rules let through, which never says that their programs succeeded. `null` until the
   * round is final. A late vertex can still add a few.
   */
  applied: number | null;
  /** `null` until the round is final. A late vertex can still add a few. */
  refused: number | null;
}

export type OperationKind =
  | 'reparent'
  | 'delete'
  | 'domain_register'
  | 'domain_renew'
  | 'domain_update'
  | 'domain_transfer'
  | 'domain_delete';

export interface Operation {
  kind: OperationKind;
  /** The object it modifies. */
  object: string | null;
  /** The key or the object it gives something to, or points to. */
  target: { kind: 'key' | 'object'; id: string } | null;
  name: string | null;
  days: number | null;
}

/** A transaction calls a program or declares operations, never both: it is a rule of the protocol. */
export type Action =
  | {
      kind: 'call';
      /** The program called is the one of the network itself. */
      system: boolean;
      /** Chosen by whoever wrote the program: never to be trusted, nor shown whole. */
      function: string;
      /** The first 64 bytes, in hexadecimal. */
      args: string;
    }
  | { kind: 'operations'; first: Operation; count: number };

export type Refusal = 'conflict' | 'fee' | 'owner' | 'operation' | 'registration' | 'stake';

export type Outcome =
  | { kind: 'succeeded' }
  | { kind: 'failed' }
  | { kind: 'refused'; reason: Refusal }
  | { kind: 'unknown'; reason: 'asking' | 'silent' | 'disagree' | 'forgotten' };

/** A decided transaction. */
export interface Tx {
  hash: string;
  round: bigint;
  /** The round whose anchor made it final. */
  finalWith: bigint;
  /** Network time. */
  at: Date;
  sender: string;
  payer: string;
  action: Action;
  /** The first object it modifies. */
  object: string | null;
  fee: bigint;
  outcome: Outcome;
}

export type TxDetail =
  | {
      state: 'pending';
      hash: string;
      /** A copy was refused, which says nothing about the genuine one. */
      copyRefused: boolean;
    }
  /** Decided, and too old for the node to remember the details. */
  | { state: 'forgotten'; hash: string; outcome: Outcome }
  | (Tx & {
      state: 'decided';
      producer: string;
      /** The program called, `null` when it declares operations. */
      pod: string | null;
      /**
       * Every object it modifies, when it succeeded and when it failed: the network counts one more version before
       * the program runs. This list and the two below are empty when it was refused, or its outcome is not known.
       */
      changed: { object: string; before: bigint; /** `null` once deleted. */ after: bigint | null }[];
      /** Empty unless it succeeded. No copies means that every node keeps it. */
      created: { object: string; copies: number }[];
      attested: { object: string; copies: number; holders: string[] }[];
    });

export interface ObjectView {
  id: string;
  kind: 'object' | 'coin' | 'delegation';
  version: bigint;
  /** The key that owns it, `null` when it has a parent instead. */
  owner: string | null;
  parent: string | null;
  /** Zero when every node keeps it. */
  copies: number;
  /** The nodes that must keep it, which does not say that they do. */
  holders: string[];
  /** In bytes. */
  size: number;
  deposit: bigint;
  /** `null` for anything but a coin. */
  balance: bigint | null;
  /** Network time. */
  createdAt: Date | null;
  /** Network time. */
  updatedAt: Date | null;
}

export interface NameView {
  name: string;
  /** `null` when the name leads nowhere. It never says that the name is over: only `endsAt` does. */
  object: string | null;
  owner: string;
  /**
   * Network time. Once it has passed the name is over, and still taken: its owner alone can renew it for a
   * while, and the first epoch after that frees it.
   */
  endsAt: Date | null;
}

/** What an identifier is. It can be several things at once. */
export interface Kinds {
  object: boolean;
  transaction: boolean;
  vertex: boolean;
  validator: boolean;
  /** A key that owns objects. */
  owner: boolean;
}

export type News =
  /** Replaces everything known. It can come back at any time. */
  | {
      kind: 'snapshot';
      round: bigint;
      status: Status;
      validators: Validator[];
      rounds: Round[];
      transactions: Tx[];
    }
  /** Adds to what is known. */
  | {
      kind: 'update';
      round: bigint;
      vertices: Vertex[];
      /** Those that became final, or changed since. */
      rounds: Round[];
      transactions: Tx[];
      /** Transactions decided meanwhile that `transactions` leaves out. */
      omitted: number;
      /** Outcomes learned for transactions announced before. */
      outcomes: { hash: string; outcome: Outcome }[];
      /** Seen for the first time. */
      validators: Validator[];
    };

/** The network, as a page knows it. Every method rejects with a `ChainError`. */
export interface Chain {
  status(): Promise<Answer<Status>>;
  validators(): Promise<Answer<Validator[]>>;
  /** Newest first. */
  rounds(before?: bigint): Promise<Answer<Page<Round>>>;
  round(number: bigint): Promise<Answer<Round | null>>;
  /** Newest first. */
  transactions(of: { round?: bigint; before?: Position }): Promise<Answer<Page<Tx>>>;
  transaction(hash: string): Promise<Answer<TxDetail | null>>;
  outcomes(hashes: string[]): Promise<Answer<(Outcome | null)[]>>;
  object(id: string): Promise<Answer<ObjectView | null>>;
  children(id: string): Promise<Answer<string[]>>;
  /** `null` when anyone can take the name. */
  resolve(name: string): Promise<Answer<NameView | null>>;
  identify(id: string): Promise<Answer<Kinds>>;
  /** A snapshot first, then what happens. */
  live(): AsyncIterable<News>;
}
