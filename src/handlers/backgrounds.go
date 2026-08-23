package handlers

import (
	"log"
	"time"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/pow"
)

func InitBackgrounds() {
	// Init some background goroutines
	for range 10 {
		go doCount()
	}
	if internal.Config.General.DebugRoute != "" {
		go logDebugStats()
	}
}

func logDebugStats() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var prevThrottle middlewares.ThrottleStats
	var prevFastReject middlewares.FastRejectStats
	var prevSearchPow pow.Stats
	for range ticker.C {
		throttle := middlewares.ThrottleStatsSnapshot()
		fastReject := middlewares.FastRejectStatsSnapshot()
		searchPow := pow.StatsSnapshot()
		cache := db.CacheStatsSnapshot()
		count := CountStatsSnapshot()
		log.Printf(
			"debug stats throttle_active=%d throttle_pending_normal=%d throttle_pending_low=%d throttle_oldest_pending_ms=%d throttle_last_reject_reason=%q throttle_bot_rejected=%d throttle_bot_rejected_delta=%d throttle_normal_rejected=%d throttle_normal_rejected_delta=%d throttle_low_rejected=%d throttle_low_rejected_delta=%d throttle_normal_timeouts=%d throttle_low_timeouts=%d throttle_client_cancelled=%d fast_reject_rejected=%d fast_reject_rejected_delta=%d cache_recreate_queue=%d/%d cache_inner_queue=%d/%d cache_store_queue=%d/%d cache_store_drops=%d cache_active_workers=%d cache_jobs_started=%d cache_async_queue_full=%d cache_sync_queue_full=%d cache_worker_timeouts=%d cache_badger_read=%d/%d cache_badger_read_timeouts=%d count_queue=%d/%d count_enqueued=%d count_dropped=%d count_processed=%d count_active_workers=%d count_slow_jobs=%d sp_challenges_issued=%d sp_challenges_issued_delta=%d sp_challenges_rejected=%d sp_challenges_rejected_delta=%d sp_verify_ok=%d sp_verify_ok_delta=%d sp_verify_invalid=%d sp_verify_invalid_delta=%d sp_verify_expired=%d sp_verify_expired_delta=%d sp_verify_rejected=%d sp_verify_rejected_delta=%d sp_se_exempt=%d sp_se_exempt_delta=%d sp_rule_exempt=%d sp_rule_exempt_delta=%d sp_proof_accepted=%d sp_proof_accepted_delta=%d sp_search_active=%d sp_search_rejected=%d sp_search_rejected_delta=%d sp_cached_hits=%d sp_cached_hits_delta=%d sp_cached_misses=%d sp_cached_misses_delta=%d sp_cached_errors=%d sp_cached_errors_delta=%d sp_cached_rejected=%d sp_cached_rejected_delta=%d sp_cached_active=%d",
			throttle.Active,
			throttle.PendingNormal,
			throttle.PendingLow,
			throttle.OldestPendingMs,
			throttle.LastRejectReason,
			throttle.BotRejected,
			throttle.BotRejected-prevThrottle.BotRejected,
			throttle.NormalBacklogRejected,
			throttle.NormalBacklogRejected-prevThrottle.NormalBacklogRejected,
			throttle.LowBacklogRejected,
			throttle.LowBacklogRejected-prevThrottle.LowBacklogRejected,
			throttle.NormalTimeouts,
			throttle.LowTimeouts,
			throttle.ClientCancelled,
			fastReject.Rejected,
			fastReject.Rejected-prevFastReject.Rejected,
			cache.RecreateQueueLen,
			cache.RecreateQueueCap,
			cache.InnerQueueLen,
			cache.InnerQueueCap,
			cache.StoreQueueLen,
			cache.StoreQueueCap,
			cache.StoreQueueDrops,
			cache.ActiveWorkers,
			cache.JobsStarted,
			cache.AsyncQueueFull,
			cache.SyncQueueFull,
			cache.WorkerTimeouts,
			cache.BadgerReadInUse,
			cache.BadgerReadCap,
			cache.BadgerReadTimeouts,
			count.QueueLen,
			count.QueueCap,
			count.Enqueued,
			count.Dropped,
			count.Processed,
			count.ActiveWorkers,
			count.SlowJobs,
			searchPow.ChallengesIssued,
			searchPow.ChallengesIssued-prevSearchPow.ChallengesIssued,
			searchPow.ChallengesRejected,
			searchPow.ChallengesRejected-prevSearchPow.ChallengesRejected,
			searchPow.VerifyOk,
			searchPow.VerifyOk-prevSearchPow.VerifyOk,
			searchPow.VerifyInvalid,
			searchPow.VerifyInvalid-prevSearchPow.VerifyInvalid,
			searchPow.VerifyExpired,
			searchPow.VerifyExpired-prevSearchPow.VerifyExpired,
			searchPow.VerifyRejected,
			searchPow.VerifyRejected-prevSearchPow.VerifyRejected,
			searchPow.SeExempt,
			searchPow.SeExempt-prevSearchPow.SeExempt,
			searchPow.RuleExempt,
			searchPow.RuleExempt-prevSearchPow.RuleExempt,
			searchPow.ProofAccepted,
			searchPow.ProofAccepted-prevSearchPow.ProofAccepted,
			searchPow.SearchActive,
			searchPow.SearchRejected,
			searchPow.SearchRejected-prevSearchPow.SearchRejected,
			searchPow.CachedHits,
			searchPow.CachedHits-prevSearchPow.CachedHits,
			searchPow.CachedMisses,
			searchPow.CachedMisses-prevSearchPow.CachedMisses,
			searchPow.CachedErrors,
			searchPow.CachedErrors-prevSearchPow.CachedErrors,
			searchPow.CachedRejected,
			searchPow.CachedRejected-prevSearchPow.CachedRejected,
			searchPow.CachedActive,
		)
		prevThrottle = throttle
		prevFastReject = fastReject
		prevSearchPow = searchPow
	}
}
