import { expect, test } from 'vitest';
import { buildNodes, missedBetween, misses } from './nodes.ts';
import { Rounds } from './rounds.ts';
import { BIRTH, Timeline } from './timeline.ts';

const builtAt = BIRTH + 3 * 24 * 60 * 60_000;
const nodes = buildNodes(1, builtAt);
const timeline = new Timeline(1);
const rounds = new Rounds(1, timeline, nodes, 0);
const first = timeline.roundAt(builtAt);
const last = first + 2_000;

test('a round is final with one above it, for ever', () => {
  for (let round = first; round < last; round++) {
    const at = rounds.finalAt(round);
    const before = rounds.view(round, at - 1);
    const after = rounds.view(round, at);

    expect([before.finalWith, before.applied, before.refused, before.decidedAt]).toEqual([null, null, null, null]);
    expect(after.finalWith).toBeGreaterThan(BigInt(round));
    expect(after.applied).not.toBeNull();
    expect(rounds.view(round, at + 60_000).finalWith).toBe(after.finalWith);
    expect(rounds.finalAt(round + 1)).toBeGreaterThanOrEqual(at);
  }
});

test('the signers of a round only grow', () => {
  for (let round = first; round < last; round += 7) {
    const start = timeline.startOf(round);
    let known: string[] = [];

    for (const time of [start, start + 30, start + 60, start + 200, start + 10_000]) {
      const { vertices, signedShare } = rounds.view(round, time);
      const signers = vertices.map((vertex) => vertex.producer);

      expect(signers.slice(0, known.length)).toEqual(known);
      expect(new Set(signers).size).toBe(signers.length);
      expect(signedShare).toBe(vertices.at(-1)?.signedShare ?? 0);
      expect(signedShare).toBeLessThanOrEqual(1);
      known = signers;
    }
  }
});

test('some rounds get a vertex after they are final, and keep their number of transactions', () => {
  const late = [];

  for (let round = first; round < last; round++) {
    const final = rounds.view(round, rounds.finalAt(round));
    const later = rounds.view(round, rounds.finalAt(round) + 2_000);
    if (later.vertices.length > final.vertices.length) late.push(round);
    expect([later.applied, later.refused]).toEqual([final.applied, final.refused]);
  }

  expect(late.length).toBeGreaterThan(2);
  expect(late.length).toBeLessThan(30);
});

test('the vertices that arrive one stretch after the other are those of the rounds', () => {
  const start = timeline.startOf(first);
  const end = start + 60_000;
  const seen: string[] = [];

  for (let time = start; time < end; time += 100) {
    for (const vertex of rounds.arrivedBetween(time, time + 100)) seen.push(`${vertex.round} ${vertex.producer}`);
  }

  const expected: string[] = [];
  for (let round = first - 50; round <= timeline.roundAt(end); round++) {
    for (const vertex of rounds.view(round, end).vertices) {
      if (vertex.receivedAt!.getTime() > start) expected.push(`${vertex.round} ${vertex.producer}`);
    }
  }

  expect(seen.toSorted()).toEqual(expected.toSorted());
});

test('a healthy node never misses two rounds in a row, and misses are counted without reading them', () => {
  for (const node of nodes) {
    let missed = 0;
    for (let round = first; round < first + 2_345; round++) {
      if (!misses(node, round)) continue;
      missed++;
      expect(misses(node, round + 1)).toBe(false);
    }
    expect(missedBetween(node, first, first + 2_344)).toBe(missed);
  }
});

test('every address belongs to the ranges kept for documentation', () => {
  expect(nodes).toHaveLength(54);
  for (const node of nodes) {
    expect(node.address).toMatch(/^(192\.0\.2|198\.51\.100|203\.0\.113)\.\d{1,3}:\d+$/);
    expect(Number(node.address.split(/[.:]/)[3])).toBeLessThan(255);
  }
});
