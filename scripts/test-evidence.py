"""Fail closed on missing, failed or skipped integration evidence."""
import json
import sys
from pathlib import Path

events = [json.loads(line) for line in Path(sys.argv[1]).read_text().splitlines()]
results = {(e["Package"], e["Test"]): e["Action"] for e in events
           if "Test" in e and e["Action"] in {"pass", "fail", "skip"}}
packages = {e["Package"]: e["Action"] for e in events
            if "Package" in e and "Test" not in e and e["Action"] in {"pass", "fail", "skip"}}
required = {
    "internal/events": ["TestDBOutboxEnqueueDequeueMarkPublished",
                        "TestDispatcherPostgresIdleThenEnqueue", "TestDispatcherPostgresRetriesDequeuePublishAndAck",
                        "TestPostgresCompetingDispatchersMayOverlap"],
    "internal/server": ["TestUsersCRUDFlowWithPostgres", "TestUsersDuplicateEmailWithPostgresReturnsConflict"],
    "internal/jobs": ["TestRedisQueueNackReschedules", "TestRegistryQueueContract/redis",
                      "TestRedisFailedRetryLeavesPendingReceipt", "TestRedisDeadLetterAddAndList"],
    "internal/auth": ["TestRedisBlacklistRevokeAndCheck"],
    "internal/handler": ["TestRedisResetTokenStoreIssueConsume"],
    "internal/idempotency": ["TestRedisStoreRoundTrip"],
    "internal/ratelimit": ["TestRedisLimiterAllowsBurstThenDenies"],
}
prefix = "github.com/kefyusuf/go-rest-api/"
missing = [f"{pkg}:{name}" for pkg, names in required.items() for name in names
           if results.get((prefix + pkg, name)) != "pass"]
counts = {action: list(results.values()).count(action) for action in ("pass", "fail", "skip")}
summary = {"sha": sys.argv[2], "profile": "postgresql+redis", "tests": counts,
           "missing_required": missing,
           "skipped": [f"{pkg}:{name}" for (pkg, name), action in results.items() if action == "skip"],
           "failed_packages": [pkg for pkg, action in packages.items() if action == "fail"]}
Path("test-evidence.json").write_text(json.dumps(summary, indent=2) + "\n")
print(json.dumps(summary, indent=2))
if missing or counts["fail"] or counts["skip"] or summary["failed_packages"]:
    sys.exit(1)
