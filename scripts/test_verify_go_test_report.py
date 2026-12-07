"""Behavioral checks for the CI guard against unexecuted integration tests."""
from __future__ import annotations

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("verify_go_test_report.py")
PACKAGE = "github.com/yzgolden86/PivotFlow/internal/storage"


def event(action: str, test: str | None = None, package: str = PACKAGE):
    result = {"Action": action, "Package": package}
    if test is not None:
        result["Test"] = test
    return result


class GoReportGuardTests(unittest.TestCase):
    def run_report(self, events, *, raw: str | None = None, exists=True):
        scratch = SCRIPT.resolve().parents[1] / ".tmp-ci" / "report-guard"
        scratch.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=scratch) as directory:
            report = Path(directory) / "tests.jsonl"
            if exists:
                report.write_text(raw if raw is not None else "".join(json.dumps(e) + "\n" for e in events), encoding="utf-8")
            result = subprocess.run(
                [sys.executable, "-B", str(SCRIPT), str(report), "--package", PACKAGE, "--require-test", "TestPostgres"],
                capture_output=True, text=True, encoding="utf-8", timeout=10, check=False,
            )
            self.assertTrue(result.stdout.strip(), result.stderr)
            body = json.loads(result.stdout)
            self.assertEqual(result.returncode == 0, body["passed"])
            return result.returncode, body, result.stdout + result.stderr

    def assert_rejected(self, events=(), **kwargs):
        code, body, output = self.run_report(events, **kwargs)
        self.assertNotEqual(code, 0)
        self.assertFalse(body["passed"])
        self.assertTrue(body["errors"])
        return output

    def test_accepts_completed_required_test_and_package(self):
        code, body, _ = self.run_report([
            event("start"), event("run", "TestPostgres"),
            event("run", "TestPostgres/migrate"), event("pass", "TestPostgres/migrate"),
            event("pass", "TestPostgres"), event("pass"),
        ])
        self.assertEqual(code, 0)
        self.assertEqual(body["tests_passed"], 2)

    def test_accepts_unrelated_package_before_target(self):
        code, _, _ = self.run_report([
            event("pass", package="example/unrelated"),
            event("start"), event("run", "TestPostgres"),
            event("pass", "TestPostgres"), event("pass"),
        ])
        self.assertEqual(code, 0)

    def test_child_left_running_invalidates_root_and_package_passes(self):
        self.assert_rejected([
            event("start"), event("run", "TestPostgres"), event("run", "TestPostgres/migrate"),
            event("pass", "TestPostgres"), event("pass"),
        ])

    def test_new_unfinished_execution_invalidates_earlier_success(self):
        self.assert_rejected([
            event("start"), event("run", "TestPostgres"), event("pass", "TestPostgres"),
            event("pass"), event("start"), event("run", "TestPostgres"),
        ])

    def test_package_pass_before_test_execution_is_not_completion(self):
        self.assert_rejected([
            event("start"), event("pass"), event("run", "TestPostgres"), event("pass", "TestPostgres"),
        ])

    def test_parallel_subtest_pause_continue_and_completion_are_valid(self):
        code, body, _ = self.run_report([
            event("start"), event("run", "TestPostgres"),
            event("run", "TestPostgres/a"), event("pause", "TestPostgres/a"),
            event("run", "TestPostgres/b"), event("pause", "TestPostgres/b"),
            event("cont", "TestPostgres/a"), event("pass", "TestPostgres/a"),
            event("cont", "TestPostgres/b"), event("pass", "TestPostgres/b"),
            event("pass", "TestPostgres"), event("pass"),
        ])
        self.assertEqual(code, 0)
        self.assertEqual(body["tests_passed"], 3)

    def test_missing_build_tag_does_not_pass_with_no_tests(self):
        self.assert_rejected([event("pass")])

    def test_unavailable_database_skip_is_not_success(self):
        self.assert_rejected([event("skip", "TestPostgres"), event("pass")])

    def test_required_subtest_skip_is_not_success(self):
        self.assert_rejected([event("skip", "TestPostgres/migrate"), event("pass", "TestPostgres"), event("pass")])

    def test_failed_test_is_not_hidden_by_later_package_pass(self):
        self.assert_rejected([event("fail", "TestPostgres/migrate"), event("pass", "TestPostgres"), event("pass")])

    def test_package_failure_rejects_passing_required_test(self):
        self.assert_rejected([event("pass", "TestPostgres"), event("fail")])

    def test_unfinished_package_rejects_partial_stream(self):
        self.assert_rejected([event("run", "TestPostgres"), event("pass", "TestPostgres")])

    def test_required_test_in_wrong_package_is_not_accepted(self):
        self.assert_rejected([event("pass", "TestPostgres", "example/wrong"), event("pass", package="example/wrong")])

    def test_missing_empty_truncated_and_non_object_reports_fail(self):
        self.assert_rejected(exists=False)
        for content in ("", "\n", '{"Action":', '[]\n', 'null\n'):
            with self.subTest(content=content):
                self.assert_rejected(raw=content)

    def test_diagnostic_output_never_reprints_go_test_output(self):
        secret = "synthetic-dsn-secret-must-not-be-echoed"
        out = event("output", "TestPostgres")
        out["Output"] = secret
        output = self.assert_rejected([out, event("fail", "TestPostgres"), event("fail")])
        self.assertNotIn(secret, output)


if __name__ == "__main__":
    unittest.main()
