"""Fixture-scoped read-only API values, independent of browser/template state."""
from __future__ import annotations

from datetime import datetime, timezone
import re

from personal_baseline_data import AS_OF, build_fixture, request_page


class BaselineAPI:
    def __init__(self, profile):
        self.profile = profile
        self.fixture = build_fixture(profile)

    @staticmethod
    def envelope(data, count=None):
        result = {"success": True, "data": data}
        if count is not None:
            result["count"] = count
        return 200, result

    def tokens(self):
        if not self.fixture["sites"]:
            return []
        return [{"id": 7000, "description": "合成个人客户端", "token": "", "token_hint": "synthetic-baseline-only",
                 "token_recoverable": False, "is_active": True, "allowed_models": [], "allowed_channel_ids": [],
                 "channel_restriction_mode": "deny", "allowed_protocols": [], "expires_at": 0, "cost_limit_usd": 0,
                 "cost_used_usd": 0, "max_concurrency": 0, "created_at": AS_OF, "updated_at": AS_OF}]

    def history_indices(self, query):
        count = self.fixture["request_count"]
        outcome = query.get("outcome", [""])[0]
        if outcome not in ("", "success", "error", "canceled"):
            raise ValueError("invalid outcome")
        protocol = query.get("client_protocol", [""])[0]
        token = query.get("auth_token_id", [""])[0]
        failures = query.get("upstream_failures", ["0"])[0]
        if failures not in ("", "0", "1"):
            raise ValueError("invalid upstream_failures")
        if outcome == "canceled" or protocol not in ("", "openai") or token not in ("", "7000"):
            return range(0)
        if failures == "1":
            if outcome == "success":
                return range(0)
            outcome = "error"
        # Fast paths retain O(page-size) DTO generation and constant-sized indexes.
        indexes = range(0, count, 5) if outcome == "error" else range(count)
        search = query.get("search", [""])[0].strip().casefold()
        model = query.get("model", [""])[0]
        if not search and not model and outcome != "success":
            return indexes
        model_count = len(self.fixture["models"])
        return [index for index in indexes if (outcome != "success" or index % 5 != 0)
                and (not model or model == f"baseline-model-{index % model_count:04d}")
                and (not search or search in (f"pf_req_{index:032x} baseline-model-{index % model_count:04d} "
                     f"provider/baseline-model-{index % model_count:04d} 合成渠道 {index % len(self.fixture['channels'])+1:03d}").casefold())]

    def history(self, query):
        offset, limit = int(query.get("offset", [0])[0]), int(query.get("limit", [20])[0])
        if offset < 0 or not 1 <= limit <= 200:
            raise ValueError("invalid pagination")
        # Default/outcome-only pages use the generator's constant-memory fast path.
        if not any(query.get(key, [""])[0] for key in ("search", "model", "auth_token_id", "client_protocol", "upstream_failures")):
            return request_page(self.profile, offset, limit, query.get("outcome", [""])[0])
        indexes = self.history_indices(query)
        return {"items": [request_page(self.profile, index, 1)["items"][0] for index in indexes[offset:offset+limit]],
                "total": len(indexes), "offset": offset, "limit": limit}

    def stats(self, query):
        indexes = self.history_indices(query)
        errors = len(indexes) if isinstance(indexes, range) and indexes.step == 5 else sum(index % 5 == 0 for index in indexes)
        return {"requests": len(indexes), "successes": len(indexes)-errors, "errors": errors, "canceled": 0,
                "upstream_attempts": len(indexes), "upstream_successes": len(indexes)-errors}

    def detail(self, request_id):
        if not re.fullmatch(r"pf_req_[0-9a-f]{32}", request_id):
            return None
        index = int(request_id[7:], 16)
        if index >= self.fixture["request_count"]:
            return None
        row = request_page(self.profile, index, 1)["items"][0]
        channel = self.fixture["channels"][index % len(self.fixture["channels"])]
        attempt = {**row["attempt_summaries"][0], "channel_id": channel["id"], "channel_name": channel["name"],
                   "duration": row["duration"], "first_byte_time": row["first_byte_time"], "key_index": 0, "url_index": 0,
                   "endpoint": channel["urls"][0]["url"], "actual_model": row["actual_model"], "upstream_protocol": "openai",
                   "transport": "http", "response_committed": row["outcome"] == "success", "reason": "synthetic_error" if index % 5 == 0 else "",
                   "retry": "none", "cooldown": "none", "cooldown_until": 0}
        return {**row, "attempts": [attempt]}

    def diagnostic(self, query):
        model = query.get("model", [""])[0]
        protocol = query.get("client_protocol", ["openai"])[0]
        token = query.get("token_id", [""])[0]
        allowed = protocol == "openai" and token in ("", "7000") and (not token or bool(self.tokens()))
        matches = [channel for channel in self.fixture["channels"] if any(item["model"] == model for item in channel["models"])]
        diagnostics = []
        for channel in matches:
            eligible = allowed and channel["enabled"]
            diagnostics.append({"channel_id": channel["id"], "channel_name": channel["name"], "enabled": channel["enabled"],
                "base_priority": 100, "effective_priority": 100, "success_rate": 0, "health_sample_count": 0,
                "exact_model_match": True, "fuzzy_model_match": False, "model_eligible_key_count": 1, "active_key_count": 1,
                "enabled_key_count": 1, "routing_weight": 1, "attemptable": eligible, "attempt_status": "ready" if eligible else "blocked",
                "blocked_stage": "" if eligible else "admission", "credential_kind": "api_key", "failure_penalty": 1, "ttfb_penalty": 0,
                "ttfb_sample_count": 0, "average_ttfb_seconds": 0, "url_count": 1, "compatible_url_count": 1 if protocol == "openai" else 0,
                "urls": [{"index": 0, "status": "ready", "declared": True, "protocols": ["openai"], "disabled": False, "cooling": False, "fallback": False}],
                "possible_upstream_models": [model], "possible_upstream_model_count": 1,
                "cost": {"channel_multiplier": 1, "key_multiplier_min": 1, "key_multiplier_max": 1, "key_multiplier_count": 1,
                         "daily_used_usd": None, "daily_limit_usd": 0, "site_binding_known": True, "site_bound": True, "price_status": "unknown"},
                "available_time_start": "", "available_time_end": "", "actual_known": False, "rpm_limit": 0, "current_rpm": 0,
                "max_concurrency": 0, "active_concurrency": 0, "candidate": eligible, "candidate_position": 1 if eligible else None,
                "higher_priority_count": 0, "same_priority_count": 1, "estimated_traffic_share": 1 if eligible else 0,
                "actual_requests": 0, "actual_share": 0, "reasons": [{"stage": "admission", "code": "synthetic_fixture",
                   "message": "固定合成配置；不代表真实上游健康。", "blocking": not eligible}]})
        eligible = sum(item["candidate"] for item in diagnostics)
        offset, limit = int(query.get("offset", [0])[0]), int(query.get("limit", [20])[0])
        return {"version": 1, "observed_at": datetime.fromtimestamp(AS_OF/1000, timezone.utc).isoformat(),
            "model": model, "canonical_model": model, "client_protocol": protocol, "group_names": [model] if model else [],
            "group_name_count": 1 if model else 0,
            "policy": {"route_strategy": "sticky", "pool_mode": "exact", "health_score_enabled": False, "ttfb_score_enabled": False,
                       "health_window_minutes": 30, "candidate_count": eligible, "attemptable_count": eligible, "attempt_unknown_count": 0,
                       "tier_count": 1 if eligible else 0, "weight_reference": "固定合成权重", "actual_window": "today", "actual_known": False,
                       "actual_total_requests": 0},
            "token": {"id": int(token) if token.isdigit() else None, "description": "合成个人客户端" if token else "全局管理员观察",
                      "scope": "token" if token else "global", "status": "active" if allowed else "unavailable", "admission": "allowed" if allowed else "blocked",
                      "permission_source": "synthetic", "model_allowed": allowed, "protocol_allowed": protocol == "openai", "channel_restricted": False,
                      "cost_used_usd": None, "cost_limit_usd": 0, "max_concurrency": 0, "active_concurrency": 0, "reasons": []},
            "channels": diagnostics[offset:offset+limit], "total": len(diagnostics), "offset": offset, "limit": limit,
            "summary": ["固定合成配置，不执行真实调用。"], "warnings": []}

    def response(self, path, query):
        f = self.fixture
        try:
            if path == "/admin/checkin-attempts":
                return self.envelope([], 0)
            if path == "/admin/sites":
                return self.envelope(f["sites"], len(f["sites"]))
            if re.fullmatch(r"/admin/sites/\d+/accounts", path):
                rows = [a for a in f["accounts"] if a["site_id"] == int(path.split("/")[3])]
                return self.envelope(rows, len(rows))
            if path == "/admin/site-inventory":
                return self.envelope({"sites": f["sites"], "accounts": f["accounts"]})
            if path == "/admin/auth-tokens":
                return self.envelope({"tokens": self.tokens(), "is_today": True})
            if path == "/admin/routing/diagnostics":
                return self.envelope(self.diagnostic(query))
            if path in ("/admin/request-traces", "/admin/request-traces/stats"):
                if path.endswith("/stats"):
                    return self.envelope(self.stats(query))
                result = self.history(query)
                return self.envelope(result["items"], result["total"])
            if path.startswith("/admin/request-traces/"):
                detail = self.detail(path.rsplit("/", 1)[-1])
                return self.envelope(detail) if detail else (404, {"success": False, "error": "synthetic_request_not_found"})
            if path == "/admin/channels":
                rows = list(f["channels"])
                status = query.get("status", ["all"])[0]
                if status in ("enabled", "disabled"):
                    rows = [row for row in rows if row["enabled"] == (status == "enabled")]
                search = query.get("search", [""])[0].casefold()
                if search:
                    rows = [row for row in rows if search in row["name"].casefold() or any(search in m["model"] for m in row["models"])]
                offset, limit = int(query.get("offset", [0])[0]), int(query.get("limit", [50])[0])
                _, result = self.envelope(rows[offset:offset+limit], len(rows))
                result["enabled_count"] = sum(row["enabled"] for row in f["channels"])
                return 200, result
        except (ValueError, OverflowError) as error:
            return 400, {"success": False, "error": str(error)}
        return 404, {"success": False, "error": "synthetic_endpoint_not_supported"}
