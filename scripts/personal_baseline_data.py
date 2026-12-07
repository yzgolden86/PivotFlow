"""Deterministic, credential-free personal gateway baseline inputs.

The descriptor plus generator version identifies a complete indexable request
set. Request pages are generated in O(page size), without allocating 100k DTOs.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone, timedelta
import hashlib
import json

GENERATOR_VERSION = 2
AS_OF = int(datetime(2026, 12, 7, 12, tzinfo=timezone(timedelta(hours=8))).timestamp() * 1000)
PROFILES = {
    "empty": (0, 0, 0, 0, 0),
    "single": (1, 1, 1, 10, 40),
    "personal": (20, 100, 100, 1000, 100000),
    "pagination": (120, 120, 120, 120, 4800),
}


def counts(profile: str) -> tuple[int, int, int, int, int]:
    if profile not in PROFILES:
        raise ValueError("Unknown synthetic baseline profile")
    return PROFILES[profile]


def fixture_identity(profile: str) -> str:
    descriptor = {"version": GENERATOR_VERSION, "as_of": AS_OF, "profile": profile, "counts": counts(profile)}
    return hashlib.sha256(json.dumps(descriptor, sort_keys=True).encode()).hexdigest()


def build_fixture(profile: str) -> dict:
    site_count, account_count, channel_count, model_count, request_count = counts(profile)
    sites = [{"id": 1000+i, "name": f"合成站点 {i+1:03d}", "base_url": f"https://site-{i:03d}.example.invalid",
              "enabled": True, "platform": "new-api-family", "timezone": "Asia/Shanghai",
              "tags_json": "[]", "last_probe_status": "healthy", "external_checkin_url": "", "created_at": AS_OF, "updated_at": AS_OF}
             for i in range(site_count)]
    accounts = [{"id": 2000+i, "site_id": 1000+i % site_count, "label": f"合成账号 {i+1:03d}",
                 "enabled": True, "credential_configured": True, "status": "healthy", "currency": "USD",
                 "balance": 10+i/100, "balance_currency": "USD", "credential_type": "access_token",
                 "auto_checkin": False, "auto_refresh": False, "balance_updated_at": AS_OF,
                 "last_refresh_at": AS_OF, "last_refresh_status": "success", "consecutive_failures": 0,
                 "last_checkin_status": "unknown", "created_at": AS_OF, "updated_at": AS_OF}
                for i in range(account_count)]
    models = [{"model": f"baseline-model-{i:04d}", "kind": "model", "aliases": [], "alias_count": 0,
               "configured_channels": 1, "enabled_channels": 0 if i % channel_count % 5 == 4 else 1}
              for i in range(model_count)]
    channels = [{"id": 3000+i, "name": f"合成渠道 {i+1:03d}", "site_account_id": 2000+i % account_count,
                 "enabled": i % 5 != 4, "auth_type": "api_key", "key_count": 1,
                 "source": "site_sync", "site_sync_ownership": "projected", "priority": 100,
                 "protocol_transform_mode": "auto", "cost_multiplier": 1, "rpm_limit": 0, "max_concurrency": 0,
                 "urls": [{"url": f"https://upstream-{i:03d}.example.invalid", "protocols": ["openai"]}],
                 "models": [{"model": model["model"], "disabled": False, "redirect": ""}
                            for j, model in enumerate(models) if j % channel_count == i],
                 "created_at": AS_OF, "updated_at": AS_OF}
                for i in range(channel_count)]
    return {"profile": profile, "generator_version": GENERATOR_VERSION, "as_of": AS_OF,
            "fixture_identity": fixture_identity(profile), "sites": sites, "accounts": accounts,
            "channels": channels, "models": models, "request_count": request_count}


def request_page(profile: str, offset: int, limit: int, outcome: str = "") -> dict:
    _, _, channel_count, model_count, count = counts(profile)
    if isinstance(offset, bool) or not isinstance(offset, int) or offset < 0:
        raise ValueError("Request offset must be a nonnegative integer")
    if isinstance(limit, bool) or not isinstance(limit, int) or not 1 <= limit <= 200:
        raise ValueError("Request limit must be between 1 and 200")
    if outcome not in ("", "error", "success", "canceled"):
        raise ValueError("Unsupported synthetic outcome filter")
    errors = (count + 4) // 5
    total = 0 if outcome == "canceled" else errors if outcome == "error" else count-errors if outcome == "success" else count
    items = []
    for position in range(offset, min(offset+limit, total)):
        index = position*5 if outcome == "error" else position//4*5+position%4+1 if outcome == "success" else position
        failed = index % 5 == 0
        started = AS_OF - index*10
        status = 401 if index % 15 == 0 else 429 if index % 10 == 0 else 503
        items.append({"request_id": f"pf_req_{index:032x}", "started_at": started,
                      "finished_at": started+200, "duration": .2, "first_byte_time": .05,
                      "model": f"baseline-model-{index % model_count:04d}",
                      "actual_model": f"provider/baseline-model-{index % model_count:04d}",
                      "channel_id": 3000+index % channel_count, "channel_name": f"合成渠道 {index % channel_count+1:03d}",
                      "auth_token_id": 7000, "auth_token_description": "合成个人客户端",
                      "outcome": "error" if failed else "success", "final_status": status if failed else 200,
                      "client_protocol": "openai", "transport": "http", "is_streaming": False, "wait_duration": 0, "attempt_count": 1, "upstream_attempt_count": 1,
                      "upstream_success_count": 0 if failed else 1, "input_tokens": 100, "output_tokens": 20,
                      "effective_cost": 0 if failed else .0001, "truncated": False,
                      "attempt_summaries": [{"number": 1, "started_at": started, "status_code": status if failed else 200,
                                             "outcome": "error" if failed else "success", "upstream": True}]})
    return {"items": items, "total": total, "offset": offset, "limit": limit}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--profile", choices=tuple(PROFILES), default="personal")
    parser.add_argument("--offset", type=int, default=0)
    parser.add_argument("--limit", type=int, default=20)
    parser.add_argument("--outcome", default="")
    args = parser.parse_args()
    try:
        result = build_fixture(args.profile)
        result["request_history"] = request_page(args.profile, args.offset, args.limit, args.outcome)
    except ValueError as error:
        parser.error(str(error))
    print(json.dumps(result, ensure_ascii=True, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
