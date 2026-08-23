// Node vector test for src/searchpow/worker.js — the exact code embedded in
// the challenge page and executed inside the browser Web Worker. Run via the
// Go test TestWorkerJsVectors (skips when node is unavailable) or directly:
//   node worker_test.js
"use strict";
const assert = require("assert");
const { selfTest, hexDigest, leadingZeroBits, solve, MAX_NONCE } = require("./worker.js");

// Vectors shared with the Go side (protocol_test.go) and the worker self-test.
const VECTORS = [
  { salt: "test", nonce: "123", hex: "76734be06e3eaa967fa82746bac47e9621f291a5a18222d32016b7febacd4548", bits: 1 },
  { salt: "test", nonce: "4e", hex: "002d29c68e11a945d45c39cc2824b4450230a9e682ae53767a542a288cc3b18e", bits: 10 }
];

assert.ok(selfTest(), "in-code self-test must pass");

for (const v of VECTORS) {
  assert.strictEqual(hexDigest(v.salt, v.nonce), v.hex, `digest for ${v.salt}:${v.nonce}`);
  assert.strictEqual(leadingZeroBits(v.salt, v.nonce), v.bits, `leading bits for ${v.salt}:${v.nonce}`);
}

// Nonce output format: lowercase hex, matching Go checkNonce expectations.
assert.strictEqual(MAX_NONCE, 9007199254740991, "counter must cap at MAX_SAFE_INTEGER");
const nonce = solve("test", 8, 0, null);
assert.match(nonce, /^[0-9a-f]+$/, "nonce must be lowercase hex");
assert.ok(leadingZeroBits("test", nonce) >= 8, "solved nonce must meet the difficulty");
assert.ok(nonce.length <= 16, "nonce must fit the server's 16 hex char limit");

console.log("worker_test.js: all vectors passed");
