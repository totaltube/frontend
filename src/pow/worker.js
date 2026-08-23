// Pure-JS SHA-256 proof-of-work worker for the search PoW challenge.
//
// The challenge asks for a nonce (lowercase hex) such that
// SHA-256(salt + ":" + nonceHex) has at least `difficulty` leading zero bits —
// exactly what the Go server's checkNonce verifies with crypto/sha256. The
// salt is 32 hex chars fixed by the server, so the hashed message is always
// 34..49 bytes: a single 64-byte SHA-256 block. This file implements the
// single-block compression directly (no Web Crypto, no async per-nonce
// overhead) and runs inside a Web Worker, so the main thread never blocks.
//
// The nonce counter is a Number and stops at Number.MAX_SAFE_INTEGER: the
  // expected work at the maximum configurable difficulty (24 bits) is ~16M
  // hashes, far below the safe integer range, so precision loss is unreachable.
  // The server accepts nonces up to 16 hex chars (uint64).
//
// This file doubles as a Node module (module.exports) so the exact code the
// browser runs can be vector-tested by src/searchpow/worker_test.js.
(function (root) {
  "use strict";

  // SHA-256 round constants (FIPS 180-4).
  var K = new Uint32Array([
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2
  ]);

  // Initial hash state (FIPS 180-4).
  var H0 = 0x6a09e667, H1 = 0xbb67ae85, H2 = 0x3c6ef372, H3 = 0xa54ff53a,
      H4 = 0x510e527f, H5 = 0x9b05688c, H6 = 0x1f83d9ab, H7 = 0x5be0cd19;

  // Reused scratch buffers: zero allocations inside the mining loop.
  var W = new Uint32Array(64);
  var block = new Uint8Array(64);
  var wordsOut = new Uint32Array(8);

  function rotr(x, n) {
    return (x >>> n) | (x << (32 - n));
  }

  // Computes SHA-256(salt + ":" + nonceHex) for a single-block message
  // (<= 55 bytes; the server salt is 32 chars, so this always holds) and
  // stores the eight digest words big-endian into wordsOut. Returns wordsOut.
  function sha256Words(salt, nonceHex) {
    var mlen = salt.length + 1 + nonceHex.length;
    if (mlen > 55) {
      throw new Error("message too long for single-block hash");
    }
    var i;
    for (i = 0; i < salt.length; i++) {
      block[i] = salt.charCodeAt(i);
    }
    block[salt.length] = 58; // ':'
    for (i = 0; i < nonceHex.length; i++) {
      block[salt.length + 1 + i] = nonceHex.charCodeAt(i);
    }
    // SHA-256 padding: 0x80, zeros, then the 64-bit big-endian bit length.
    block[mlen] = 0x80;
    for (i = mlen + 1; i < 56; i++) {
      block[i] = 0;
    }
    var bitlen = mlen * 8;
    for (i = 56; i < 60; i++) {
      block[i] = 0; // high 32 bits of the length (mlen < 2^29)
    }
    block[60] = (bitlen >>> 24) & 0xff;
    block[61] = (bitlen >>> 16) & 0xff;
    block[62] = (bitlen >>> 8) & 0xff;
    block[63] = bitlen & 0xff;

    // Message schedule.
    for (i = 0; i < 16; i++) {
      W[i] = (block[4 * i] << 24) | (block[4 * i + 1] << 16) | (block[4 * i + 2] << 8) | block[4 * i + 3];
    }
    for (i = 16; i < 64; i++) {
      var s0 = rotr(W[i - 15], 7) ^ rotr(W[i - 15], 18) ^ (W[i - 15] >>> 3);
      var s1 = rotr(W[i - 2], 17) ^ rotr(W[i - 2], 19) ^ (W[i - 2] >>> 10);
      W[i] = (W[i - 16] + s0 + W[i - 7] + s1) | 0;
    }

    // Compression.
    var a = H0, b = H1, c = H2, d = H3, e = H4, f = H5, g = H6, h = H7;
    for (i = 0; i < 64; i++) {
      var S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      var ch = (e & f) ^ (~e & g);
      var t1 = (h + S1 + ch + K[i] + W[i]) | 0;
      var S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      var maj = (a & b) ^ (a & c) ^ (b & c);
      var t2 = (S0 + maj) | 0;
      h = g; g = f; f = e; e = (d + t1) | 0;
      d = c; c = b; b = a; a = (t1 + t2) | 0;
    }
    wordsOut[0] = (a + H0) | 0; wordsOut[1] = (b + H1) | 0;
    wordsOut[2] = (c + H2) | 0; wordsOut[3] = (d + H3) | 0;
    wordsOut[4] = (e + H4) | 0; wordsOut[5] = (f + H5) | 0;
    wordsOut[6] = (g + H6) | 0; wordsOut[7] = (h + H7) | 0;
    return wordsOut;
  }

  // Number of leading zero bits of SHA-256(salt + ":" + nonceHex).
  function leadingZeroBits(salt, nonceHex) {
    var words = sha256Words(salt, nonceHex);
    var bits = 0;
    for (var i = 0; i < 8; i++) {
      var w = words[i] >>> 0;
      if (w === 0) {
        bits += 32;
        continue;
      }
      bits += Math.clz32(w);
      break;
    }
    return bits;
  }

  var HEX = "0123456789abcdef";

  // Lowercase hex digest of SHA-256(salt + ":" + nonceHex) — used by the
  // in-code self-test against pinned vectors, never in the mining loop.
  function hexDigest(salt, nonceHex) {
    var words = sha256Words(salt, nonceHex);
    var s = "";
    for (var i = 0; i < 8; i++) {
      var w = words[i] >>> 0;
      for (var j = 28; j >= 0; j -= 4) {
        s += HEX.charAt((w >>> j) & 15);
      }
    }
    return s;
  }

  // Pinned vectors (computed independently with Go crypto/sha256; mirrored in
  // src/searchpow/protocol_test.go and worker_test.js). The "test:4e" digest
  // starts with 0x00, exercising both the multi-byte zero count and the
  // byte-boundary crossing.
  var SELF_TESTS = [
    { salt: "test", nonce: "123", hex: "76734be06e3eaa967fa82746bac47e9621f291a5a18222d32016b7febacd4548", bits: 1 },
    { salt: "test", nonce: "4e",  hex: "002d29c68e11a945d45c39cc2824b4450230a9e682ae53767a542a288cc3b18e", bits: 10 }
  ];

  function selfTest() {
    for (var i = 0; i < SELF_TESTS.length; i++) {
      var t = SELF_TESTS[i];
      if (hexDigest(t.salt, t.nonce) !== t.hex) {
        return false;
      }
      if (leadingZeroBits(t.salt, t.nonce) !== t.bits) {
        return false;
      }
    }
    return true;
  }

  var MAX_NONCE = Number.MAX_SAFE_INTEGER;

  // Searches for a nonce with the required leading zero bits, starting at
  // `start`. Calls onProgress(nonceHex) roughly every 200ms of work so the
  // page can update its status. Returns the winning nonce as lowercase hex.
  function solve(salt, difficulty, start, onProgress) {
    if (!selfTest()) {
      throw new Error("sha256 self-test failed");
    }
    var nonce = Math.max(0, Math.floor(Number(start) || 0));
    var chunkStart = Date.now();
    var steps = 0;
    while (nonce <= MAX_NONCE) {
      if (leadingZeroBits(salt, nonce.toString(16)) >= difficulty) {
        return nonce.toString(16);
      }
      steps++;
      if ((steps & 255) === 0 && Date.now() - chunkStart > 200) {
        if (onProgress) {
          onProgress(nonce.toString(16));
        }
        chunkStart = Date.now();
      }
      if (nonce === MAX_NONCE) {
        break; // the next ++ would exceed the safe integer range
      }
      nonce++;
    }
    throw new Error("nonce range exhausted");
  }

  if (typeof module === "object" && module.exports) {
    module.exports = {
      selfTest: selfTest,
      hexDigest: hexDigest,
      leadingZeroBits: leadingZeroBits,
      solve: solve,
      MAX_NONCE: MAX_NONCE
    };
    return;
  }

  // Web Worker entry point.
  root.onmessage = function (e) {
    var data = e.data || {};
    var salt = String(data.salt || "");
    var difficulty = Number(data.difficulty) || 0;
    try {
      var nonceHex = solve(salt, difficulty, data.nonceStart || 0, function (n) {
        root.postMessage({ type: "progress", nonce: n });
      });
      root.postMessage({ type: "done", nonce: nonceHex });
    } catch (err) {
      root.postMessage({ type: "error", error: String((err && err.message) || err) });
    }
  };
})(typeof self !== "undefined" ? self : globalThis);
