"""Reject CI false positives when a required Go integration test never ran.

Consumes `go test -json` output. The Go command's exit status must also be
checked by the caller; a passing report never replaces that exit status.
"""
from __future__ import annotations

import argparse
import json
from pathlib import Path


def validate_report(path: Path, package: str, required: str) -> dict:
    errors: list[str] = []
    passed_tests: set[str] = set()
    active_tests: set[str] = set()
    finished_tests: set[str] = set()
    phase = "absent"
    package_passed = False
    event_count = 0
    try:
        with path.open(encoding="utf-8-sig") as report:
            for line_number, line in enumerate(report, 1):
                if not line.strip():
                    continue
                try:
                    item = json.loads(line)
                except (json.JSONDecodeError, ValueError):
                    errors.append(f"Malformed JSON event at line {line_number}")
                    break
                if not isinstance(item, dict) or not isinstance(item.get("Action"), str):
                    errors.append(f"Invalid Go test event at line {line_number}")
                    break
                event_count += 1
                action = item["Action"]
                if action in ("fail", "build-fail"):
                    errors.append("A Go package or test failed")
                if item.get("Package") != package:
                    continue
                name = item.get("Test")
                if action == "start":
                    if phase != "absent":
                        errors.append("Expected package was started more than once")
                    phase = "running"
                    package_passed = False
                elif action == "run":
                    if phase != "running" or not isinstance(name, str) or not name or name in active_tests or name in finished_tests:
                        errors.append("Test started outside a valid package execution")
                    else:
                        active_tests.add(name)
                elif action in ("pass", "skip", "fail"):
                    if name is None:
                        if phase != "running" or active_tests:
                            errors.append("Package terminated before all started tests completed")
                        phase = "finished"
                        package_passed = action == "pass"
                    elif not isinstance(name, str) or phase != "running" or name not in active_tests:
                        errors.append("Test terminated without a matching active execution")
                    else:
                        if any(child.startswith(name + "/") for child in active_tests):
                            errors.append("Parent test terminated before its subtests completed")
                        active_tests.remove(name)
                        finished_tests.add(name)
                        if action == "pass":
                            passed_tests.add(name)
                    if action == "skip" and (name is None or name == required or isinstance(name, str) and name.startswith(required + "/")):
                        errors.append("The required package, test or subtest was skipped")
                if len(errors) >= 20:
                    break
    except (OSError, UnicodeError):
        errors.append("Test report is missing or unreadable")
    if not event_count:
        errors.append("Test report contains no Go test events")
    if active_tests:
        errors.append("Test report ended with unfinished tests")
    if required not in passed_tests:
        errors.append("Required test did not complete successfully in the expected package")
    if phase != "finished" or not package_passed:
        errors.append("Expected package did not complete successfully")
    return {"passed": not errors, "package": package, "required_test": required,
            "tests_passed": len(passed_tests), "errors": list(dict.fromkeys(errors))}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("report", type=Path)
    parser.add_argument("--package", required=True)
    parser.add_argument("--require-test", required=True)
    args = parser.parse_args()
    result = validate_report(args.report, args.package, args.require_test)
    print(json.dumps(result, ensure_ascii=True))
    return 0 if result["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
