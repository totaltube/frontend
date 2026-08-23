package middlewares

import "sync/atomic"

type FastRejectStats struct {
	Rejected uint64
}

var fastRejectRejected atomic.Uint64

func IncFastRejectRejected() {
	fastRejectRejected.Add(1)
}

func FastRejectStatsSnapshot() FastRejectStats {
	return FastRejectStats{Rejected: fastRejectRejected.Load()}
}
