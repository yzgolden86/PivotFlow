"""Exercise actual synthetic API responses without importing a browser runtime."""
import unittest

try:
    from personal_baseline_api import BaselineAPI
except ImportError:
    BaselineAPI = None


class BaselineAPITests(unittest.TestCase):
    def api(self, profile="personal"):
        self.assertIsNotNone(BaselineAPI, "A fixture-scoped adapter must replace unrelated template responses")
        return BaselineAPI(profile)

    def get(self, api, path, **query):
        status, body = api.response(path, {key: [str(value)] for key, value in query.items()})
        self.assertEqual(status, 200, body)
        return body

    def test_filtered_requests_and_stats_share_scope(self):
        api = self.api()
        cases = [({"search": "never-match-baseline"}, 0, 0),
                 ({"outcome": "error"}, 20000, 20000),
                 ({"outcome": "canceled"}, 0, 0),
                 ({"client_protocol": "codex"}, 0, 0),
                 ({"auth_token_id": 9999}, 0, 0),
                 ({"upstream_failures": 1}, 20000, 20000),
                 ({"model": "baseline-model-0000"}, 100, 100),
                 ({"model": "baseline-model-0001"}, 100, 0)]
        for query, total, errors in cases:
            with self.subTest(query=query):
                rows = self.get(api, "/admin/request-traces", **query)
                stats = self.get(api, "/admin/request-traces/stats", **query)["data"]
                self.assertEqual(rows["count"], total)
                self.assertEqual(stats["requests"], total)
                self.assertEqual(stats["errors"], errors)
                self.assertEqual(stats["successes"], total-errors)
                self.assertLessEqual(len(rows["data"]), 20)

    def test_accounts_auxiliary_checkin_read_is_empty_and_successful(self):
        for profile in ("empty", "personal"):
            result = self.get(self.api(profile), "/admin/checkin-attempts", limit=1)
            self.assertEqual(result["data"], [])
            self.assertEqual(result["count"], 0)

    def test_existing_request_detail_has_coherent_attempt_and_missing_is_404(self):
        api = self.api()
        row = self.get(api, "/admin/request-traces")["data"][0]
        detail = self.get(api, "/admin/request-traces/" + row["request_id"])["data"]
        self.assertEqual(detail["request_id"], row["request_id"])
        self.assertEqual(len(detail["attempts"]), row["attempt_count"])
        self.assertEqual(detail["attempts"][0]["channel_id"], row["channel_id"])
        self.assertTrue(detail["attempts"][0]["endpoint"].startswith("https://upstream-"))
        self.assertEqual(api.response("/admin/request-traces/pf_req_" + "f"*32, {})[0], 404)
        self.assertEqual(self.api("empty").response("/admin/request-traces/" + row["request_id"], {})[0], 404)

    def test_routing_diagnostics_never_borrow_template_channels(self):
        for profile, expected in (("empty", 0), ("single", 1), ("personal", 1)):
            api = self.api(profile)
            result = self.get(api, "/admin/routing/diagnostics", model="baseline-model-0000", client_protocol="openai")["data"]
            self.assertEqual(result["total"], expected)
            ids = {c["id"] for c in api.fixture["channels"]}
            self.assertTrue(all(c["channel_id"] in ids for c in result["channels"]))
            self.assertEqual(self.get(api, "/admin/routing/diagnostics", model="not-present")["data"]["total"], 0)

    def test_token_permissions_and_channel_pages_use_current_fixture(self):
        api = self.api()
        tokens = self.get(api, "/admin/auth-tokens")["data"]["tokens"]
        self.assertEqual([token["id"] for token in tokens], [7000])
        self.assertEqual(tokens[0]["allowed_models"], [])
        self.assertEqual(tokens[0]["allowed_channel_ids"], [])
        self.assertFalse(tokens[0]["token_recoverable"])
        self.assertEqual(self.get(self.api("empty"), "/admin/auth-tokens")["data"]["tokens"], [])
        sites = self.get(self.api("pagination"), "/admin/sites")["data"]
        self.assertEqual(len(sites), 120)
        disabled = self.get(api, "/admin/channels", status="disabled")
        self.assertEqual(disabled["count"], 20)
        self.assertTrue(all(not row["enabled"] for row in disabled["data"]))
        self.assertEqual(api.response("/admin/not-implemented", {})[0], 404)


if __name__ == "__main__":
    unittest.main()
