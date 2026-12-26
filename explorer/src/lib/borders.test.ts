import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from 'vitest';

const library = import.meta.dirname;

/** Everything a source file imports: `from '…'`, `import '…'` and `import('…')`. */
function imports(source: string): string[] {
  return [...source.matchAll(/(?:\bfrom|\bimport)\s*\(?\s*['"]([^'"]+)['"]/g)].map((match) => match[1]);
}

test('imports are found in each of their forms', () => {
  const source = `import a from 'one'; import "two"; await import('three'); export * from 'four';`;
  expect(imports(source)).toEqual(['one', 'two', 'three', 'four']);
});

test('the library ignores the site around it', () => {
  const files = readdirSync(library, { recursive: true, encoding: 'utf8' }).filter((name) =>
    /\.(ts|svelte)$/.test(name),
  );

  const crossings = files.flatMap((name) =>
    imports(readFileSync(join(library, name), 'utf8'))
      .filter((target) => target.includes('$app/') || target.includes('routes/'))
      .map((target) => `${name} imports ${target}`),
  );

  expect(files.length).toBeGreaterThan(0);
  expect(crossings).toEqual([]);
});
