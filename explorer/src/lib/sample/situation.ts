const SITUATIONS = ['unreachable', 'cut', 'empty', 'idle', 'busy', 'late', 'new'] as const;

/** Something out of the ordinary that the sample can show, so that every case can be opened and tested. */
export type Situation = (typeof SITUATIONS)[number];

/** The situation an address asks for, as `?sample=busy`. */
export function situationOf(address: URL): Situation | undefined {
  const asked = address.searchParams.get('sample');

  return SITUATIONS.find((situation) => situation === asked);
}
