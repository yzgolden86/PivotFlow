"""Baseline reports must identify and include every selected observation."""
import copy
from pathlib import Path
import subprocess
import sys
import unittest

import personal_baseline_smoke as smoke

SCRIPT = Path(__file__).with_name("personal_baseline_smoke.py")


class BaselineHarnessTests(unittest.TestCase):
    def result(self):
        return {"checks": [{"case": "a", "pass": True}, {"case": "b", "pass": True}],
                "metrics": {"a": {"usable_ms": 20}, "b": {"usable_ms": 30}},
                "unexpected_events": [], "server_closed": True}

    def test_report_requires_exact_case_and_metric_identities(self):
        result = self.result()
        self.assertTrue(smoke.report_passed(result, ["a", "b"]))
        variants = []
        missing = copy.deepcopy(result)
        del missing["metrics"]["b"]
        variants.append(missing)
        duplicate = copy.deepcopy(result)
        duplicate["checks"][1]["case"] = "a"
        variants.append(duplicate)
        unknown = copy.deepcopy(result)
        unknown["checks"][1]["case"] = "unknown"
        variants.append(unknown)
        for variant in variants:
            with self.subTest(variant=variant):
                self.assertFalse(smoke.report_passed(variant, ["a", "b"]))

    def test_report_rejects_errors_incomplete_cleanup_and_empty_selection(self):
        self.assertFalse(smoke.report_passed({"checks": [], "metrics": {}, "unexpected_events": [], "server_closed": True}, []))
        for key, value in (("unexpected_events", [{"pageerror": "failure"}]),
                           ("server_closed", False), ("fatal_error", "failure")):
            result = self.result()
            result[key] = value
            self.assertFalse(smoke.report_passed(result, ["a", "b"]))
        result = self.result()
        result["checks"][0]["pass"] = False
        self.assertFalse(smoke.report_passed(result, ["a", "b"]))

    def test_cli_rejects_duplicate_profiles_before_starting_browser(self):
        result = subprocess.run([sys.executable, "-B", str(SCRIPT), "--list-cases", "--profile", "single", "--profile", "single"],
                                capture_output=True, text=True, timeout=10)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("duplicate", result.stderr.lower())

    def test_cli_lists_120_unique_cases_without_browser_modules(self):
        code = "import runpy,sys; from pathlib import Path; sys.path.insert(0,str(Path(sys.argv[1]).parent)); sys.modules['playwright']=None; sys.argv=[sys.argv[1], '--list-cases']; runpy.run_path(sys.argv[0],run_name='__main__')"
        result = subprocess.run([sys.executable, "-B", "-c", code, str(SCRIPT)], capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        names = result.stdout.splitlines()
        self.assertEqual(len(names), 120)
        self.assertEqual(len(set(names)), 120)

    def test_truncated_dom_cannot_pass_a_large_fixture(self):
        from personal_baseline_data import build_fixture
        fixture = build_fixture("personal")
        with self.assertRaises(AssertionError):
            smoke.validate_visible_identities(fixture, "sites", ["1000"])
        smoke.validate_visible_identities(fixture, "sites", [str(i) for i in range(1000, 1020)])

    def test_actual_memory_probe_and_source_fingerprints_are_recordable(self):
        memory = smoke.physical_memory_bytes()
        self.assertIsInstance(memory, int)
        self.assertGreater(memory, 0)
        sources = smoke.baseline_source_identity()
        self.assertIn("personal_baseline_data.py", sources)
        self.assertIn("personal_baseline_smoke.py", sources)
        self.assertTrue(all(len(value) == 64 for value in sources.values()))


if __name__ == "__main__":
    unittest.main()
