// A message signed by many keys, made by the browser, for the program to check.

const hex = (buffer) => Array.from(new Uint8Array(buffer), (byte) => byte.toString(16).padStart(2, "0")).join("");

// Signs one message with count new keys, and returns it with the keys and the signatures.
export async function sample(count) {
  const message = crypto.getRandomValues(new Uint8Array(32));

  const signers = await Promise.all(
    Array.from({ length: count }, async () => {
      const { privateKey, publicKey } = await crypto.subtle.generateKey({ name: "Ed25519" }, false, ["sign", "verify"]);

      return {
        key: hex(await crypto.subtle.exportKey("raw", publicKey)),
        signature: hex(await crypto.subtle.sign({ name: "Ed25519" }, privateKey, message)),
      };
    }),
  );

  return { message: hex(message), signers };
}
