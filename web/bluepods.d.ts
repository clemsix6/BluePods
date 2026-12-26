/** What every call of the library rejects with. */
export class BluePodsError extends Error {
  readonly code: string;
  readonly detail: unknown;
}

/** A key kept by the browser, which signs and cannot be read back. */
export interface Key {
  readonly name: string;
  /** 64 hexadecimal characters. */
  readonly publicKey: string;
  /** Returns the 64 bytes of the signature of message, which stands for the transaction tx. */
  sign(tx: Uint8Array, message: Uint8Array): Promise<Uint8Array>;
}

/** The keys of the site. No function erases one. */
export const keys: {
  /** Returns the key kept under name, or null. */
  open(name: string): Promise<Key | null>;
  /** Makes a key. Its secret, 64 hexadecimal characters, is given this once: show it. */
  create(name: string): Promise<{ key: Key; secret: string }>;
  /** Takes a secret back, under name. */
  import(name: string, secret: string): Promise<Key>;
  /** Returns the names of the keys kept. */
  list(): Promise<string[]>;
};
