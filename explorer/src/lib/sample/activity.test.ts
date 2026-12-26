import { expect, test } from 'vitest';
import type { Outcome, Tx, TxDetail } from '../chain/types.ts';
import { describe as inWords } from '../words/transaction.ts';
import { CHILDREN, coins, objects } from './catalog.ts';
import { idOf } from './identity.ts';
import { SampleNetwork } from './network.ts';
import { countBefore, placeOf, refusalOf, refusedBefore, transactionAt } from './pattern.ts';

const now = Date.parse('2026-12-26T12:00:00Z');

/** The last transactions, a second after the newest one so that every answer has come. */
async function latest(count: number): Promise<Tx[]> {
  let time = now;
  const network = new SampleNetwork({ now: () => time });
  const page = await network.transactions({});
  const items = [...page.value.items];
  time += 1_000;

  let before = String(page.value.next);
  const settled: Tx[] = [];
  while (settled.length < count) {
    const { value } = await network.transactions({ before });
    settled.push(...value.items);
    before = String(value.next);
  }

  expect(items.length).toBe(100);
  return settled.slice(0, count);
}

test('a transaction and its place in its group find each other', () => {
  for (let transaction = 0; transaction < 1_000; transaction++) {
    const { group, number } = placeOf(transaction);
    expect(transactionAt(group, number)).toBe(transaction);
    expect(countBefore(group, transaction)).toBe(number);
  }
});

test('refused transactions are counted without reading them', () => {
  let refused = 0;
  for (let transaction = 0; transaction < 2_000; transaction++) {
    expect(refusedBefore(transaction)).toBe(refused);
    if (refusalOf(transaction) !== null) refused++;
  }
  expect(refused).toBe(40);
});

test('versions count what was not refused', () => {
  for (const ring of [objects, coins]) {
    const versions = new Map<number, number>();

    for (let number = 0; number < 25_000; number++) {
      const refused = refusalOf(transactionAt(ring.group, number)) !== null;
      const member = ring.memberAt(number);
      const version = (versions.get(member) ?? 1) + (refused ? 0 : 1);
      versions.set(member, version);
      if (ring.versionAfter(number) !== version) throw new Error(`wrong version at ${number}`);
    }
  }
});

test('the mix of a hundred transactions', async () => {
  const families: Record<string, number> = {};
  for (const tx of await latest(1_000)) {
    const { family } = inWords(tx);
    families[family] = (families[family] ?? 0) + 1;
  }

  expect(families).toEqual({ changed: 460, coins: 270, created: 140, names: 80, stake: 50 });
});

/** The outcomes each family can have. */
const allowed: Record<string, string[]> = {
  coins: ['succeeded', 'conflict', 'fee'],
  changed: ['succeeded', 'failed', 'conflict', 'owner', 'silent', 'disagree'],
  created: ['succeeded', 'fee'],
  names: ['succeeded', 'operation'],
  stake: ['succeeded', 'stake'],
};

const nameOf = (outcome: Outcome) => ('reason' in outcome ? outcome.reason : outcome.kind);

test('an outcome always fits what the transaction does, and each of them appears', async () => {
  const seen = new Map<string, Set<string>>();

  for (const tx of await latest(1_000)) {
    const { family } = inWords(tx);
    expect(allowed[family]).toContain(nameOf(tx.outcome));
    seen.set(family, (seen.get(family) ?? new Set()).add(nameOf(tx.outcome)));
  }

  for (const [family, outcomes] of Object.entries(allowed)) {
    expect([...seen.get(family)!].toSorted()).toEqual(outcomes.toSorted());
  }
});

test('the nodes asked about a transaction answer later', async () => {
  let time = now;
  const network = new SampleNetwork({ now: () => time });
  const asked = async () => {
    const { value } = await network.transactions({});
    return value.items.find((tx) => nameOf(tx.outcome) === 'asking');
  };

  while ((await asked()) === undefined) time += 100;
  const { hash } = (await asked())!;
  const detail = async () => (await network.transaction(hash)).value as Extract<TxDetail, { state: 'decided' }>;

  expect(await detail()).toMatchObject({ changed: [], created: [], attested: [] });
  time += 800;
  expect(nameOf((await detail()).outcome)).not.toBe('asking');
});

/** Every detail that a list gives, for the last transactions. */
async function details(count: number) {
  const network = new SampleNetwork({ now: () => now + 1_000 });
  const txs = await latest(count);

  return Promise.all(
    txs.map(async (tx) => (await network.transaction(tx.hash)).value as Extract<TxDetail, { state: 'decided' }>),
  );
}

test('what a transaction changed follows its outcome', async () => {
  for (const { outcome, changed, created, object } of await details(1_000)) {
    if (outcome.kind === 'refused' || outcome.kind === 'unknown') {
      expect([changed, created]).toEqual([[], []]);
      continue;
    }

    expect(changed.map((change) => change.object)).toEqual(object === null ? [] : [object]);
    for (const { before, after } of changed) expect(after).toBe(before + 1n);
    if (outcome.kind === 'failed') expect(created).toEqual([]);
  }
});

test('the first object holds a few others', async () => {
  const network = new SampleNetwork({ now: () => now });
  const parent = idOf('object', 0);
  const { value: children } = await network.children(parent);

  expect(children).toHaveLength(CHILDREN.length);
  for (const child of children) expect((await network.object(child)).value).toMatchObject({ parent, owner: null });
});
