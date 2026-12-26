import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname, join, normalize } from 'node:path';

// Serves the site as whoever puts it online has to: each file as it is, a fixed address from the page written for
// it, and any other address from the fallback page. The preview of Vite renders those on a server, which nobody
// will have.

const site = join(import.meta.dirname, '..', 'dist');
const port = Number(process.env.PORT ?? 4179);

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
};

/** The first of the files that exists, with its name. */
async function firstOf(names: string[]): Promise<{ name: string; content: Buffer }> {
  for (const name of names) {
    const content = await readFile(join(site, name)).catch(() => null);
    if (content !== null) return { name, content };
  }

  throw new Error(`none of these files: ${names.join(', ')}`);
}

/** The files that can answer an address, best first. */
function candidates(address: string): string[] {
  const path = normalize(decodeURIComponent(new URL(address, 'http://localhost').pathname));
  if (path === '/') return ['index.html'];

  return [path, `${path}.html`, '200.html'];
}

const server = createServer(async (request, response) => {
  try {
    const { name, content } = await firstOf(candidates(request.url ?? '/'));
    response.writeHead(200, { 'content-type': types[extname(name)] ?? 'application/octet-stream' });
    response.end(content);
  } catch (error) {
    response.writeHead(500, { 'content-type': 'text/plain' });
    response.end(String(error));
  }
});

server.listen(port, () => console.log(`http://localhost:${port}`));
