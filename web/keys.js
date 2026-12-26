// The keys of a site's users. A key is made in the page and kept in the storage of the
// browser in a form nothing can read back: the page can only ask it for signatures. No
// function erases a key.

import { BluePodsError } from "./call.js";

const DATABASE = "bluepods";
const STORE = "keys";

// What precedes the 32 bytes of an Ed25519 seed in its PKCS#8 form (RFC 8410).
const PKCS8_PREFIX = [0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20];

export const keys = {
  /** Returns the key kept under name, or null. */
  async open(name) {
    const record = await read(name);

    return record ? keyOf(record) : null;
  },

  /** Makes a key, and returns it with its secret, which is given this once. */
  async create(name) {
    const seed = crypto.getRandomValues(new Uint8Array(32));
    const record = await recordOf(name, seed);

    if (!(await add(record))) throw taken(name);
    askToKeep();

    return { key: keyOf(record), secret: hex(seed) };
  },

  /** Takes a secret back, under name. */
  async import(name, secret) {
    const record = await recordOf(name, seedOf(secret));

    if (!(await add(record))) {
      const held = await read(name);
      if (held?.publicKey !== record.publicKey) throw taken(name);
    }
    askToKeep();

    return keyOf(record);
  },

  /** Returns the names of the keys kept. */
  async list() {
    return await inStore("readonly", (store) => store.getAllKeys());
  },
};

function keyOf({ name, publicKey, key }) {
  return Object.freeze({
    name,
    publicKey,
    // tx is what a signer that shows its user what it signs would read.
    async sign(tx, message) {
      return new Uint8Array(await crypto.subtle.sign("Ed25519", key, message));
    },
  });
}

// Derives the public key through a copy that can be read, then keeps only one that cannot.
async function recordOf(name, seed) {
  const pkcs8 = Uint8Array.of(...PKCS8_PREFIX, ...seed);
  const readable = await crypto.subtle.importKey("pkcs8", pkcs8, "Ed25519", true, ["sign"]);
  const { x } = await crypto.subtle.exportKey("jwk", readable);
  const key = await crypto.subtle.importKey("pkcs8", pkcs8, "Ed25519", false, ["sign"]);

  return { name, publicKey: hex(fromBase64Url(x)), key };
}

// Stores a record under a free name, and checks that the storage gives back a key that
// signs: no secret is handed out for a key that would be lost. Returns false when the name
// is taken.
async function add(record) {
  try {
    await inStore("readwrite", (store) => store.add(record));
  } catch (error) {
    if (error.detail === "ConstraintError") return false;
    throw error;
  }

  try {
    await prove(record.name, record.publicKey);
  } catch (error) {
    await inStore("readwrite", (store) => store.delete(record.name));
    throw error;
  }

  return true;
}

async function prove(name, publicKey) {
  const probe = new TextEncoder().encode("bluepods key check");
  const held = await read(name);

  if (held?.publicKey !== publicKey) throw storageFailure("the key read back is not the one stored");

  const signature = await crypto.subtle.sign("Ed25519", held.key, probe);
  const verifier = await crypto.subtle.importKey("raw", fromHex(publicKey), "Ed25519", false, ["verify"]);

  if (!(await crypto.subtle.verify("Ed25519", verifier, signature, probe))) {
    throw storageFailure("the key read back does not sign");
  }
}

async function read(name) {
  return await inStore("readonly", (store) => store.get(name));
}

// Makes one request of the store, and returns its result once its transaction is committed.
async function inStore(mode, request) {
  try {
    const database = await openDatabase();

    try {
      return await new Promise((resolve, reject) => {
        const transaction = database.transaction(STORE, mode, { durability: "strict" });
        const made = request(transaction.objectStore(STORE));

        transaction.oncomplete = () => resolve(made.result);
        transaction.onabort = () => reject(transaction.error ?? made.error);
      });
    } finally {
      database.close();
    }
  } catch (error) {
    throw storageFailure(`the storage of the browser failed: ${error?.message ?? error}`, error?.name);
  }
}

function openDatabase() {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DATABASE, 1);

    request.onupgradeneeded = () => request.result.createObjectStore(STORE, { keyPath: "name" });
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

// The browser may ask its user, and the question stays open until they answer: nothing
// waits for it, and a refusal changes nothing.
function askToKeep() {
  navigator.storage?.persist?.().catch(() => {});
}

function seedOf(secret) {
  if (typeof secret !== "string" || !/^[0-9a-fA-F]{64}$/.test(secret)) {
    throw new BluePodsError({ code: "bad_secret", message: "a secret is 64 hexadecimal characters" });
  }

  return fromHex(secret);
}

function taken(name) {
  return new BluePodsError({ code: "exists", message: `a key named ${JSON.stringify(name)} is already there` });
}

function storageFailure(message, detail = null) {
  return new BluePodsError({ code: "storage", message, detail });
}

function hex(bytes) {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

function fromHex(text) {
  return Uint8Array.from(text.match(/../g), (pair) => parseInt(pair, 16));
}

function fromBase64Url(text) {
  return Uint8Array.from(atob(text.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0));
}
