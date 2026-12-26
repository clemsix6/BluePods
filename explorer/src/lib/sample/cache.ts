/** Keeps the last results of a computation. What is dropped is only computed again. */
export function remember<T>(limit: number, compute: (key: number) => T): (key: number) => T {
  const known = new Map<number, T>();

  return (key) => {
    const found = known.get(key);
    if (found !== undefined) return found;

    const result = compute(key);
    known.set(key, result);
    if (known.size > limit) known.delete(known.keys().next().value as number);

    return result;
  };
}
