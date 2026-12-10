# Demo role runtime review

Review of main c828930 after role/profile/context/memory and session isolation changes. Proactive interaction #234 deferred; #236 draft, not a prerequisite.

## Web terminal delivery

Normal web trajectory POST /api/demo/chat?trajectory=1 used ConversationTurn.Run; that commits the authoritative history and releases the reservation before the NDJSON done frame was written. A failed final write could therefore add an exchange to the next model request that the browser did not receive. The live voice transport already has a terminal write acknowledgement in runTrajectoryFrames. Reuse it for the normal text/optional streamed TTS trajectory and RunWithDelivery. No extra LLM/DB calls, no new protocol fields, no proactive feature. Successful write/Flush is the transport boundary, not proof of human playback or reading. Regression checks both terminal success and terminal failure, exactly one terminal write, next-turn history and observer terminal event.

## Remaining known boundary

Managed ConversationTurn now reserves the existing bounded writer while the runtime lease is valid, but gates persistence on the same success decision as session history. The terminal response retains memory_queued as admission (not durability). Failed delivery, runtime error or observed cancellation discards the reserved exchange without storage IO; aborted jobs still release their FIFO slot in order. Clear remains fenced by the existing pending reservation until the bounded terminal delivery finishes. No extra worker, model, DB request, Redis or protocol field. Direct stateless compatibility calls keep their previous completion boundary. Successful transport write is not proof of playback. Regression covers real usecase text and voice success, terminal failure and cancellation after reply. #231 paid acceptance still pending; do not claim semantic memory effectiveness or true client playback acknowledgement. Legacy non-trajectory endpoint remains a stateless compatibility path. Browser and paid model acceptance remain manual.


## Network tool failure policy

Existing turnToolPolicy already enforces read-only duplicate result reuse and an execution budget. Extend that same policy for weather, public web search and configured HTTP tools: after the exact existing provider-unavailable feedback is returned, subsequent new requests to that same tool in this Agent turn reuse the failure without network IO. Identical cached read-only queries keep their prior result; successful writes are not cached. Argument correction and not-found responses do not set this failure latch. Independent tools and subsequent turns are unaffected. Concurrent requests already admitted before the first failure are not canceled; this is not exactly-once execution, nor a global provider circuit breaker. For configured HTTP tools an exact matching response body is conservatively treated as failure. Existing knowledge guard #238 remains separate until merged. No additional model calls or new dependencies. Tests exercise Eino GET duplicate/changed arguments, next-turn reset, built-in network tool correction/independent tool, and POST failure suppression.


## Knowledge tool review

The role-specific knowledge tool already fixes authorized corpus versions from the published snapshot and uses a 2s read timeout. Its no-retry instruction did not enforce the behavior at runtime: after a backend error/timeout, an additional model tool call could run retrieval again in the same turn. A turn-local atomic failure latch now returns the existing unavailable result without retrieval after the first observed failure, preserves cancellation and resets with each newly constructed tool. Successful calls and empty results do not set the latch; legitimate follow-up queries are not disabled. Concurrent calls already admitted before failure may still complete; this is not a global circuit breaker or a guarantee of zero extra model iterations. No new cache, model, DB query or scheduling. Tests cover same-turn suppression and fresh-turn attempt. Actual provider outage behavior still requires real testing.
