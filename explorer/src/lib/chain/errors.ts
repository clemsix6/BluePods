/** Why the network gave no answer, in the codes of the client library. */
export type ErrorCode =
  | 'unreachable'
  | 'entry_expired'
  | 'other_network'
  | 'other_version'
  | 'busy'
  | 'too_large'
  | 'changed'
  | 'refused'
  | 'no_quorum'
  | 'not_found'
  | 'internal';

export class ChainError extends Error {
  readonly code: ErrorCode;

  constructor(code: ErrorCode, message: string = code) {
    super(message);
    this.name = 'ChainError';
    this.code = code;
  }
}

/** The code of whatever was thrown. What does not come from the network is a fault of ours. */
export function codeOf(error: unknown): ErrorCode {
  return error instanceof ChainError ? error.code : 'internal';
}
