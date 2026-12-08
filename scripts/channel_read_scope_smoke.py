"""R01 scope/read/mutation regressions against built UI and synthetic APIs only."""
import argparse
import copy
import hashlib
import json
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
import time
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright
from ui_refinement_smoke import RefinementData, Runner, StaticHandler
from personal_baseline_api import BaselineAPI
from personal_baseline_smoke import asset_identity, baseline_source_identity, command_output


class ScopeData(RefinementData):
    def __init__(self, case):
        super().__init__(case)
        self.case = case
        self.api = BaselineAPI("pagination")
        self.channels = self.api.fixture["channels"]
        for i, channel in enumerate(self.channels):
            channel["source"] = "manual" if i % 2 else "site_sync"
        self.sites = self.api.fixture["sites"]
        self.accounts = self.api.fixture["accounts"]
        self.tokens = self.api.tokens()
        self.inventory = self.api.fixture["models"]
        self.hold = False
        self.pending = []
        self.writes = []
        self.fail_writes = False
        self.hold_writes = False
        self.pending_writes = []

    def permits_mutation(self, request):
        return ("batch" in self.case and request.method == "POST"
                and urlsplit(request.url).path == "/admin/channels/batch-enabled")

    def channels_response(self, route, query, fail=False, frozen=None):
        time.sleep(.2)  # Explicit 200ms synthetic response latency.
        if fail:
            route.fulfill(status=503, content_type="application/json", body='{"success":false,"error":"synthetic_scope_read_failed"}')
            return
        channels = frozen if frozen is not None else self.channels
        rows = list(channels)
        status, source, sort = (query.get(key, [default])[0] for key, default in (("status", "all"), ("source", "all"), ("sort", "priority")))
        if status in ("enabled", "disabled"):
            rows = [row for row in rows if row["enabled"] == (status == "enabled")]
        if source != "all":
            rows = [row for row in rows if row["source"] == source]
        needle = query.get("search", [""])[0].casefold()
        if needle:
            rows = [row for row in rows if needle in row["name"].casefold()]
        if sort == "name":
            rows.sort(key=lambda row: row["name"])
        offset, limit = int(query.get("offset", [0])[0]), int(query.get("limit", [50])[0])
        route.fulfill(status=200, content_type="application/json", body=json.dumps({"success": True, "data": rows[offset:offset+limit],
            "count": len(rows), "enabled_count": sum(row["enabled"] for row in channels)}, ensure_ascii=False))

    def release(self, index=0, fail=False):
        route, query, frozen = self.pending.pop(index)
        self.channels_response(route, query, fail, frozen)

    def commit_write(self):
        _, payload = self.pending_writes[0]
        for channel in self.channels:
            if channel["id"] in payload["channel_ids"]:
                channel["enabled"] = payload["enabled"]

    def release_write(self):
        self.commit_write()
        route, _ = self.pending_writes.pop(0)
        self.fulfill(route, {})

    def route(self, route):
        path = urlsplit(route.request.url).path
        query = parse_qs(urlsplit(route.request.url).query)
        if path == "/admin/channels" and route.request.method == "GET":
            self.calls.append({"path": path, "query": query})
            if self.hold:
                self.pending.append((route, query, copy.deepcopy(self.channels)))
            else:
                self.channels_response(route, query)
            return
        if self.permits_mutation(route.request):
            payload = route.request.post_data_json
            self.writes.append(payload)
            if self.fail_writes:
                route.fulfill(status=503, content_type="application/json", body='{"success":false,"error":"synthetic_write_failed"}')
                return
            if self.hold_writes:
                self.pending_writes.append((route, payload))
                return
            for channel in self.channels:
                if channel["id"] in payload["channel_ids"]:
                    channel["enabled"] = payload["enabled"]
            self.fulfill(route, {})
            return
        if path in ("/admin/site-tasks", "/admin/announcements", "/admin/checkin-attempts"):
            self.fulfill(route, [], 0)
            return
        if path == "/admin/site-inventory":
            self.fulfill(route, {"sites": self.sites, "accounts": self.accounts, "latest_checkins": {}})
            return
        super().route(route)


def wait_pending(page, data, count=1):
    deadline = time.monotonic()+3
    while len(data.pending) < count and time.monotonic() < deadline:
        page.wait_for_timeout(10)
    if len(data.pending) < count:
        raise AssertionError("Expected a controlled pending read")


def all_rows(page):
    return page.locator(".channel-row")


def scope_change(kind):
    def check(page, data):
        rows = all_rows(page)
        expect(rows).to_have_count(50)
        rows.first.get_by_role("checkbox").check()
        data.hold = True
        if kind == "status":
            page.get_by_role("combobox", name="渠道状态", exact=True).select_option("disabled")
        elif kind == "source":
            page.get_by_role("combobox", name="渠道来源", exact=True).select_option("manual")
        elif kind == "search":
            page.get_by_role("textbox", name="搜索渠道名称", exact=True).fill("no-matching-channel")
        elif kind == "sort":
            page.get_by_role("combobox", name="渠道排序", exact=True).select_option("name")
        elif kind == "page":
            page.get_by_role("button", name="下一页", exact=True).click()
        elif kind == "size":
            page.get_by_role("combobox", name="每页 条").select_option("100")
        wait_pending(page, data)
        expect(rows).to_have_count(0)
        expect(page.locator(".content-state[role=status]")).to_contain_text("正在加载渠道")
        expect(page.get_by_role("checkbox", name="选择当前页全部渠道（0 条）", exact=True)).to_be_disabled()
        if kind in ("status", "source", "search"):
            expect(page.locator(".batch-toolbar")).to_have_count(0)
        else:
            expect(page.locator(".batch-toolbar")).to_contain_text("已选择 1 项")
            expect(page.locator(".batch-toolbar").get_by_role("button", name="禁用", exact=True)).to_be_disabled()
        data.hold = False
        data.release()
        expected = 24 if kind == "status" else 0 if kind == "search" else 100 if kind == "size" else 50
        expect(rows).to_have_count(expected)
        if kind == "page":
            expect(rows.first.locator(".channel-name small")).to_have_text("#3050")
        if kind == "status":
            expect(rows.first.get_by_role("button", name="启用 合成渠道 005", exact=True)).to_be_visible()
    return check


def search_draft(page, data):
    expect(all_rows(page)).to_have_count(50)
    all_rows(page).first.get_by_role("checkbox").check()
    data.hold = True
    page.get_by_role("textbox", name="搜索渠道名称", exact=True).fill("no-matching-channel")
    # Read the DOM directly before the debounce commits the network scope.
    assert all_rows(page).count() == 0, "Draft search still exposes old actionable rows"
    wait_pending(page, data)
    data.hold = False
    data.release()
    expect(all_rows(page)).to_have_count(0)


def failure_retry(page, data):
    expect(all_rows(page)).to_have_count(50)
    data.hold = True
    page.get_by_role("combobox", name="渠道状态", exact=True).select_option("disabled")
    wait_pending(page, data)
    data.release(fail=True)
    expect(all_rows(page)).to_have_count(0)
    expect(page.locator(".content-state--error")).to_contain_text("synthetic_scope_read_failed")
    data.hold = False
    page.get_by_role("button", name="重试", exact=True).click()
    expect(all_rows(page)).to_have_count(24)


def late_response(page, data):
    expect(all_rows(page)).to_have_count(50)
    data.hold = True
    page.get_by_role("combobox", name="渠道状态", exact=True).select_option("enabled")
    wait_pending(page, data)
    page.get_by_role("combobox", name="渠道状态", exact=True).select_option("disabled")
    wait_pending(page, data, 2)
    data.release(0)
    expect(all_rows(page)).to_have_count(0)
    data.release(0)
    expect(all_rows(page)).to_have_count(24)
    expect(all_rows(page).first.locator(".channel-name small")).to_have_text("#3004")


def refresh_failure(page, data):
    expect(all_rows(page)).to_have_count(50)
    data.hold = True
    page.get_by_role("button", name="刷新渠道", exact=True).click()
    wait_pending(page, data)
    expect(all_rows(page)).to_have_count(50)
    data.release(fail=True)
    expect(page.locator(".operation-notice--error")).to_contain_text("synthetic_scope_read_failed")
    expect(all_rows(page)).to_have_count(50)


def timeout_retry(page, data):
    expect(all_rows(page)).to_have_count(50)
    page.evaluate("""() => { const native=window.setTimeout; window.setTimeout=(fn,ms,...args)=>native(fn,ms===12000?600:ms,...args); }""")
    data.hold = True
    page.get_by_role("combobox", name="渠道状态", exact=True).select_option("disabled")
    wait_pending(page, data)
    expect(page.locator(".content-state--error")).to_contain_text("读取超过")
    expect(all_rows(page)).to_have_count(0)
    # The transport is still unresolved. Retry must start a fresh request.
    data.hold = False
    page.get_by_role("button", name="重试", exact=True).click()
    expect(all_rows(page)).to_have_count(24)
    data.release()
    expect(all_rows(page)).to_have_count(24)


def batch_selection(page, data):
    rows = all_rows(page)
    expect(rows).to_have_count(50)
    rows.first.get_by_role("checkbox").check()
    page.get_by_role("button", name="下一页", exact=True).click()
    expect(rows.first.locator(".channel-name small")).to_have_text("#3050")
    rows.first.get_by_role("checkbox").check()
    toolbar = page.locator(".batch-toolbar")
    expect(toolbar).to_contain_text("已选择 2 项")
    expect(toolbar).to_contain_text("当前页 1 项 · 另外 1 项")
    data.fail_writes = "failure" in data.case
    toolbar.get_by_role("button", name="禁用", exact=True).click()
    if data.fail_writes:
        expect(page.locator(".operation-notice--error")).to_contain_text("synthetic_write_failed")
        expect(toolbar).to_contain_text("已选择 2 项")
        assert all(c["enabled"] for c in data.channels if c["id"] in (3000, 3050))
    else:
        expect(page.locator(".operation-notice--success")).to_contain_text("已禁用 2 个渠道")
        expect(toolbar).to_have_count(0)
    assert data.writes == [{"channel_ids": [3000, 3050], "enabled": False}], data.writes


def wait_write(page, data):
    deadline = time.monotonic()+3
    while not data.pending_writes and time.monotonic()<deadline:
        page.wait_for_timeout(10)
    assert data.pending_writes, "Synthetic write was not started"


def write_scope(page, data):
    rows = all_rows(page)
    expect(rows).to_have_count(50)
    data.hold_writes = True
    rows.first.get_by_role("checkbox").check()
    page.locator(".batch-toolbar").get_by_role("button", name="禁用", exact=True).click()
    wait_write(page, data)
    late = data.case.endswith("late")
    data.hold = late
    page.get_by_role("combobox", name="渠道状态", exact=True).select_option("enabled")
    if late:
        wait_pending(page, data)
    else:
        expect(rows.first.locator(".channel-name small")).to_have_text("#3000")
        expect(page.locator(".channels-summary > span").first.locator("strong")).to_have_text("96")
    data.hold = True
    data.release_write()
    wait_pending(page, data, 2 if late else 1)
    expect(rows).to_have_count(0)
    data.hold = False
    data.release(1 if late else 0)
    expect(rows).to_have_count(50)
    expect(rows.first.locator(".channel-name small")).to_have_text("#3001")
    if late:
        data.release(0)
        expect(rows.first.locator(".channel-name small")).to_have_text("#3001")
    assert data.writes == [{"channel_ids": [3000], "enabled": False}]


def refresh_count(page, data):
    rows = all_rows(page)
    expect(rows).to_have_count(50)
    data.hold_writes = True
    rows.first.get_by_role("button", name="停用 合成渠道 001", exact=True).click()
    wait_write(page, data)
    data.commit_write()
    page.get_by_role("button", name="刷新渠道", exact=True).click()
    summary = page.locator(".channels-summary > span").nth(1).locator("strong")
    expect(summary).to_have_text("95")
    data.hold = True
    data.release_write()
    wait_pending(page, data)
    expect(summary).to_have_text("95")
    data.release(fail=True)
    expect(page.locator(".operation-notice--error")).to_contain_text("synthetic_scope_read_failed")
    expect(summary).to_have_text("95")


def unmount_recovery(page, data):
    expect(all_rows(page)).to_have_count(50)
    all_rows(page).first.get_by_role("checkbox").check()
    data.hold = True
    page.get_by_role("button", name="刷新渠道", exact=True).click()
    wait_pending(page, data)
    page.get_by_role("link", name="站点管理", exact=True).first.click()
    expect(page.get_by_role("heading", name="站点管理", exact=True)).to_be_visible()
    data.hold = False
    data.release()
    page.get_by_role("link", name="渠道分发", exact=True).first.click()
    expect(all_rows(page)).to_have_count(50)
    expect(page.locator(".batch-toolbar")).to_have_count(0)
    expect(page.locator(".content-state--error")).to_have_count(0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--case", action="append")
    args = parser.parse_args()
    specs = [(f"cross-{kind}", scope_change(kind), 1440) for kind in ("status", "source", "search", "sort", "page", "size")]
    specs += [("cross-status-mobile", scope_change("status"), 390), ("failure-retry", failure_retry, 1440),
              ("late-response", late_response, 1440), ("same-scope-refresh-failure", refresh_failure, 1440),
              ("timeout-retry", timeout_retry, 1440), ("search-draft", search_draft, 1440), ("batch-selection", batch_selection, 1440),
              ("batch-write-failure", batch_selection, 1440), ("batch-write-scope", write_scope, 1440),
              ("batch-write-scope-late", write_scope, 1440), ("batch-single-refresh-count", refresh_count, 1440),
              ("cross-source-1280", scope_change("source"), 1280), ("cross-page-1024", scope_change("page"), 1024),
              ("cross-status-dark", scope_change("status"), 1440), ("unmount-read-recovery", unmount_recovery, 1440)]
    if args.case:
        if set(args.case)-{spec[0] for spec in specs}:
            parser.error("unknown case")
        specs = [spec for spec in specs if spec[0] in args.case]
    args.output.mkdir(parents=True, exist_ok=False)
    server = ThreadingHTTPServer(("127.0.0.1", 0), partial(StaticHandler, root=args.root.resolve()))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    result = {"pass": False, "checks": [], "unexpected_events": [], "server_closed": False,
              "environment": {"source_commit": command_output(args.root, ["git", "-c", "safe.directory="+str(args.root.resolve()), "rev-parse", "HEAD"]),
                              "assets": asset_identity(args.root), "test_sources": baseline_source_identity(),
                              "product_sources": {name: hashlib.sha256((args.root/name).read_bytes()).hexdigest() for name in
                                  ("console/src/api.ts", "console/src/pages/ChannelsPage.tsx", "console/src/pages/channelReadSnapshot.ts")},
                              "network_simulated_latency_ms": 200, "database": "none; in-memory synthetic APIs", "timeout_test_clock_ms": 600}}
    deadline = time.monotonic()+300
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True, args=["--no-proxy-server", "--disable-background-networking"])
            try:
                class ScopeBrowser:
                    def new_context(self, **kwargs):
                        context = browser.new_context(**kwargs, service_workers="block")
                        if hasattr(context, "route_web_socket"):
                            def block(socket):
                                runner.events.append({"unexpected_websocket": socket.url})
                                socket.close(code=1000, reason="Synthetic scope harness blocks sockets")
                            context.route_web_socket("**/*", block)
                        return context
                runner = Runner(ScopeBrowser(), f"http://127.0.0.1:{server.server_port}", args.output, [], data_factory=ScopeData)
                for name, callback, width in specs:
                    if time.monotonic() > deadline:
                        raise TimeoutError("Scope regressions exceeded bounded 300s budget")
                    def checked(page, data):
                        try:
                            callback(page, data)
                        finally:
                            data.hold = False
                            while data.pending:
                                data.release()
                            while data.pending_writes:
                                data.release_write()
                    runner.case(name, checked, path="/channels", width=width, height=844 if width==390 else 900,
                                touch=width==390, theme="dark" if name.endswith("dark") else "light", wait_until="domcontentloaded")
                result.update(checks=runner.results, unexpected_events=runner.events)
            finally:
                browser.close()
    except Exception as error:
        result["fatal_error"] = f"{type(error).__name__}: {error}"
    finally:
        server.shutdown(); server.server_close(); thread.join(timeout=5)
        result["server_closed"] = not thread.is_alive()
    result["pass"] = len(result["checks"])==len(specs) and all(check["pass"] for check in result["checks"]) and not result["unexpected_events"] and not result.get("fatal_error") and result["server_closed"]
    (args.output/"result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps({"pass": result["pass"], "checks": len(result["checks"]), "failed": [c["case"] for c in result["checks"] if not c["pass"]], "server_closed": result["server_closed"]}))
    return 0 if result["pass"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
