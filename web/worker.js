// The worker: it loads the program and passes it the calls of the page. A call comes in as
// {id, method, args} and leaves as {id, value} or {id, error: {code, message, detail}}.
// Once the program has ended, every call is answered with an error: none waits for ever.

import "./wasm_exec.js";

const go = new globalThis.Go();
const pending = new Set();
let ended = null; // why the program answers no more

const loaded = load();

async function load() {
  const program = fetch(new URL("./bluepods.wasm", import.meta.url));
  const { instance } = await WebAssembly.instantiateStreaming(program, go.importObject);

  // The promise of run settles when the program ends.
  go.run(instance).then(
    () => end("the program ended"),
    (error) => end(String(error)),
  );
}

self.onmessage = async ({ data: { id, method, args } }) => {
  pending.add(id);

  try {
    await loaded;
    answer(id, { value: await run(method, args) });
  } catch (error) {
    answer(id, { error: described(error) });
  }
};

// An error of the worker reaches the site through its calls, not as an uncaught error of the
// page. A program that ends often leaves one behind: a timer that finds it gone.
self.onerror = (message) => {
  end(String(message));

  return true;
};
self.onunhandledrejection = (event) => {
  event.preventDefault();
  end(String(event.reason));
};

// Returns the promise of the program for one call. A program that ends while it takes the
// call returns nothing usable, and one that has thrown is no longer sound.
function run(method, args) {
  if (!go.exited) {
    let result;
    try {
      result = globalThis.bluepods(method, args);
    } catch (error) {
      end(String(error));
      throw error;
    }

    if (!go.exited) return result;
  }

  end("the program ended");
  throw new Error(ended);
}

function end(reason) {
  ended ??= reason;

  for (const id of pending) answer(id, { error: internal(ended) });
}

function answer(id, reply) {
  if (pending.delete(id)) self.postMessage({ id, ...reply });
}

function described(error) {
  if (typeof error?.code === "string") {
    return { code: error.code, message: error.message, detail: error.detail ?? null };
  }

  return internal(ended ?? String(error));
}

function internal(message) {
  return { code: "internal", message, detail: null };
}
