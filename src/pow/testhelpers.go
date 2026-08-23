package pow

import (
	"crypto/sha256"
	"strconv"
	"time"
)

// SolveAndProveForTest runs the full client flow (challenge issuance, PoW
// solution, proof creation) for a URL and session, and returns a spendable
// proof token. Exported for tests in other packages (router dispatch tests);
// not used by production code.
func SolveAndProveForTest(cfg Config, host, path, query, session string, now time.Time) (string, error) {
	ch := createChallenge(cfg, cfg.Difficulty, host, path, query, session, now)
	p, err := verifyChallengeToken(cfg, ch.Token, host, session, now)
	if err != nil {
		return "", err
	}
	for nonce := uint64(0); ; nonce++ {
		digest := sha256.Sum256([]byte(p.Salt + ":" + strconv.FormatUint(nonce, 16)))
		if leadingZeroBits(digest) >= p.D {
			return createProof(cfg, *p, now), nil
		}
	}
}
