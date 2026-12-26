// The arguments of a call, read from the hexadecimal a node gives. Numbers are little-endian, as Borsh writes them.
// A read past the end gives `null`: a node only gives the first bytes, and a stranger may have written them.

/** An unsigned number of `size` bytes. */
export function numberAt(args: string, offset: number, size: number): bigint | null {
  const bytes = bytesAt(args, offset, size);
  if (bytes === null) return null;

  const pairs = bytes.match(/../g) ?? [];

  return BigInt(`0x${pairs.reverse().join('')}`);
}

/** A key or an identifier. */
export function identifierAt(args: string, offset: number): string | null {
  return bytesAt(args, offset, 32);
}

function bytesAt(args: string, offset: number, size: number): string | null {
  const bytes = args.slice(2 * offset, 2 * (offset + size));

  return bytes.length === 2 * size && /^[0-9a-f]+$/i.test(bytes) ? bytes : null;
}
