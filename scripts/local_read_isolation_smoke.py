"""R02 independent bounded reads against built console and synthetic APIs only."""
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
from ui_refinement_smoke import RefinementData, Runner, StaticHandler
from personal_baseline_api import BaselineAPI
from personal_baseline_data import AS_OF
from personal_baseline_smoke import asset_identity, baseline_source_identity, command_output
import docs_screenshots as fixtures

PATHS = {"stats": "/admin/stats", "options": "/admin/stats/filter-options", "dashboard": "/admin/dashboard",
         "trend": "/admin/metrics", "logs": "/admin/logs", "bootstrap": "/admin/logs/bootstrap",
         "settings": "/admin/settings", "inventory": "/admin/site-inventory", "attempts": "/admin/checkin-attempts",
         "active": "/admin/active-requests", "debug": "/admin/active-requests/701/debug-log"}
RETRY = {"stats": "重试统计数据", "options": "重试筛选选项", "dashboard": "重试数据汇总", "trend": "重试用量走势",
         "logs": "重试上游日志", "bootstrap": "重试日志筛选选项", "settings": "重试自动刷新设置",
         "inventory": "重试签到账号", "attempts": "重试签到记录", "active": "重试活动请求", "debug": "重试调试快照"}


class IsolationData(RefinementData):
    def __init__(self, case):
        super().__init__(case)
        f = BaselineAPI("single").fixture
        self.sites, self.accounts = f["sites"], f["accounts"]
        self.sites[0]["checkin_method"] = "api"
        self.settings = [{"key": "auto_refresh_interval_seconds", "value": "0"}]
        self.failures, self.holds, self.pending = set(), set(), []
        self.requests = []
        self.balance_status = "ready"
        self.balance_delta = 1.5
        self.task_pending=[]
        self.task_posts=0
        if case=="stats-partial-recovery":self.balance_status="unavailable"
        for dependency in PATHS:
            if f"-{dependency}-failure" in case:
                self.failures.add(dependency)
            if f"-{dependency}-slow" in case or f"-{dependency}-timeout" in case:
                self.holds.add(dependency)

    def permits_mutation(self,request):
        return self.case=="checkins-completion-after-unmount" and request.method=="POST" and urlsplit(request.url).path=="/admin/site-accounts/2000/checkin"

    def value(self, dependency, query):
        if self.case.endswith("empty"):
            if dependency == "inventory":return {"sites":[],"accounts":[]}, None
            if dependency in ("logs","attempts","active","trend"):return [], 0
            if dependency == "stats":return {"stats":[],"duration_seconds":86400,"rpm_stats":{},"is_today":True,"balance_history":[],"balance_history_status":"empty"}, None
            if dependency == "dashboard":
                value=copy.deepcopy(fixtures.DASHBOARD)
                value["totals"].update(input_tokens=0,output_tokens=0,cache_read_tokens=0)
                return value,None
        count = {"today": 11, "this_week": 22, "this_month": 33}[query.get("range", ["today"])[0]]
        if dependency == "stats":
            return {"stats": [{"channel_id": 3000, "channel_name": "合成独立读取渠道", "model": "synthetic-read-model", "total": count,
                    "success": count-1, "error": 1, "total_input_tokens": 100, "total_output_tokens": 20,
                    "total_cost": .2, "effective_cost": .2, "peak_rpm": 1, "avg_rpm": 1}], "duration_seconds": 86400,
                    "rpm_stats": {}, "is_today": True, "balance_as_of_day": "2026-12-07", "balance_history_status": self.balance_status,
                    "balance_schedule": {"enabled": True, "time": "00:05", "timezone": "Asia/Shanghai", "interval_minutes": 60},
                    "balance_history": [] if self.balance_status=="unavailable" else [{"day": "2026-12-07", "currency": "USD", "balance": 101.5, "daily_delta": self.balance_delta,
                        "accounts": 1, "known_accounts": 1, "comparison_status": "complete", "updated_at": AS_OF}]}, None
        if dependency == "dashboard":
            dashboard = copy.deepcopy(fixtures.DASHBOARD)
            dashboard["totals"].update(input_tokens=100, output_tokens=20, cache_read_tokens=5)
            return dashboard, None
        if dependency == "options":
            return {"channel_names": ["合成独立读取渠道"], "models": ["synthetic-read-model"]}, None
        if dependency == "trend":
            return [{"ts": "2026-12-07T04:00:00Z", "success": 10, "error": 1, "input_tokens": 100, "output_tokens": 20, "effective_cost": .2}], None
        if dependency == "bootstrap":
            return {"channel_test_content": "", "channels": [{"id": 3000, "name": "合成独立读取渠道"}], "auth_tokens": [],
                    "models": ["synthetic-read-model"], "status_codes": [200, 503]}, None
        if dependency == "logs":
            return [{"id": 8000+count, "time": AS_OF, "channel_id": 3000, "channel_name": "合成独立读取渠道", "model": f"synthetic-log-{count}",
                     "status_code": 200, "log_source": "proxy", "duration": .2, "first_byte_time": .1, "client_protocol": "openai",
                     "upstream_protocol": "openai", "input_tokens": 100, "output_tokens": 20, "cost": .2, "effective_cost": .2,
                     "cost_multiplier": 1, "auth_token_id": 0}], 1
        if dependency == "inventory":
            return {"sites": self.sites, "accounts": self.accounts}, None
        if dependency == "attempts":
            return [{"id": 501, "run_id": 501, "site_account_id": 2000, "provider_id": "new-api", "local_day": "2026-12-07",
                     "trigger_scope": "manual", "status": "success", "balance_before": 100, "balance_after": 101.5, "balance_delta": 1.5,
                     "balance_currency": "USD", "started_at": AS_OF-1000, "finished_at": AS_OF, "attempt_no": 1}], 1
        if dependency == "settings":
            return self.settings, None
        if dependency == "active":
            return [{"id": 701, "model": "synthetic-active-model", "client_ip": "127.0.0.1", "start_time": AS_OF,
                     "is_streaming": True, "channel_id": 3000, "channel_name": "合成独立读取渠道", "upstream_protocol": "openai",
                     "cost_multiplier": 1, "upstream_status": "receiving", "debug_log_available": True, "bytes_received": 10}], 1
        if dependency == "debug":
            return {"status": "synthetic_debug_ready", "request_id": 701}, None
        raise AssertionError(dependency)

    def respond(self, route, dependency, query, value=None, fail=None):
        if fail is None:
            fail = dependency in self.failures
        if fail:
            route.fulfill(status=503, content_type="application/json", body=json.dumps({"success": False, "error": f"synthetic_{dependency}_unavailable" + (" 长中文说明 https://upstream.example.invalid/"*15 if "long" in self.case else "")}))
        else:
            data, count = self.value(dependency, query) if value is None else value
            self.fulfill(route, data, count)

    def release(self, index=0, fail=None):
        route, dependency, query, value = self.pending.pop(index)
        self.respond(route, dependency, query, value, fail)

    def route(self, route):
        parsed = urlsplit(route.request.url)
        dependency = next((key for key, path in PATHS.items() if path == parsed.path), None)
        if dependency:
            query = parse_qs(parsed.query)
            self.requests.append({"dependency": dependency, "query": query})
            if dependency in self.holds:
                self.pending.append((route, dependency, query, copy.deepcopy(self.value(dependency, query))))
            else:
                self.respond(route, dependency, query)
            return
        if self.permits_mutation(route.request):
            self.task_posts+=1
            self.fulfill(route,{"task_id":"st_r02_unmount"})
            return
        if parsed.path=="/admin/site-tasks/st_r02_unmount":
            self.task_pending.append(route)
            return
        if parsed.path in ("/admin/site-tasks", "/admin/announcements"):
            self.fulfill(route, [], 0)
            return
        super().route(route)


def request_counts(data):
    return {dependency: sum(call["dependency"] == dependency for call in data.requests) for dependency in PATHS}


def stats_ready(page):
    expect(page.locator(".stat-kpis > article").first.locator("strong")).to_have_text("11")
    expect(page.locator(".balance-history-line-plot")).to_be_visible()


def local_failure(dependency, mode="failure"):
    def check(page, data):
        if dependency in ("options", "dashboard", "trend"):
            stats_ready(page)
            if dependency == "dashboard":expect(page.locator(".stat-kpis > article").nth(2).locator("strong")).to_have_text("—")
        elif dependency == "stats":
            expect(page.locator(".data-dashboard-trend .combined-trend-chart")).to_be_visible()
            expect(page.locator(".stat-kpis > article").first.locator("strong")).to_have_text("—")
            expect(page.locator(".balance-change-panel")).not_to_contain_text("正在读取余额变化")
        elif dependency == "bootstrap" or dependency == "settings":
            expect(page.get_by_role("table", name="请求日志列表")).to_contain_text("synthetic-log-11")
        elif dependency == "logs":
            expect(page.get_by_role("combobox", name="日志模型", exact=True).locator("option")).to_have_count(2)
            expect(page.locator(".log-filter-count")).to_contain_text("—")
        elif dependency == "attempts":
            expect(page.locator(".checkin-account-records")).to_contain_text("合成账号 001")
            expect(page.get_by_role("button", name="立即签到", exact=True)).to_be_enabled()
            expect(page.locator(".compact-summary > span").nth(1).locator("strong")).to_have_text("—")
            page.get_by_role("button", name="记录", exact=True).click()
        elif dependency == "inventory":
            page.get_by_role("button", name="记录", exact=True).click()
            expect(page.locator(".checkin-records")).to_contain_text("账号 #2000")
            expect(page.get_by_role("button", name="全部签到", exact=True)).to_be_disabled()
            expect(page.get_by_role("button", name="重试", exact=True)).to_have_count(0)
        elif dependency == "debug":
            expect(page.locator(".active-request-grid.record-row")).to_contain_text("synthetic-active-model")
            page.get_by_role("button", name="查看请求 701 调试快照", exact=True).click()
        elif dependency == "active":
            expect(page.get_by_text("当前没有进行中的请求", exact=True)).to_have_count(0)
        if mode == "slow":
            assert any(item[1] == dependency for item in data.pending), f"{dependency} was not actually held"
            data.holds.remove(dependency)
            while data.pending:
                data.release()
        else:
            retry=page.get_by_role("button",name=RETRY[dependency],exact=True)
            expect(retry).to_be_visible()
            if "long" in data.case:
                feedback=retry.locator("..")
                assert feedback.evaluate("e=>e.getBoundingClientRect().height") <= 140, "Long read error hides useful first-screen content"
                disclosure=feedback.locator("summary")
                expect(disclosure).to_be_visible()
                disclosure.click()
                expect(feedback.locator("details")).to_have_attribute("open", "")
                expect(feedback.locator("details p")).to_have_text("synthetic_options_unavailable" + " 长中文说明 https://upstream.example.invalid/"*15)
                disclosure.click()
            if hasattr(data,"output"):
                page.screenshot(path=str(data.output/f"{data.case}-before-retry.jpg"),type="jpeg",quality=82,full_page=False,timeout=15000)
            if data.case == "checkins-inventory-failure":
                # App shell starts a 600ms inventory prefetch. Let it settle before
                # measuring the page-local retry, otherwise both can race after
                # the failure is cleared and look like a duplicate retry.
                page.wait_for_timeout(700)
                expect(retry).to_be_visible()
            before=request_counts(data)
            if "persistent" in data.case:
                page.wait_for_timeout(4700)
                expect(retry).to_be_visible()
            data.failures.discard(dependency)
            data.holds.discard(dependency)
            if "keyboard" in data.case:
                retry.focus();expect(retry).to_be_focused();retry.press("Enter")
            else:retry.click()
            expect(retry).to_have_count(0)
            after=request_counts(data)
            assert after[dependency]==before[dependency]+1, (before,after)
            owned = ({"stats","options","dashboard","trend"} if data.case.startswith("stats") else
                     {"inventory","attempts"} if data.case.startswith("checkins") else {"logs","bootstrap","settings","active","debug"})
            for other in (owned-{dependency}):
                assert after[other]==before[other], (dependency,other,before,after)
        if dependency in ("stats", "options", "dashboard", "trend"):
            stats_ready(page)
        if dependency in ("logs", "bootstrap"):
            expect(page.get_by_role("table", name="请求日志列表")).to_contain_text("synthetic-log-11")
        if dependency == "debug":
            expect(page.locator(".debug-snapshot")).to_contain_text("synthetic_debug_ready")
        while data.pending:
            data.release()
    return check


def balance_recovery(page, data):
    expect(page.locator(".read-feedback--error").filter(has_text="synthetic_stats_unavailable").first).to_be_visible()
    data.failures.discard("stats")
    before=request_counts(data)
    page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
    expect(page.locator(".balance-history-line-plot")).to_be_visible()
    after=request_counts(data)
    assert after["stats"]==before["stats"]+1
    assert after["options"]==before["options"] and after["dashboard"]==before["dashboard"]


def balance_error_ends(page, data):
    expect(page.locator(".read-feedback--error").filter(has_text="synthetic_stats_unavailable").first).to_be_visible()
    expect(page.locator(".balance-change-panel")).not_to_contain_text("正在读取余额变化")
    expect(page.get_by_role("button", name="重试余额记录", exact=True)).to_be_visible()


def wait_pending(page, data, count=1, dependency=None):
    deadline=time.monotonic()+4
    while time.monotonic()<deadline:
        if sum(dependency is None or item[1]==dependency for item in data.pending)>=count:return
        page.wait_for_timeout(20)
    raise AssertionError(f"Expected {count} pending {dependency} reads")


def stale_refresh(family):
    def check(page,data):
        if family=="stats":
            stats_ready(page); target=page.locator(".stat-kpis > article").first.locator("strong")
            label="刷新数据面板"; dependency="stats"
        elif family=="logs":
            target=page.get_by_role("table",name="请求日志列表")
            expect(target).to_contain_text("synthetic-log-11")
            label="刷新日志";dependency="logs"
        else:
            target=page.locator(".checkin-account-records")
            expect(target).to_contain_text("合成账号 001")
            label="刷新签到数据";dependency="inventory"
        data.holds.add(dependency)
        page.get_by_role("button",name=label,exact=True).click()
        wait_pending(page,data,dependency=dependency)
        expect(target).to_be_visible()
        data.holds.clear(); data.release(fail=True)
        feedback=page.locator(".read-feedback--error").filter(has=page.get_by_role("button",name=RETRY[dependency],exact=True))
        expect(feedback).to_contain_text("上次已确认")
        expect(target).to_be_visible()
        page.get_by_role("button",name=RETRY[dependency],exact=True).click()
        expect(feedback).to_have_count(0)
    return check


def late_scope(family, old_error=False):
    def check(page,data):
        if family=="stats":stats_ready(page)
        else:expect(page.get_by_role("table",name="请求日志列表")).to_contain_text("synthetic-log-11")
        dependency="stats" if family=="stats" else "logs"
        data.holds.add(dependency)
        def change(value):
            if family=="stats": page.get_by_role("radio",name={"this_week":"本周","this_month":"本月"}[value],exact=True).click()
            else:page.get_by_role("combobox",name="日志时间范围",exact=True).select_option(value)
        change("this_week");wait_pending(page,data,dependency=dependency)
        change("this_month");wait_pending(page,data,2,dependency)
        if family=="stats":expect(page.locator(".stat-kpis > article").first.locator("strong")).to_have_text("—")
        else:expect(page.locator(".log-filter-count")).to_contain_text("—")
        data.holds.clear();data.release(1)
        target=page.locator(".stat-kpis > article").first.locator("strong") if family=="stats" else page.get_by_role("table",name="请求日志列表")
        if family=="stats":expect(target).to_have_text("33")
        else:expect(target).to_contain_text("synthetic-log-33")
        data.release(0,fail=old_error)
        if family=="stats":expect(target).to_have_text("33")
        else:expect(target).to_contain_text("synthetic-log-33")
        expect(page.get_by_role("button",name=RETRY[dependency],exact=True)).to_have_count(0)
    return check


def balance_newer_snapshot(page,data):
    stats_ready(page)
    data.failures.add("stats")
    page.get_by_role("button",name="刷新数据面板",exact=True).click()
    retry=page.get_by_role("button",name=RETRY["stats"],exact=True)
    expect(retry).to_be_visible()
    data.failures.clear();data.balance_delta=2.5
    page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
    expect(page.locator(".balance-history-currency-summary")).to_contain_text("2.50")
    data.holds.add("stats");retry.click();wait_pending(page,data,dependency="stats")
    expect(retry).to_have_count(0)
    page.evaluate("() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")
    expect(page.locator(".balance-history-currency-summary")).to_contain_text("2.50")
    before=request_counts(data)
    page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
    page.wait_for_timeout(50)
    assert request_counts(data)["stats"]==before["stats"], "Poll overlapped foreground read"
    data.holds.clear();data.release()


def unmount_pending(family):
    def check(page,data):
        if family=="stats":stats_ready(page);dep="stats";label="刷新数据面板";return_link="数据面板"
        elif family=="logs":
            expect(page.get_by_role("table",name="请求日志列表")).to_be_visible();dep="logs";label="刷新日志";return_link="请求日志"
        else:
            expect(page.locator(".checkin-account-records")).to_be_visible();dep="inventory";label="刷新签到数据";return_link="签到中心"
        data.holds.add(dep);page.get_by_role("button",name=label,exact=True).click();wait_pending(page,data,dependency=dep)
        page.get_by_role("link",name="站点管理",exact=True).first.click()
        expect(page.get_by_role("heading",name="站点管理",exact=True)).to_be_visible()
        data.holds.clear()
        while data.pending:data.release()
        page.get_by_role("link",name=return_link,exact=True).first.click()
        if family=="logs":page.get_by_role("tab",name="上游日志",exact=True).click()
        if family=="stats":stats_ready(page)
        elif family=="logs":expect(page.get_by_role("table",name="请求日志列表")).to_contain_text("synthetic-log-11")
        else:expect(page.locator(".checkin-account-records")).to_contain_text("合成账号 001")
        expect(page.locator(".read-feedback--error")).to_have_count(0)
    return check


def poll_late(fail=False):
    def check(page,data):
        stats_ready(page)
        data.holds.add("stats")
        page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
        wait_pending(page,data,dependency="stats")
        data.balance_delta=3.5
        page.get_by_role("button",name="刷新数据面板",exact=True).click()
        wait_pending(page,data,2,dependency="stats")
        data.holds.clear();data.release(1)
        expect(page.locator(".balance-history-currency-summary")).to_contain_text("3.50")
        data.release(0,fail=fail)
        page.evaluate("() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")
        expect(page.locator(".balance-history-currency-summary")).to_contain_text("3.50")
        expect(page.get_by_role("button",name="重试余额记录",exact=True)).to_have_count(0)
    return check


def known_empty(family):
    def check(page,data):
        if family=="stats":
            expect(page.locator(".stat-kpis > article").first.locator("strong")).to_have_text("0")
            expect(page.locator(".stat-kpis > article").nth(2).locator("strong")).to_have_text("0")
            expect(page.get_by_text("当前范围暂无统计数据",exact=True)).to_be_visible()
        elif family=="logs":
            expect(page.locator(".log-filter-count")).to_have_text("0 条记录")
            expect(page.get_by_text("当前筛选条件下暂无请求日志",exact=True)).to_be_visible()
        else:
            expect(page.locator(".compact-summary > span").first.locator("strong")).to_have_text("0")
            expect(page.get_by_text("请先添加站点账号",exact=True)).to_be_visible()
            page.get_by_role("button",name="记录",exact=True).click()
            expect(page.get_by_text("当前筛选条件下暂无签到记录",exact=True)).to_be_visible()
        expect(page.locator(".read-feedback--error")).to_have_count(0)
    return check


def partial_recovery(page,data):
    expect(page.get_by_role("button",name="重试余额记录",exact=True)).to_be_visible()
    expect(page.locator(".balance-history-line-plot")).to_have_count(0)
    data.balance_status="partial_history"
    page.get_by_role("button",name="重试余额记录",exact=True).click()
    expect(page.locator(".balance-history-line-plot")).to_be_visible()
    expect(page.locator(".balance-history-currency-summary")).to_contain_text("1.50")


def balance_busy_retry(page,data):
    stats_ready(page)
    data.failures.add("stats");page.get_by_role("button",name="刷新数据面板",exact=True).click()
    expect(page.get_by_role("button",name="重试余额记录",exact=True)).to_be_visible()
    data.failures.clear();data.holds.add("stats")
    page.get_by_role("button",name="重试统计数据",exact=True).click();wait_pending(page,data,dependency="stats")
    expect(page.get_by_role("button",name="重试余额记录",exact=True)).to_be_disabled()
    expect(page.locator(".balance-change-panel")).to_contain_text("等待统计读取完成")
    data.holds.clear();data.release()


def completion_after_unmount(page,data):
    expect(page.get_by_role("button",name="立即签到",exact=True)).to_be_enabled()
    page.wait_for_timeout(1600) # App shell prefetch runs independently of page completion.
    page.get_by_role("button",name="立即签到",exact=True).click()
    deadline=time.monotonic()+4
    while not data.task_pending and time.monotonic()<deadline:page.wait_for_timeout(20)
    assert data.task_pending
    page.get_by_role("link",name="请求日志",exact=True).first.click()
    expect(page.locator(".request-ledger-row").first).to_be_visible()
    before=request_counts(data)
    data.fulfill(data.task_pending.pop(0),{"id":"st_r02_unmount","kind":"checkin","site_id":1000,"site_account_id":2000,
                                        "status":"success","created_at":AS_OF,"finished_at":AS_OF+1})
    page.wait_for_timeout(800)
    after=request_counts(data)
    assert after["inventory"]==before["inventory"] and after["attempts"]==before["attempts"], f"Unmounted completion restarted page reads: {before} -> {after}"
    assert data.task_posts==1


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root",type=Path,default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output",type=Path,required=True)
    parser.add_argument("--case",action="append")
    args=parser.parse_args()
    specs=[]
    pages={"stats":"/stats","options":"/stats","dashboard":"/stats","trend":"/stats", "logs":"/logs?view=history",
           "bootstrap":"/logs?view=history","settings":"/logs?view=history", "inventory":"/checkins","attempts":"/checkins",
           "active":"/logs?view=active","debug":"/logs?view=active"}
    for dependency,path in pages.items():
        family="stats" if path=="/stats" else "checkins" if path=="/checkins" else "logs"
        specs.append((f"{family}-{dependency}-failure",local_failure(dependency),path,1440))
        if dependency not in ("stats","logs","inventory","active","debug"):
            specs.append((f"{family}-{dependency}-slow",local_failure(dependency,"slow"),path,1440))
        specs.append((f"{family}-{dependency}-timeout",local_failure(dependency,"timeout"),path,1440))
    specs += [("stats-stats-failure-poll-recovery",balance_recovery,"/stats",1440),("stats-stats-failure-balance-end",balance_error_ends,"/stats",1440)]
    for family,path in (("stats","/stats"),("logs","/logs?view=history"),("checkins","/checkins")):
        specs.append((f"{family}-stale-refresh",stale_refresh(family),path,1440))
        specs.append((f"{family}-unmount-recovery",unmount_pending(family),path,1440))
    for family,path in (("stats","/stats"),("logs","/logs?view=history")):
        specs += [(f"{family}-late-success",late_scope(family),path,1440),(f"{family}-late-error",late_scope(family,True),path,1440)]
    specs.append(("stats-balance-newer-snapshot",balance_newer_snapshot,"/stats",1440))
    specs += [("stats-poll-late-success",poll_late(),"/stats",1440),("stats-poll-late-error",poll_late(True),"/stats",1440)]
    for family,path in (("stats","/stats"),("logs","/logs?view=history"),("checkins","/checkins")):
        specs.append((f"{family}-empty",known_empty(family),path,1440))
    specs += [("stats-options-failure-keyboard-persistent-390",local_failure("options"),"/stats",390),
              ("stats-options-failure-long-390",local_failure("options"),"/stats",390),
              ("stats-stats-failure-1280",local_failure("stats"),"/stats",1280),
              ("stats-dashboard-failure-dark",local_failure("dashboard"),"/stats",1440),
              ("logs-bootstrap-failure-390",local_failure("bootstrap"),"/logs?view=history",390),
              ("checkins-inventory-failure-390",local_failure("inventory"),"/checkins",390),
              ("checkins-attempts-failure-1024",local_failure("attempts"),"/checkins",1024)]
    specs += [("stats-partial-recovery",partial_recovery,"/stats",1440),("stats-balance-busy-retry",balance_busy_retry,"/stats",1440),
              ("checkins-completion-after-unmount",completion_after_unmount,"/checkins",1440)]
    if args.case:
        if set(args.case)-{s[0] for s in specs}: parser.error("unknown case")
        specs=[s for s in specs if s[0] in args.case]
    args.root=args.root.resolve()
    args.output.mkdir(parents=True,exist_ok=False)
    server=ThreadingHTTPServer(("127.0.0.1",0),partial(StaticHandler,root=args.root))
    server.daemon_threads=True
    thread=Thread(target=server.serve_forever,daemon=True);thread.start()
    result={"pass":False,"checks":[],"unexpected_events":[],"server_closed":False,
            "environment":{"source_commit":command_output(args.root,["git","-c","safe.directory="+str(args.root),"rev-parse","HEAD"]),
                           "assets":asset_identity(args.root),"test_sources":baseline_source_identity(),"network_simulated_latency_ms":0,
                           "database":"none; synthetic intercepted APIs", "timeout_test_clock_ms":800,
                           "product_sources":{name:hashlib.sha256((args.root/name).read_bytes()).hexdigest() for name in
                               ("console/src/api.ts","console/src/pages/StatsPage.tsx","console/src/pages/LogsPage.tsx","console/src/pages/CheckinsPage.tsx",
                                "console/src/pages/balanceHistorySnapshot.ts","console/src/pages/balanceHistoryPolling.ts","console/src/components/ReadFeedback.tsx","console/src/components/readFeedback.css")} }}
    deadline=time.monotonic()+600
    try:
        with sync_playwright() as playwright:
            browser=playwright.chromium.launch(headless=True,args=["--no-proxy-server","--disable-background-networking"])
            try:
                class GuardedBrowser:
                    def new_context(self,**kwargs):
                        context=browser.new_context(**kwargs,service_workers="block")
                        if "timeout" in case_name:
                            context.add_init_script("const nativeTimeout=window.setTimeout; window.setTimeout=(fn,ms,...args)=>nativeTimeout(fn,ms===12000?800:ms,...args);")
                        if hasattr(context,"route_web_socket"):
                            def block(socket):
                                runner.events.append({"unexpected_websocket":socket.url})
                                socket.close(code=1000,reason="R02 synthetic harness blocks sockets")
                            context.route_web_socket("**/*",block)
                        return context
                runner=Runner(GuardedBrowser(),f"http://127.0.0.1:{server.server_port}",args.output,[],data_factory=IsolationData)
                for name,callback,path,width in specs:
                    case_name=name
                    if time.monotonic()>deadline:raise TimeoutError("R02 bounded600s budget exceeded")
                    def checked(page,data):
                        data.output=args.output
                        try:callback(page,data)
                        finally:
                            data.holds.clear();data.failures.clear()
                            while data.pending:data.release()
                            while data.task_pending:
                                data.fulfill(data.task_pending.pop(0),{"id":"st_r02_unmount","kind":"checkin","site_id":1000,"site_account_id":2000,"status":"success","created_at":AS_OF,"finished_at":AS_OF+1})
                    runner.case(name,checked,path=path,width=width,height=844 if width==390 else 900,touch=width==390,theme="dark" if "dark" in name else "light",wait_until="domcontentloaded")
                result.update(checks=runner.results,unexpected_events=runner.events)
            finally:browser.close()
    except Exception as error:result["fatal_error"]=f"{type(error).__name__}: {error}"
    finally:
        server.shutdown();server.server_close();thread.join(timeout=5)
        result["server_closed"]=not thread.is_alive()
    result["pass"]=(len(result["checks"])==len(specs) and all(c["pass"] for c in result["checks"]) and not result["unexpected_events"]
                    and result["server_closed"] and not result.get("fatal_error"))
    (args.output/"result.json").write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding="utf-8")
    print(json.dumps({"pass":result["pass"],"checks":len(result["checks"]),"failed":[c["case"] for c in result["checks"] if not c["pass"]],"server_closed":result["server_closed"]}))
    return 0 if result["pass"] else 1


if __name__=="__main__":raise SystemExit(main())
