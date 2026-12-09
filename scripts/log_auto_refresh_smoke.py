"""Built-console log polling regression; loopback assets and synthetic GET APIs only."""
import argparse
import copy
import hashlib
import json
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright
from local_read_isolation_smoke import IsolationData
from model_routes_smoke import request_trace, history_stats
from personal_baseline_smoke import asset_identity, command_output
from ui_refinement_smoke import Runner, StaticHandler

PATHS = {"list": "/admin/request-traces", "summary": "/admin/request-traces/stats", "settings": "/admin/settings"}


class PollingData(IsolationData):
    def __init__(self, case):
        super().__init__(case)
        self.interval = "0" if case == "disabled" else "2" if case == "configured-interval" else "1"
        self.revision = 1
        self.reads = []
        self.pending_reads = []
        self.blocked = set()
        self.failed = set()
        self.details = 0
        if case == "settings-failure": self.failed.add("settings")
        if case == "settings-slow": self.blocked.add("settings")
        if case.startswith("initial-failure-"): self.failed.add(case.rsplit("-", 1)[-1])
        if case.startswith("initial-slow-"): self.blocked.add(case.rsplit("-", 1)[-1])

    def value(self, dependency, query):
        if dependency == "settings":
            return [{"key": "auto_refresh_interval_seconds", "value": self.interval}], None
        return super().value(dependency, query)

    def items(self, query):
        items = []
        for number in range(1, 45 + self.revision):
            item = request_trace(number)
            item["model"] = query.get("model", [f"poll-v{self.revision}"])[0]
            items.append(item)
        if query.get("outcome"):
            items = [item for item in items if item["outcome"] == query["outcome"][0]]
        return items

    def respond_read(self, entry, fail=None):
        route, dependency, payload, count = entry
        should_fail = dependency in self.failed if fail is None else fail
        if should_fail:
            route.fulfill(status=503, content_type="application/json", body=json.dumps({"success": False, "error": f"synthetic_{dependency}_unavailable"}))
        else:
            self.fulfill(route, payload, count)

    def release(self, dependency, fail=None):
        index = next(i for i, entry in enumerate(self.pending_reads) if entry[1] == dependency)
        self.respond_read(self.pending_reads.pop(index), fail)

    def count(self, dependency):
        return sum(item["dependency"] == dependency for item in self.reads)

    def route(self, route):
        parsed = urlsplit(route.request.url)
        dependency = next((key for key, path in PATHS.items() if path == parsed.path), None)
        if dependency:
            query = parse_qs(parsed.query)
            self.reads.append({"dependency": dependency, "query": query, "revision": self.revision})
            if dependency == "settings": payload, count = self.value("settings", query)
            else:
                items = self.items(query)
                offset, limit = int(query.get("offset", ["0"])[0]), int(query.get("limit", ["20"])[0])
                payload, count = (items[offset:offset + limit], len(items)) if dependency == "list" else (history_stats(items), None)
            entry = (route, dependency, copy.deepcopy(payload), count)
            if dependency in self.blocked: self.pending_reads.append(entry)
            else: self.respond_read(entry)
            return
        if parsed.path.startswith("/admin/request-traces/"):
            self.details += 1
        super().route(route)


def until(page, predicate, label, timeout=5):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate(): return
        page.wait_for_timeout(25)
    raise AssertionError(label)


def ready(page):
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v1")
    expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("45")


def automatic(page, data):
    ready(page)
    initial = data.count("list")
    data.revision = 2
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=3500)
    expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")
    assert data.count("list") > initial, "no automatic list GET"
    expect(page.get_by_role("button", name="刷新完整请求", exact=True)).to_have_attribute("title", "已启用自动刷新：每 1 秒")


def disabled(page, data):
    ready(page)
    counts = (data.count("list"), data.count("summary"))
    data.revision = 2
    page.wait_for_timeout(2300)
    assert counts == (data.count("list"), data.count("summary")), "disabled setting still polled"
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v1")
    page.get_by_role("button", name="刷新完整请求", exact=True).click()
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
    expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")


def configured_interval(page, data):
    ready(page)
    counts = (data.count("list"), data.count("summary"))
    data.revision = 2
    page.wait_for_timeout(1100)
    assert counts == (data.count("list"), data.count("summary")), "ignored configured 2-second interval"
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=2400)
    expect(page.get_by_role("button", name="刷新完整请求", exact=True)).to_have_attribute("title", "已启用自动刷新：每 2 秒")


def settings_problem(page, data):
    ready(page)
    if data.case == "settings-failure":
        expect(page.get_by_role("button", name="重试自动刷新设置", exact=True)).to_be_visible()
        data.revision = 2
        page.get_by_role("button", name="刷新完整请求", exact=True).click()
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
        data.failed.clear()
        page.get_by_role("button", name="重试自动刷新设置", exact=True).click()
        data.revision = 3
    else:
        assert data.pending_reads, "settings request not held"
        data.blocked.clear()
        data.release("settings")
        data.revision = 2
    expect(page.locator(".request-ledger-row").first).to_contain_text(f"poll-v{data.revision}", timeout=3500)


def visibility(page, data):
    ready(page)
    page.evaluate("Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => window.__pollVisibility || 'visible'})")
    page.evaluate("window.__pollVisibility='hidden';document.dispatchEvent(new Event('visibilitychange'))")
    counts = (data.count("list"), data.count("summary"))
    data.revision = 2
    page.wait_for_timeout(2300)
    assert counts == (data.count("list"), data.count("summary")), "hidden tab kept polling"
    page.evaluate("window.__pollVisibility='visible';document.dispatchEvent(new Event('visibilitychange'))")
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=900)


def slow(dependency):
    def check(page, data):
        ready(page)
        data.blocked.add(dependency)
        data.revision = 2
        until(page, lambda: any(item[1] == dependency for item in data.pending_reads), "automatic slow read never started")
        count = data.count(dependency)
        other = "summary" if dependency == "list" else "list"
        other_count = data.count(other)
        page.wait_for_timeout(2300)
        assert data.count(dependency) == count, "polling overlapped or cancelled a slow read"
        assert data.count(other) > other_count, "slow dependency blocked independent region"
        data.blocked.clear(); data.release(dependency)
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
        expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")
    return check


def failure(dependency):
    def check(page, data):
        ready(page)
        data.failed.add(dependency); data.revision = 2
        label = "列表刷新失败" if dependency == "list" else "请求汇总读取失败"
        expect(page.get_by_role("alert").filter(has_text=label)).to_be_visible(timeout=3500)
        if dependency == "list": expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v1")
        else: expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
        data.failed.clear()
        expect(page.get_by_role("alert").filter(has_text=label)).to_have_count(0, timeout=3500)
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
        expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")
    return check


def detail_pause(page, data):
    ready(page)
    page.locator(".request-ledger-row").first.click()
    expect(page.get_by_role("dialog")).to_be_visible()
    counts = (data.count("list"), data.count("summary"))
    details = data.details
    data.revision = 2
    page.wait_for_timeout(2300)
    assert counts == (data.count("list"), data.count("summary")), "detail dialog did not pause polling"
    assert data.details == details, "poll refreshed immutable request detail"
    page.get_by_role("dialog").get_by_role("button", name="关闭弹窗", exact=True).click()
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=3500)


def preserve_scope(page, data):
    ready(page)
    page.get_by_role("combobox", name="完整请求时间范围", exact=True).select_option("this_week")
    page.get_by_role("button", name="下一页", exact=True).click()
    expect(page.locator(".pagination")).to_contain_text("2")
    page.get_by_role("textbox", name="精确请求模型", exact=True).fill("unsubmitted-model-draft")
    url = page.url
    data.revision = 2
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=3500)
    assert page.url == url, "automatic refresh changed scope URL"
    expect(page.get_by_role("textbox", name="精确请求模型", exact=True)).to_have_value("unsubmitted-model-draft")
    latest = [entry for entry in data.reads if entry["dependency"] == "list"][-1]["query"]
    assert latest["range"] == ["this_week"] and latest["offset"] == ["20"], latest


def late_scope(page, data):
    ready(page)
    data.blocked.add("list")
    until(page, lambda: any(item[1] == "list" for item in data.pending_reads), "automatic list not held")
    data.blocked.clear(); data.revision = 2
    page.get_by_role("combobox", name="完整请求时间范围", exact=True).select_option("this_month")
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
    data.release("list", fail=data.case == "late-error")
    page.wait_for_timeout(200)
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
    expect(page.get_by_role("alert").filter(has_text="列表刷新失败")).to_have_count(0)


def manual_race(page, data):
    ready(page)
    data.blocked.add("summary")
    until(page, lambda: any(item[1] == "summary" for item in data.pending_reads), "automatic summary not held")
    data.revision = 2; data.blocked.clear()
    page.get_by_role("button", name="刷新完整请求", exact=True).click()
    expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")
    data.release("summary")
    page.wait_for_timeout(200)
    expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")


def unmount(page, data):
    ready(page)
    data.blocked.update(["list", "summary"])
    until(page, lambda: len(data.pending_reads) == 2, "poll reads not held")
    page.evaluate("location.hash='#/logs?view=active'")
    expect(page.get_by_role("tab", name="进行中", exact=True)).to_have_attribute("aria-selected", "true")
    counts = (data.count("list"), data.count("summary"))
    data.blocked.clear()
    while data.pending_reads: data.release(data.pending_reads[0][1])
    page.wait_for_timeout(2300)
    assert counts == (data.count("list"), data.count("summary")), "unmounted list kept polling"
    data.revision = 2
    page.get_by_role("tab", name="完整请求", exact=True).click()
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
    page.reload(wait_until="networkidle")
    data.revision = 3
    expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v3", timeout=3500)


def timeout_recovery(dependency):
    def check(page, data):
        ready(page)
        data.blocked.add(dependency)
        until(page, lambda: any(item[1] == dependency for item in data.pending_reads), "poll read not held")
        # Use the real 12-second deadline; polling must not reset it every second.
        expect(page.get_by_role("alert").filter(has_text="读取超过 12 秒")).to_be_visible(timeout=14000)
        data.blocked.clear(); data.revision = 2
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=3500)
        expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46", timeout=3500)
        while data.pending_reads: data.release(data.pending_reads[0][1])
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2")
        expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46")
    return check


def initial_problem(dependency, mode):
    def check(page, data):
        until(page, lambda: data.count(dependency) > 0, "initial faulty dependency not read")
        other = "summary" if dependency == "list" else "list"
        if dependency == "list":
            expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("45")
        else:
            expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v1")
        if mode == "failure":
            expect(page.get_by_role("alert").filter(has_text=f"synthetic_{dependency}_unavailable")).to_be_visible()
        else:
            assert any(entry[1] == dependency for entry in data.pending_reads), "initial slow response was not held"
            expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("—" if dependency == "summary" else "45")
        count = data.count(dependency)
        other_count = data.count(other)
        data.revision = 2
        until(page, lambda: data.count(other) > other_count, "initial fault blocked healthy region polling")
        if mode == "slow":
            assert data.count(dependency) == count, "initial slow read restarted by polling"
            data.blocked.clear(); data.release(dependency)
        else: data.failed.clear()
        expect(page.locator(".request-ledger-row").first).to_contain_text("poll-v2", timeout=3500)
        expect(page.locator(".request-stat-card").first.locator("strong")).to_have_text("46", timeout=3500)
        expect(page.get_by_role("alert").filter(has_text=f"synthetic_{dependency}_unavailable")).to_have_count(0)
    return check


def other_view(view):
    def check(page, data):
        until(page, lambda: any(entry["dependency"] == view for entry in data.requests), "initial view GET missing")
        count = sum(entry["dependency"] == view for entry in data.requests)
        until(page, lambda: sum(entry["dependency"] == view for entry in data.requests) > count, "existing log view stopped polling", timeout=3.5)
        assert data.count("list") == 0 and data.count("summary") == 0, "inactive complete request view read"
    return check


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--case", action="append")
    args = parser.parse_args()
    specs = [("automatic", automatic, 1440), ("configured-interval", configured_interval, 1440), ("disabled", disabled, 1440),
        ("settings-failure", settings_problem, 1440), ("settings-slow", settings_problem, 1440), ("visibility", visibility, 1440),
        ("slow-list", slow("list"), 1440), ("slow-summary", slow("summary"), 1440),
        ("list-failure", failure("list"), 1440), ("summary-failure", failure("summary"), 1440),
        ("detail-pause", detail_pause, 1440), ("scope-preserved", preserve_scope, 1440),
        ("late-success", late_scope, 1440), ("late-error", late_scope, 1440), ("manual-race", manual_race, 1440),
        ("unmount-reload", unmount, 1440), ("timeout-recovery", timeout_recovery("list"), 1440), ("summary-timeout-recovery", timeout_recovery("summary"), 1440),
        ("history-polling", other_view("logs"), 1440), ("active-polling", other_view("active"), 1440),
        ("automatic-1280", automatic, 1280), ("automatic-1024", automatic, 1024),
        ("automatic-mobile", automatic, 390), ("automatic-dark", automatic, 1440)]
    specs += [(f"initial-{mode}-{dep}", initial_problem(dep, mode), 1440) for mode in ("failure", "slow") for dep in ("list", "summary")]
    if args.case:
        if set(args.case) - {s[0] for s in specs}: parser.error("unknown case")
        specs = [s for s in specs if s[0] in args.case]
    args.output.mkdir(parents=True, exist_ok=False)
    server = ThreadingHTTPServer(("127.0.0.1", 0), partial(StaticHandler, root=args.root.resolve()))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True); thread.start()
    result = {"pass": False, "checks": [], "unexpected_events": [], "server_closed": False, "environment": {
        "source_commit": command_output(args.root, ["git", "rev-parse", "HEAD"]), "assets": asset_identity(args.root),
        "test_source_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        "source_sha256": {p: hashlib.sha256((args.root / p).read_bytes()).hexdigest() for p in ["console/src/pages/LogsPage.tsx", "console/src/pages/RequestHistoryView.tsx"]},
        "network": "loopback static assets + intercepted synthetic GET APIs; no live upstream or secrets",
        "clock": "real browser clock; real 12-second deadline in timeout case"}}
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(headless=True, args=["--no-proxy-server", "--disable-background-networking"])
            try:
                runner = Runner(browser, f"http://127.0.0.1:{server.server_port}", args.output, [], data_factory=PollingData)
                for name, callback, width in specs:
                    path = "/logs?view=history" if name == "history-polling" else "/logs?view=active" if name == "active-polling" else "/logs?view=requests"
                    def checked(page, data):
                        try: callback(page, data)
                        finally: result.setdefault("reads", {})[data.case] = {"complete": data.reads, "other": data.requests}
                    runner.case(name, checked, path=path, width=width, height=844 if width == 390 else 900,
                        touch=width == 390, theme="dark" if name.endswith("dark") else "light", wait_until="domcontentloaded")
                result.update(checks=runner.results, unexpected_events=runner.events)
            finally: browser.close()
    except Exception as error: result["fatal_error"] = f"{type(error).__name__}: {error}"
    finally:
        server.shutdown(); server.server_close(); thread.join(timeout=5); result["server_closed"] = not thread.is_alive()
    result["pass"] = len(result["checks"]) == len(specs) and all(c["pass"] for c in result["checks"]) and not result["unexpected_events"] and not result.get("fatal_error") and result["server_closed"]
    (args.output / "result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps({"pass": result["pass"], "checks": len(result["checks"]), "failed": [c["case"] for c in result["checks"] if not c["pass"]], "server_closed": result["server_closed"]}))
    return 0 if result["pass"] else 1


if __name__ == "__main__": raise SystemExit(main())
