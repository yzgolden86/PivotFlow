"""Capture and verify the upgraded model, statistics, and trend interfaces."""

import argparse
import json
import math
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright

import docs_screenshots as fixtures
from console_visual_regression import QuietHandler
from table_layout_ui_smoke import LayoutFixtures, QuietHTTPServer


ROOT = Path(__file__).resolve().parents[1]

BALANCE_VALUES = [120.4, 122.1, 121.8, 125.2, 125.2, 127.6, 126.9]

STATS = {
    "stats": [
        {
            "channel_id": 101,
            "channel_name": "星河主路由",
            "model": "gpt-5.4-sol",
            "success": 96,
            "error": 4,
            "total": 100,
            "avg_first_byte_time_seconds": 0.41,
            "avg_duration_seconds": 2.1,
            "peak_rpm": 18,
            "avg_rpm": 7.2,
            "total_input_tokens": 128_000,
            "total_output_tokens": 32_000,
            "total_cost": 1.28,
            "effective_cost": 1.15,
            "actual_cost_multiplier_min": 0.8,
            "actual_cost_multiplier_max": 1.2,
        },
        {
            "channel_id": 102,
            "channel_name": "远岚 Codex",
            "model": "claude-sonnet-4-6",
            "success": 78,
            "error": 2,
            "total": 80,
            "avg_first_byte_time_seconds": 0.34,
            "avg_duration_seconds": 1.8,
            "peak_rpm": 14,
            "avg_rpm": 5.4,
            "total_input_tokens": 92_000,
            "total_output_tokens": 24_000,
            "total_cost": 0.86,
            "effective_cost": 0.79,
            "actual_cost_multiplier_min": 0.9,
            "actual_cost_multiplier_max": 1,
        },
        {
            "channel_id": 103,
            "channel_name": "晨光容灾",
            "model": "gemini-3-pro",
            "success": 47,
            "error": 3,
            "total": 50,
            "avg_first_byte_time_seconds": 0.52,
            "avg_duration_seconds": 2.4,
            "peak_rpm": 9,
            "avg_rpm": 3.1,
            "total_input_tokens": 61_000,
            "total_output_tokens": 12_000,
            "total_cost": 0.42,
            "effective_cost": 0,
            "actual_cost_multiplier_min": 0,
            "actual_cost_multiplier_max": 0,
        },
    ],
    "duration_seconds": 86_400,
    "rpm_stats": {"peak_rpm": 24, "peak_qps": 0.4, "avg_rpm": 9.6, "avg_qps": 0.16, "recent_rpm": 12, "recent_qps": 0.2},
    "is_today": True,
    "balance_history": [
        {
            "day": f"2026-09-{day:02d}",
            "currency": "USD",
            "balance": balance,
            "accounts": 4,
            "updated_at": fixtures.NOW - (15 - day) * 86_400_000,
            "daily_delta": None if index == 0 else round(balance - BALANCE_VALUES[index - 1], 2),
            "known_accounts": 4,
            "compared_accounts": 0 if index == 0 else 4,
            "stale_accounts": 0,
            "compared_at": 0 if index == 0 else fixtures.NOW - (15 - day) * 86_400_000,
            "oldest_compared_at": 0 if index == 0 else fixtures.NOW - (15 - day) * 86_400_000,
            "comparison_status": "baseline" if index == 0 else "complete",
            "change_basis": "first_sample" if index == 0 else "previous_day",
            "scheduled_at": fixtures.NOW - (15 - day) * 86_400_000,
        }
        for index, (day, balance) in enumerate(zip(range(9, 16), BALANCE_VALUES))
    ],
    "balance_as_of_day": "2026-09-15",
    "balance_history_status": "ready",
    "balance_schedule": {"enabled": True, "time": "08:00", "timezone": "Asia/Shanghai", "interval_minutes": 1440},
}

MODEL_CHANNELS = [
    {**fixtures.CHANNELS[0], "site_account_id": 11, "models": [{"model": "gpt-5.4-sol"}]},
    {**fixtures.CHANNELS[1], "site_account_id": 21, "models": [{"model": "claude-sonnet-4-6"}]},
    {**fixtures.CHANNELS[2], "site_account_id": 31, "models": [{"model": "gemini-3-pro"}]},
]

ANALYTICS_SITE_MODELS = [
    {
        "site_account_id": 11,
        "model": "gpt-5.4-sol",
        "route_type": "openai_response",
        "source": "site_discovery",
        "disabled": False,
        "stale": False,
        "last_seen_at": fixtures.NOW,
        "created_at": fixtures.NOW - 86_400_000,
        "updated_at": fixtures.NOW,
    },
    {
        "site_account_id": 21,
        "model": "claude-sonnet-4-6",
        "route_type": "anthropic",
        "source": "site_discovery",
        "disabled": False,
        "stale": False,
        "last_seen_at": fixtures.NOW,
        "created_at": fixtures.NOW - 86_400_000,
        "updated_at": fixtures.NOW,
    },
    {
        "site_account_id": 31,
        "model": "gemini-3-pro",
        "route_type": "gemini",
        "source": "site_discovery",
        "disabled": False,
        "stale": False,
        "last_seen_at": fixtures.NOW,
        "created_at": fixtures.NOW - 86_400_000,
        "updated_at": fixtures.NOW,
    },
]

SITE_CHANNEL_BINDINGS = [{
    "id": 1,
    "site_account_id": 11,
    "projection_key": "site:11:primary",
    "channel_id": 101,
    "pricing_group": "vip",
    "ownership": "projected",
    "status": "active",
    "last_sync_status": "success",
    "created_at": fixtures.NOW,
    "updated_at": fixtures.NOW,
}]

SITE_PRICING = {
    "site_id": 1,
    "available": True,
    "group_ratio": {"default": 1, "vip": .8},
    "models": [{
        "model": "gpt-5.4-sol",
        "quota_type": 0,
        "per_call_price": 0,
        "model_ratio": 1.25,
        "completion_ratio": 4,
        "cache_ratio": .1,
        "cache_creation_ratio": 1.25,
        "groups": ["vip"],
        "input_price": 2.5,
        "output_price": 10,
        "cache_read_price": .25,
        "cache_write_price": 3.125,
    }],
}


class AnalyticsFixtures(LayoutFixtures):
    @staticmethod
    def respond(route, data):
        route.fulfill(status=200, content_type="application/json", body=json.dumps({"success": True, "data": data}, ensure_ascii=False))

    def route(self, route):
        path = urlparse(route.request.url).path
        if path == "/admin/channels":
            self.respond(route, MODEL_CHANNELS)
            return
        if path == "/admin/site-channel-bindings":
            self.respond(route, SITE_CHANNEL_BINDINGS)
            return
        if path == "/admin/site-pricing":
            self.respond(route, SITE_PRICING)
            return
        if path == "/admin/site-models":
            self.respond(route, ANALYTICS_SITE_MODELS)
            return
        if path == "/admin/stats":
            self.respond(route, STATS)
            return
        if path == "/admin/stats/filter-options":
            self.respond(route, {"channel_names": [item["channel_name"] for item in STATS["stats"]], "models": [item["model"] for item in STATS["stats"]]})
            return
        if path == "/admin/metrics":
            self.respond(route, [
                {"ts": f"2026-09-15T{hour:02d}:00:00+08:00", "success": 4 + hour % 3, "error": hour % 2,
                 "input_tokens": 12000 + hour * 300, "output_tokens": 2400 + hour * 80,
                 "effective_cost": round(0.01 + hour * .002, 4)}
                for hour in range(24)
            ])
            return
        if path == "/admin/dashboard":
            total_cost = sum(item["total_cost"] for item in STATS["stats"])
            effective_cost = sum(item["effective_cost"] for item in STATS["stats"])
            self.respond(route, {
                "range": "today",
                "starts_at": 0,
                "ends_at": 0,
                "generated_at": 0,
                "totals": {
                    "requests": sum(item["total"] for item in STATS["stats"]),
                    "success": sum(item["success"] for item in STATS["stats"]),
                    "errors": sum(item["error"] for item in STATS["stats"]),
                    "input_tokens": sum(item["total_input_tokens"] for item in STATS["stats"]),
                    "output_tokens": sum(item["total_output_tokens"] for item in STATS["stats"]),
                    "cache_read_tokens": 0,
                    "cache_creation_tokens": 0,
                    "cost": total_cost,
                    "effective_cost": effective_cost,
                },
                "balances": [],
                "model_usage": [],
                "site_usage": [],
                "client_usage": [],
                "trend": [
                    {"ts": f"2026-09-15T{hour:02d}:00:00+08:00", "success": 4 + hour % 3, "error": hour % 2,
                     "effective_cost": round(0.01 + hour * .002, 4), "input_tokens": 12000 + hour * 300,
                     "output_tokens": 2400 + hour * 80}
                    for hour in range(24)
                ],
                "unread_notices": 0,
                "site_count": 3,
                "enabled_sites": 3,
                "account_count": 3,
                "healthy_accounts": 3,
                "channel_count": 3,
                "enabled_channels": 3,
            })
            return
        super().route(route)


def open_page(browser, base, route):
    context = browser.new_context(viewport={"width": 1510, "height": 950}, locale="zh-CN", timezone_id="Asia/Shanghai", reduced_motion="reduce")
    context.add_init_script("localStorage.setItem('pivotflow_token','ui-test-only');localStorage.setItem('pivotflow_web_role','admin');")
    data = AnalyticsFixtures()
    context.route("**/admin/**", data.route)
    context.route("**/dashboard/**", data.route)
    page = context.new_page()
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(f"{base}/web/console/#/{route}", wait_until="networkidle")
    return context, page, errors


def assert_no_overflow(page, selector):
    result = page.evaluate(
        """selector => Array.from(document.querySelectorAll(selector)).map(element => ({
            text: element.textContent.trim(),
            clientWidth: element.clientWidth,
            scrollWidth: element.scrollWidth
        })).filter(item => item.scrollWidth > item.clientWidth + 1)""",
        selector,
    )
    assert not result, result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, default=ROOT / ".tmp-analytics-ui")
    parser.add_argument("--static-root", type=Path, default=ROOT, help="Root directory that contains web/console")
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer(("127.0.0.1", 0), partial(QuietHandler, directory=str(args.static_root.resolve())))
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    captures = []
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True)
            base = f"http://127.0.0.1:{server.server_port}"

            context, page, errors = open_page(browser, base, "models")
            try:
                expect(page.locator("main h1")).to_contain_text("模型列表")
                expect(page.locator(".model-card").first).to_be_visible()
                expect(page.locator(".model-vendor").first).to_be_visible()
                expect(page.locator(".model-vendor-tabs").first).to_be_visible()
                expect(page.locator(".model-vendor-tab").first).to_be_visible()
                assert page.locator(".model-vendor-tab").count() >= 4
                expect(page.locator(".model-vendor-tab", has_text="Claude")).to_be_visible()
                expect(page.locator(".model-vendor-tab", has_text="Gemini")).to_be_visible()
                priced_card = page.locator(".model-card").filter(has_text="gpt-5.4-sol")
                pricing_strip = priced_card.locator(".model-pricing-strip")
                expect(pricing_strip).to_be_visible()
                expect(page.locator(".model-card > header button").first).to_be_visible()
                expect(pricing_strip).to_contain_text("输入")
                expect(pricing_strip).to_contain_text("$2.00/M")
                expect(pricing_strip).to_contain_text("$8.00/M")
                page.locator(".model-vendor-tab", has_text="OpenAI").click()
                expect(page.locator(".model-card")).to_have_count(1)
                page.locator(".model-vendor-tab", has_text="Claude").click()
                expect(page.locator(".model-card")).to_have_count(1)
                page.locator(".model-vendor-tab", has_text="全部").click()
                expect(page.locator(".model-card")).to_have_count(3)
                page.locator('.model-layout-toggle button[title="列表视图"]').click()
                priced_line = page.locator(".model-price-line").filter(has_text="$2.00/M")
                expect(priced_line).to_be_visible()
                expect(priced_line).to_contain_text("输入 $2.00/M")
                expect(priced_line).to_contain_text("输出 $8.00/M")
                expect(priced_line).to_contain_text("倍率 1.25×/4×")
                assert_no_overflow(page, ".model-vendor-tab, .model-card > header strong, .model-card > header code, .model-card-meta dd, .model-pricing-strip strong, .model-card > footer span, .model-price-line")
                assert not errors, errors
                page.screenshot(path=str(args.out / "models.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "models.png").resolve()))
            finally:
                context.close()

            context, page, errors = open_page(browser, base, "stats")
            try:
                expect(page.locator("main h1")).to_contain_text("数据面板")
                # 渠道用量 / 模型用量默认饼图，条形列表是切换视图。
                expect(page.locator(".stats-distribution-pie").first).to_be_visible()
                assert page.locator(".stats-distribution-pie").count() == 2
                assert page.locator(".stats-distribution-list").count() == 0
                assert page.locator(".stats-distribution-slice").count() >= 6
                # 切片必须是圆弧路径：整圆加 dash 切段会在接缝处被浏览器裁出白色缺口。
                assert page.locator("path.stats-distribution-slice").count() == page.locator(".stats-distribution-slice").count()
                assert page.locator(".stats-distribution-slice[stroke-dasharray]").count() == 0
                legend_item = page.locator(".stats-distribution-legend li").first
                expect(legend_item).to_be_visible()
                legend_label = legend_item.locator("span").first.inner_text()
                assert legend_label.strip(), legend_label
                legend_item.hover()
                # 悬停图例要让环形图对应分段高亮，并在圆心显示该分段的数值与占比。
                expect(page.locator(".stats-distribution-center strong").first).to_have_text(legend_label)
                assert "is-active" in (page.locator(".stats-distribution-slice").first.get_attribute("class") or "")
                assert "is-active" in (legend_item.get_attribute("class") or "")
                # 切片本身也要能悬停：环形图的有效命中区是描边环身，圆心在空心处，
                # 所以按元素包围盒悬停会落空，这里按圆环几何取第一段切片上的点。
                page.mouse.move(0, 0)
                expect(page.locator(".stats-distribution-center strong").first).to_have_text("合计")
                donut = page.locator(".stats-distribution-donut").first.bounding_box()
                angle = math.radians(20)
                radius = donut["width"] * 0.33
                page.mouse.move(
                    donut["x"] + donut["width"] / 2 + radius * math.sin(angle),
                    donut["y"] + donut["height"] / 2 - radius * math.cos(angle),
                )
                expect(page.locator(".stats-distribution-center strong").first).to_have_text(legend_label)
                assert "is-active" in (page.locator(".stats-distribution-slice").first.get_attribute("class") or "")
                assert_no_overflow(page, ".stats-distribution-legend span, .stats-distribution-legend b, .stats-distribution-legend em, .stats-distribution-center strong")
                balance_panel = page.locator(".balance-history-lines")
                expect(balance_panel).to_be_visible()
                expect(balance_panel.locator(".balance-history-line-plot")).to_be_visible()
                expect(balance_panel.locator("path.balance-history-line").first).to_be_visible()
                assert balance_panel.locator("path.balance-history-line").count() >= 1
                assert balance_panel.locator(".balance-history-hit[data-day]").count() == 14
                page.locator('.balance-history-hit[data-day="2026-09-12"]').hover()
                tooltip = balance_panel.locator(".balance-history-readout")
                expect(tooltip).to_be_visible()
                expect(tooltip).to_contain_text("USD")
                expect(tooltip).to_contain_text("实际采样")
                cell_box = page.locator('.balance-history-hit[data-day="2026-09-12"]').bounding_box()
                tooltip_box = tooltip.bounding_box()
                assert cell_box and tooltip_box
                cell_center = cell_box["x"] + cell_box["width"] / 2
                tooltip_center = tooltip_box["x"] + tooltip_box["width"] / 2
                assert abs(cell_center - tooltip_center) <= 12, {"cell": cell_box, "tooltip": tooltip_box}
                # 明细默认折叠，避免与上方分布图重复；展开后再检查表头和行。
                expect(page.locator(".stats-records")).to_have_count(0)
                page.locator(".stats-records-toggle").click()
                expect(page.locator(".stats-records-toggle")).to_have_attribute("aria-expanded", "true")
                expect(page.locator(".stats-records .record-row").first).to_be_visible()
                assert not errors, errors
                page.screenshot(path=str(args.out / "stats.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "stats.png").resolve()))
                # 切到条形列表：两个面板各自独立切换，切完还能切回饼图。
                page.locator('.stats-distribution-toggle button[title="条形列表"]').first.click()
                expect(page.locator(".stats-distribution-list > div").first).to_be_visible()
                assert page.locator(".stats-distribution-list").count() == 1
                assert page.locator(".stats-distribution-pie").count() == 1
                assert_no_overflow(page, ".stats-distribution-list strong, .stats-distribution-list > div > span:last-child")
                page.locator('.stats-distribution-toggle button[title="条形列表"]').nth(1).click()
                assert page.locator(".stats-distribution-list").count() == 2
                page.screenshot(path=str(args.out / "stats-distribution-list.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "stats-distribution-list.png").resolve()))
                page.locator('.stats-distribution-toggle button[title="占比饼图"]').first.click()
                expect(page.locator(".stats-distribution-pie").first).to_be_visible()
                assert page.locator(".stats-distribution-list").count() == 1
            finally:
                context.close()

            context, page, errors = open_page(browser, base, "stats")
            try:
                expect(page.locator("main h1")).to_contain_text("数据面板")
                expect(page.locator(".combined-trend-chart").first).to_be_visible()
                expect(page.locator(".combined-trend-legend > span").first).to_be_visible()
                expect(page.locator(".combined-trend-curve").first).to_be_visible()
                assert page.locator(".combined-trend-curve").count() == 1
                curve_path = page.locator(".combined-trend-curve").first.get_attribute("d") or ""
                assert "C " in curve_path and " L " not in curve_path, curve_path
                assert "NaN" not in curve_path and "Infinity" not in curve_path, curve_path[:200]
                assert curve_path.count("C ") == 23, curve_path.count("C ")
                # 曲线应明显圆润：相邻三次贝塞尔之间不存在共线折角，
                # 用相邻切向量夹角做粗略校验，避免退回折线观感。
                tangent_angles = page.evaluate(
                    """() => {
                      const path = document.querySelector('.combined-trend-curve')
                      const length = path.getTotalLength()
                      const points = Array.from({ length: 240 }, (_, index) => path.getPointAtLength(length * index / 239))
                      const angles = []
                      for (let index = 2; index < points.length; index += 1) {
                        const a = Math.atan2(points[index - 1].y - points[index - 2].y, points[index - 1].x - points[index - 2].x)
                        const b = Math.atan2(points[index].y - points[index - 1].y, points[index].x - points[index - 1].x)
                        let delta = Math.abs(b - a)
                        if (delta > Math.PI) delta = Math.PI * 2 - delta
                        angles.push(delta)
                      }
                      return angles
                    }"""
                )
                assert max(tangent_angles) < .25, max(tangent_angles)
                assert page.locator(".combined-trend-bar").count() == 0
                metric_buttons = page.locator(".trend-metric-toggle button")
                assert metric_buttons.count() == 3
                expect(metric_buttons.nth(0)).to_have_attribute("aria-pressed", "true")
                assert page.locator(".trend-area").count() == 0
                assert not errors, errors
                page.screenshot(path=str(args.out / "trend-curve.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "trend-curve.png").resolve()))
                hover_count = page.locator(".combined-trend-hover-column").count()
                page.locator(".combined-trend-hover-column").nth(min(2, hover_count - 1)).hover()
                curve_tooltip = page.locator(".combined-trend-tooltip")
                expect(curve_tooltip).to_be_visible()
                expect(curve_tooltip).to_contain_text("请求量")
                page.screenshot(path=str(args.out / "trend-curve-hover.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "trend-curve-hover.png").resolve()))
                metric_buttons.nth(1).click()
                expect(metric_buttons.nth(1)).to_have_attribute("aria-pressed", "true")
                expect(page.locator(".combined-trend-chart--tokens")).to_be_visible()
                metric_buttons.nth(2).click()
                expect(metric_buttons.nth(2)).to_have_attribute("aria-pressed", "true")
                expect(page.locator(".combined-trend-chart--cost")).to_be_visible()
                metric_buttons.nth(0).click()
                expect(page.locator(".combined-trend-chart--requests")).to_be_visible()
                page.get_by_role("button", name="柱状视图").click()
                expect(page.locator(".combined-trend-bar").first).to_be_visible()
                assert page.locator(".combined-trend-bar").count() >= 3
                bucket_count = page.locator(".combined-trend-bucket").count()
                page.locator(".combined-trend-bucket").nth(min(2, bucket_count - 1)).hover()
                tooltip = page.locator(".combined-trend-tooltip")
                expect(tooltip).to_be_visible()
                expect(tooltip).to_contain_text("请求量")
                assert_no_overflow(page, ".combined-trend-legend > span, .combined-trend-axis span, .data-dashboard-sampling")
                assert not errors, errors
                page.screenshot(path=str(args.out / "trend-hover.png"), full_page=True, animations="disabled")
                captures.append(str((args.out / "trend-hover.png").resolve()))
            finally:
                context.close()
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)

    (args.out / "report.json").write_text(json.dumps({"passed": True, "captures": captures}, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps({"passed": True, "captures": len(captures), "output": str(args.out.resolve())}, ensure_ascii=False))


if __name__ == "__main__":
    main()
