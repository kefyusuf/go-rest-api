"""Offline release policy tests; no tags, registry or API writes."""
import unittest
from verify_release import verify

SHA = "a" * 40
RUN = {"id": 123, "head_sha": SHA, "head_branch": "main", "event": "push",
       "status": "completed", "conclusion": "success", "html_url": "https://github.com/o/r/actions/runs/123"}
JOBS = [{"name": name, "conclusion": "success", "status": "completed"}
        for name in ("test", "lint", "secrets-scan", "deployment", "build")]
EVIDENCE = {"sha": SHA, "profile": "postgresql+redis",
            "tests": {"pass": 156, "fail": 0, "skip": 0},
            "missing_required": [], "skipped": [], "failed_packages": []}

class ReleasePolicy(unittest.TestCase):
    def test_accepts_exact_commit(self):
        self.assertEqual(verify(SHA, RUN, JOBS, EVIDENCE), RUN["html_url"])

    def test_rejects_wrong_commit_and_pr(self):
        for change in ({"head_sha": "b" * 40}, {"event": "pull_request"},
                       {"head_branch": "feature"}, {"status": "in_progress"}, {"conclusion": "failure"}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                verify(SHA, RUN | change, JOBS, EVIDENCE)

    def test_rejects_missing_or_failed_job(self):
        with self.assertRaises(ValueError):
            verify(SHA, RUN, JOBS[:-1], EVIDENCE)
        with self.assertRaises(ValueError):
            verify(SHA, RUN, [JOBS[0] | {"conclusion": "failure"}] + JOBS[1:], EVIDENCE)

    def test_rejects_missing_or_skipped_evidence(self):
        for evidence in (EVIDENCE | {"sha": "b" * 40},
                         EVIDENCE | {"tests": {"pass": 1, "fail": 0, "skip": 1}},
                         EVIDENCE | {"missing_required": ["Redis"]}, {}):
            with self.subTest(evidence=evidence), self.assertRaises(ValueError):
                verify(SHA, RUN, JOBS, evidence)

if __name__ == "__main__":
    unittest.main()
