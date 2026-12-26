// What every test page does: report each check to the test, then say it is done.

const browser = new URLSearchParams(location.search).get("b");

export async function report(check, error = "", note = "") {
  await fetch("/report", { method: "POST", body: JSON.stringify({ browser, check, error, note }) });
}

/** Runs one check, which passes unless it throws. What it returns is noted. */
export async function check(name, body) {
  try {
    await report(name, "", (await body()) ?? "");
  } catch (error) {
    await report(name, describe(error));
  }
}

export async function done() {
  await report("done");
}

export function assert(condition, message) {
  if (!condition) throw new Error(message);
}

/** Expects a promise to be rejected with a BluePodsError of this code, and returns it. */
export async function rejected(promise, code) {
  try {
    await promise;
  } catch (error) {
    assert(error.name === "BluePodsError", `rejected with ${describe(error)}, not a BluePodsError`);
    assert(error.code === code, `code ${error.code} (${error.message}), want ${code}`);
    return error;
  }

  throw new Error(`resolved, want the code ${code}`);
}

function describe(error) {
  return `${error?.name ?? "error"}: ${error?.message ?? error}`;
}

addEventListener("error", (event) => report("page", String(event.message)));
addEventListener("unhandledrejection", (event) => report("page", describe(event.reason)));
