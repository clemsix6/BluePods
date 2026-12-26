// Calls to the program that runs in the worker. The worker starts with the first call.

/** What every call of the library rejects with. */
export class BluePodsError extends Error {
  constructor({ code, message, detail = null }) {
    super(message);
    this.name = "BluePodsError";
    this.code = code;
    this.detail = detail;
  }
}

const pending = new Map();
let worker = null;
let lost = null; // why no call can be answered any more
let lastId = 0;

/** Runs one method of the program and returns its value. */
export function call(method, args) {
  return new Promise((resolve, reject) => {
    if (lost) {
      reject(new BluePodsError(lost));
      return;
    }

    const id = ++lastId;
    pending.set(id, { resolve, reject });

    try {
      worker ??= start();
      worker.postMessage({ id, method, args });
    } catch (error) {
      pending.delete(id);
      reject(new BluePodsError({ code: "internal", message: String(error) }));
    }
  });
}

function start() {
  const started = new Worker(new URL("./worker.js", import.meta.url), { type: "module" });

  started.onmessage = ({ data }) => settle(data);
  started.onmessageerror = () => abandon("an answer of the worker cannot be read");
  started.onerror = (event) => {
    event.preventDefault();
    abandon(event.message || "the worker failed");
  };

  return started;
}

function settle({ id, value, error }) {
  const waiting = pending.get(id);
  if (!waiting) return;

  pending.delete(id);

  if (error) waiting.reject(new BluePodsError(error));
  else waiting.resolve(value);
}

// The worker itself is lost: nothing it holds will be answered.
function abandon(message) {
  lost = { code: "internal", message };
  worker?.terminate();

  for (const { reject } of pending.values()) reject(new BluePodsError(lost));
  pending.clear();
}
