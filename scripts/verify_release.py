"""Verify CI evidence for the exact tagged commit, without publishing anything."""
import argparse
import json
import subprocess
import sys
import tempfile
from pathlib import Path

REQUIRED = {"test", "lint", "secrets-scan", "deployment", "build"}

def verify(sha, run, jobs, evidence):
    if (run.get("head_sha") != sha or run.get("head_branch") != "main"
            or run.get("event") != "push" or run.get("status") != "completed"
            or run.get("conclusion") != "success"):
        raise ValueError("no successful main push CI for the exact commit")
    passed = {job["name"] for job in jobs
              if job.get("status") == "completed" and job.get("conclusion") == "success"}
    if not REQUIRED <= passed:
        raise ValueError(f"required CI jobs missing or not successful: {sorted(REQUIRED - passed)}")
    tests = evidence.get("tests", {})
    if (evidence.get("sha") != sha or evidence.get("profile") != "postgresql+redis"
            or tests.get("pass", 0) <= 0 or tests.get("fail") != 0 or tests.get("skip") != 0
            or any(evidence.get(key) != [] for key in ("missing_required", "skipped", "failed_packages"))):
        raise ValueError("missing, mismatched or incomplete integration evidence")
    return run["html_url"]

def gh_json(endpoint, collection, *options):
    raw = subprocess.check_output(["gh", "api", "--paginate", "--slurp", "-X", "GET", endpoint, *options], text=True)
    return [item for page in json.loads(raw) for item in page[collection]]

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("repo")
    parser.add_argument("sha")
    args = parser.parse_args()
    root = f"repos/{args.repo}/actions"
    runs = gh_json(f"{root}/workflows/ci.yml/runs", "workflow_runs",
                   "-f", f"head_sha={args.sha}", "-f", "branch=main", "-f", "event=push", "-f", "per_page=100")
    if not runs:
        raise SystemExit("No main CI run for this commit")
    run = runs[0]
    jobs = gh_json(f"{root}/runs/{run['id']}/attempts/{run['run_attempt']}/jobs", "jobs", "-f", "per_page=100")
    # Fail before downloading if this is old, incomplete or unsuccessful CI.
    if run.get("head_sha") != args.sha or run.get("conclusion") != "success" or not REQUIRED <= {
        j["name"] for j in jobs if j.get("conclusion") == "success"
    }:
        raise SystemExit("Exact commit lacks all required successful CI jobs")
    with tempfile.TemporaryDirectory() as directory:
        subprocess.run(["gh", "run", "download", str(run["id"]), "-R", args.repo,
                        "-n", f"test-evidence-{args.sha}", "-D", directory], check=True, stdout=sys.stderr)
        evidence = json.loads((Path(directory) / "test-evidence.json").read_text())
        print(verify(args.sha, run, jobs, evidence))

if __name__ == "__main__":
    main()
