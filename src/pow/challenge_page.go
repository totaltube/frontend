package pow

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

//go:embed worker.js
var workerScript string

// challengePageConfig is embedded into the challenge page as JSON. All values
// are signed challenge fields or fixed strings — nothing untrusted.
type challengePageConfig struct {
	Challenge  string `json:"challenge"`
	Difficulty int    `json:"difficulty"`
	Salt       string `json:"salt"`
	VerifyPath string `json:"verifyPath"`
}

// jsString safely embeds a string into a JS string literal: JSON escaping plus
// hardening against `</script` termination.
func jsString(s string) string {
	raw, _ := json.Marshal(s)
	return strings.ReplaceAll(string(raw), "</", "<\\/")
}

// renderChallengePage writes the small proof-of-work page. The page is
// no-store, noindex, and all dynamic values are embedded via JSON escaping —
// no raw HTML interpolation.
func renderChallengePage(w http.ResponseWriter, ch signedChallenge) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private,no-store")
	w.Header().Set("X-Robots-Tag", "noindex,nofollow")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(ChallengePageBytes(ch))
}

// ChallengePageBytes renders the solver interstitial without touching the
// response writer. Route-level gates return it through custom-route rendering
// instead of writing it directly.
func ChallengePageBytes(ch signedChallenge) []byte {
	config := challengePageConfig{
		Challenge:  ch.Token,
		Difficulty: ch.Payload.D,
		Salt:       ch.Payload.Salt,
		VerifyPath: VerifyPath,
	}
	configJSON, _ := json.Marshal(config)
	configJSON = []byte(strings.ReplaceAll(string(configJSON), "</", "<\\/"))
	page := fmt.Sprintf(challengePageTemplate, configJSON, jsString(workerScript))
	return []byte(page)
}

const challengePageTemplate = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>Please wait</title>
<style>
html,body{margin:0;padding:0;background:#111;color:#eee;font:16px/1.5 system-ui,sans-serif}
#sp-status{max-width:32em;margin:20vh auto 0;padding:0 1em;text-align:center}
</style>
</head>
<body>
<div id="sp-status">Verifying your browser&hellip;</div>
<script>
(function(){
"use strict";
var CONFIG = %s;
var WORKER_SRC = %s;
var status = document.getElementById("sp-status");
var MAX_VERIFY_RETRIES = 5;
var verifyRetries = 0;
var worker = null;
var workerUrl = null;
if (typeof Worker === "undefined" || typeof Blob === "undefined" || typeof URL.createObjectURL === "undefined") {
  status.textContent = "This browser cannot complete verification (Web Workers unavailable).";
  return;
}
// The worker owns the CPU-heavy proof search. It is terminated and its blob
// URL revoked as soon as it reports done or fails, so nothing leaks.
function stopWorker() {
  if (worker) {
    try { worker.terminate(); } catch (e) {}
    worker = null;
  }
  if (workerUrl) {
    try { URL.revokeObjectURL(workerUrl); } catch (e) {}
    workerUrl = null;
  }
}
function startWorker() {
  stopWorker();
  var blob;
  try {
    blob = new Blob([WORKER_SRC], {type: "application/javascript"});
  } catch (e) {
    blob = new Blob([WORKER_SRC]);
  }
  workerUrl = URL.createObjectURL(blob);
  worker = new Worker(workerUrl);
  worker.onmessage = function(e) {
    var msg = e.data;
    if (msg.type === "progress") {
      status.textContent = "Verifying your browser...";
    } else if (msg.type === "done") {
      stopWorker();
      submit(msg.nonce);
    } else {
      stopWorker();
      fail();
    }
  };
  worker.onerror = function() { stopWorker(); fail(); };
  worker.postMessage({salt: CONFIG.salt, difficulty: CONFIG.difficulty, nonceStart: 0});
}
// submit posts the solved nonce. A 429 (verify pool saturated) is transient:
// the SAME solved nonce is resubmitted after jittered backoff — the proof of
// work is never recomputed. Non-retryable errors fail the page.
function submit(nonce) {
  status.textContent = "Verifying your browser...";
  fetch(CONFIG.verifyPath, {
    method: "POST",
    headers: {"Content-Type": "application/json"},
    body: JSON.stringify({challenge: CONFIG.challenge, nonce: nonce})
  }).then(function(res) {
    if (res.status === 429) { throw {retry: true}; }
    return res.json();
  }).then(function(data) {
    if (data && data.proof) {
      var url = new URL(window.location.href);
      url.searchParams.set("_sp", data.proof);
      window.location.replace(url.toString());
    } else {
      fail();
    }
  }).catch(function(err) {
    if (err && err.retry && verifyRetries < MAX_VERIFY_RETRIES) {
      verifyRetries++;
      var delay = Math.pow(2, verifyRetries) * 250 + Math.random() * 500;
      setTimeout(function() { submit(nonce); }, delay);
    } else {
      fail();
    }
  });
}
function fail() {
  status.textContent = "Verification failed. Please reload the page.";
  setTimeout(function() { window.location.reload(); }, 3000);
}
startWorker();
})();
</script>
</body>
</html>
`
