"""Fixed personal-scale inputs must be reproducible and internally consistent."""
import json
from pathlib import Path
import subprocess
import sys
import unittest

import personal_baseline_data as baseline

SCRIPT = Path(__file__).with_name("personal_baseline_data.py")


class PersonalBaselineTests(unittest.TestCase):
    def generate(self, profile="personal", offset=0, limit=20, outcome="", expected_success=True):
        result = subprocess.run([sys.executable, "-B", str(SCRIPT), "--profile", profile,
                                 "--offset", str(offset), "--limit", str(limit), "--outcome", outcome],
                                capture_output=True, text=True, encoding="utf-8", timeout=20)
        if expected_success:
            self.assertEqual(result.returncode, 0, result.stderr)
            return json.loads(result.stdout)
        self.assertNotEqual(result.returncode, 0)
        return result

    def test_fixed_profile_sizes(self):
        for profile, expected in {"empty": (0,0,0,0,0), "single": (1,1,1,10,40),
                                  "personal": (20,100,100,1000,100000), "pagination": (120,120,120,120,4800)}.items():
            with self.subTest(profile=profile):
                fixture = self.generate(profile)
                actual = tuple(len(fixture[key]) for key in ("sites","accounts","channels","models")) + (fixture["request_history"]["total"],)
                self.assertEqual(actual, expected)

    def test_account_channel_model_references_are_complete(self):
        fixture = self.generate()
        sites = {site["id"] for site in fixture["sites"]}
        accounts = {account["id"] for account in fixture["accounts"]}
        models = {item["model"] for item in fixture["models"]}
        self.assertEqual(len(sites),20)
        self.assertEqual(len(accounts),100)
        self.assertTrue(all(a["site_id"] in sites for a in fixture["accounts"]))
        self.assertTrue(all(c["site_account_id"] in accounts for c in fixture["channels"]))
        emitted = [m["model"] for channel in fixture["channels"] for m in channel["models"]]
        self.assertEqual(set(emitted),models)
        self.assertEqual(len(emitted),1000)

    def test_every_site_has_exactly_five_accounts_in_personal_profile(self):
        fixture = self.generate()
        self.assertEqual([sum(a["site_id"]==s["id"] for a in fixture["accounts"]) for s in fixture["sites"]],[5]*20)

    def test_fixtures_are_reproducible_and_profile_identity_is_distinct(self):
        first=self.generate()
        self.assertEqual(first,self.generate())
        self.assertNotEqual(first["fixture_identity"],self.generate("single")["fixture_identity"])
        self.assertEqual(first["fixture_identity"],self.generate(offset=50)["fixture_identity"])

    def test_request_pages_are_distinct_and_reach_true_end(self):
        first=self.generate(offset=0)["request_history"]
        second=self.generate(offset=20)["request_history"]
        last=self.generate(offset=99990)["request_history"]
        beyond=self.generate(offset=100000)["request_history"]
        self.assertEqual(first["total"],100000)
        self.assertEqual(len(last["items"]),10)
        self.assertEqual(beyond["items"],[])
        self.assertFalse({r["request_id"] for r in first["items"]}&{r["request_id"] for r in second["items"]})
        self.assertEqual(last["items"][-1]["request_id"],"pf_req_0000000000000000000000000001869f")

    def test_filtered_history_counts_and_identity_match_actual_outcomes(self):
        errors=self.generate(outcome="error")["request_history"]
        successes=self.generate(outcome="success")["request_history"]
        self.assertEqual(errors["total"],20000)
        self.assertEqual(successes["total"],80000)
        self.assertTrue(all(r["outcome"]=="error" for r in errors["items"]))
        self.assertTrue(all(r["outcome"]=="success" for r in successes["items"]))
        self.assertEqual(self.generate(offset=19999,outcome="error")["request_history"]["items"][0]["request_id"],"pf_req_0000000000000000000000000001869b")

    def test_incomplete_empty_profiles_do_not_borrow_records(self):
        fixture=self.generate("empty")
        self.assertEqual(fixture["request_history"]["items"],[])
        self.assertEqual(fixture["accounts"],[])
        self.assertEqual(fixture["channels"],[])

    def test_urls_and_credential_fields_are_synthetic(self):
        fixture=self.generate()
        self.assertTrue(all(s["base_url"].endswith(".example.invalid") for s in fixture["sites"]))
        self.assertTrue(all(c["urls"][0]["url"].endswith(".example.invalid") for c in fixture["channels"]))
        text=json.dumps(fixture)
        for field in ('"access_token":','"refresh_token":','"api_key":','"password":'):
            self.assertNotIn(field,text)

    def test_complete_100k_history_is_reachable_without_repeats_or_gaps(self):
        seen=set()
        outcomes={"success":0,"error":0}
        for offset in range(0,100000,200):
            batch=baseline.request_page("personal",offset,200)
            self.assertEqual(batch["total"],100000)
            for item in batch["items"]:
                self.assertNotIn(item["request_id"],seen)
                seen.add(item["request_id"])
                outcomes[item["outcome"]]+=1
        self.assertEqual(len(seen),100000)
        self.assertEqual(outcomes,{"success":80000,"error":20000})

    def test_fixture_mutation_does_not_change_next_case(self):
        first=baseline.build_fixture("personal")
        first["sites"][0]["name"]="changed by a case"
        first["channels"][0]["models"].clear()
        second=baseline.build_fixture("personal")
        self.assertEqual(second["sites"][0]["name"],"合成站点 001")
        self.assertEqual(len(second["channels"][0]["models"]),10)

    def test_request_ids_use_the_actual_gateway_identity_contract(self):
        self.assertRegex(baseline.request_page("single", 0, 1)["items"][0]["request_id"], r"^pf_req_[0-9a-f]{32}$")

    def test_canceled_filter_is_a_valid_empty_result(self):
        self.assertEqual(baseline.request_page("personal", 0, 20, "canceled")["total"], 0)

    def test_invalid_bounds_and_profiles_do_not_succeed(self):
        for kwargs in ({"profile":"missing"},{"offset":-1},{"limit":0},{"limit":201},{"outcome":"unknown"}):
            with self.subTest(kwargs=kwargs):self.generate(expected_success=False,**kwargs)


if __name__ == "__main__":
    unittest.main()
