"""Record bounded personal-scale browser baselines with synthetic APIs only.

No production gateway, credentials, database or upstream calls are used.
--help and --list-cases do not import Playwright or start an HTTP server.
"""
from __future__ import annotations

import argparse
import copy
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import subprocess
import sys
import time
from urllib.parse import parse_qs, urlsplit

from personal_baseline_data import AS_OF, PROFILES, build_fixture, request_page
from personal_baseline_api import BaselineAPI

PAGES = {
    "sites": ("/sites", ".site-row", "sites"),
    "accounts": ("/accounts", ".account-records .record-row", "accounts"),
    "channels": ("/channels", ".channel-row", "channels"),
    "routing": ("/routing", "button.model-route-model", "models"),
    "logs": ("/logs?view=requests", ".request-ledger-row", "request_count"),
}


def cases(profiles, repeats):
    return [(f"baseline-{profile}-{page}-{width}-r{repeat+1}", profile, page, width)
            for profile in profiles for page in PAGES for width in (1440, 390) for repeat in range(repeats)]


def selected_cases(args):
    specs = cases(args.profile or list(PROFILES), args.repeats)
    if args.case:
        unknown = set(args.case) - {spec[0] for spec in specs}
        if unknown:
            raise ValueError("unknown selected case: " + ", ".join(sorted(unknown)))
        specs = [spec for spec in specs if spec[0] in args.case]
    return specs


def validate_visible_identities(fixture, page_name, identities):
    field = PAGES[page_name][2]
    quantity = fixture[field] if field == "request_count" else len(fixture[field])
    if page_name == "routing":
        quantity = sum(item["enabled_channels"] > 0 for item in fixture["models"])
        allowed = {item["model"] for item in fixture["models"] if item["enabled_channels"] > 0}
    elif page_name == "logs":
        allowed = {row["request_id"] for row in request_page(fixture["profile"], 0, 20)["items"]}
    else:
        allowed = {str(item["id"]) for item in fixture[field]}
    expected = min(20 if page_name == "logs" else 50, quantity)
    if len(identities) != expected or len(set(identities)) != expected or not set(identities) <= allowed:
        raise AssertionError(f"{page_name}: rendered identities do not match fixture page ({len(identities)} vs {expected})")


def asset_identity(root):
    digest = hashlib.sha256()
    files = sorted(path for path in (root / "web/console").rglob("*") if path.is_file())
    for path in files:
        digest.update(str(path.relative_to(root)).replace("\\", "/").encode())
        digest.update(b"\0")
        digest.update(path.read_bytes())
    return {"sha256": digest.hexdigest(), "file_count": len(files)}


def baseline_source_identity():
    # Fingerprint the actual harness and helper source, including uncommitted work.
    return {path.name: hashlib.sha256(path.read_bytes()).hexdigest()
            for path in sorted(Path(__file__).resolve().parent.glob("*.py"))}


def physical_memory_bytes():
    try:
        if os.name == "nt":
            import ctypes
            class MemoryStatus(ctypes.Structure):
                _fields_ = [("length", ctypes.c_uint32), ("load", ctypes.c_uint32)] + [
                    (name, ctypes.c_uint64) for name in ("total_physical", "available_physical",
                    "total_page_file", "available_page_file", "total_virtual", "available_virtual", "extended_virtual")]
            status = MemoryStatus()
            status.length = ctypes.sizeof(status)
            if ctypes.windll.kernel32.GlobalMemoryStatusEx(ctypes.byref(status)):
                return status.total_physical
        elif platform.system() == "Darwin":
            return int(subprocess.check_output(["sysctl", "-n", "hw.memsize"], timeout=10))
        else:
            return os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES")
    except (AttributeError, OSError, ValueError, subprocess.SubprocessError):
        pass
    return None


def report_passed(result, expected_names):
    checks = result["checks"]
    names = [check["case"] for check in checks]
    return (bool(expected_names) and len(names) == len(set(names)) == len(expected_names)
            and set(names) == set(expected_names) == set(result["metrics"])
            and all(check["pass"] for check in checks) and not result["unexpected_events"]
            and not result.get("fatal_error") and result["server_closed"])


def command_output(root, command):
    try:
        result = subprocess.run(command, cwd=root, capture_output=True, text=True, timeout=10)
        return result.stdout.strip() if result.returncode == 0 else "unavailable"
    except (OSError, subprocess.TimeoutExpired):
        return "unavailable"


def run(args):
    from functools import partial
    from http.server import ThreadingHTTPServer
    from threading import Thread
    from playwright.sync_api import expect, sync_playwright
    from console_layout_smoke import GuardedBrowser, READ_PATHS
    from ui_refinement_smoke import RefinementData, Runner, StaticHandler

    root, output = args.root.resolve(), args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    specs = selected_cases(args)
    metadata = {"source_commit": command_output(root, ["git", "-c", "safe.directory="+str(root), "rev-parse", "HEAD"]),
                "source_commit_semantics": "checkout HEAD only; actual built assets and harness sources have independent hashes",
                "baseline_sources_sha256": baseline_source_identity(),
                "platform": platform.platform(), "processor": platform.processor(), "cpu_count": os.cpu_count(),
                "physical_memory_bytes": physical_memory_bytes(),
                "python": sys.version.split()[0], "node": command_output(root, ["node", "--version"]),
                "go": command_output(root, ["go", "version"]), "assets": asset_identity(root),
                "fixture_as_of_ms": AS_OF, "network_simulated_latency_ms": 0, "screenshot_timeout_ms": 15000,
                "database": "none; deterministic in-memory synthetic APIs", "browser_cache": "fresh context per sample",
                "timing_definition": "navigation to observed usable list/empty DOM; includes harness scheduling; no database or 200ms network claim"}
    lookup = {name: (profile, page, width) for name, profile, page, width in specs}
    class ProfileData(RefinementData):
        def __init__(self, name):
            super().__init__(name)
            self.profile, self.page, _ = lookup[name]
            self.api = BaselineAPI(self.profile)
            self.fixture = fixture = self.api.fixture
            self.unexpected = []
            self.sites = copy.deepcopy(fixture["sites"])
            self.accounts = copy.deepcopy(fixture["accounts"])
            self.channels = copy.deepcopy(fixture["channels"])
            self.inventory = copy.deepcopy(fixture["models"])
            self.tokens = self.api.tokens()
            self.site_facts = [{"site_account_id": self.accounts[i % len(self.accounts)]["id"], "model": m["model"],
                                "route_type":"openai_chat", "source":"models_endpoint", "disabled":False, "stale":False,
                                "last_seen_at":AS_OF, "created_at":AS_OF, "updated_at":AS_OF}
                               for i,m in enumerate(self.inventory)]
            self.scoped_bindings = []
            self.request_traces = []

        def route(self, route):
            request=route.request
            parsed=urlsplit(request.url)
            path, query=parsed.path, parse_qs(parsed.query)
            known = path in READ_PATHS or path.startswith("/admin/request-traces") or (
                path.startswith("/admin/sites/") and path.endswith("/accounts"))
            if request.method != "GET" or not known:
                self.unexpected.append({"path":path,"method":request.method})
                route.abort("blockedbyclient")
                return
            self.calls.append({"path": path, "method": "GET", "query": query})
            if path in ("/admin/site-tasks", "/admin/announcements"):
                self.fulfill(route, [], 0)
            elif path in ("/dashboard/session", "/admin/verify", "/admin/settings", "/admin/runtime-metrics",
                          "/admin/routing/models", "/admin/site-models", "/admin/site-channel-bindings",
                          "/admin/model-alias-inventory"):
                super().route(route)
            else:
                status, body = self.api.response(path, query)
                route.fulfill(status=status, content_type="application/json", body=json.dumps(body, ensure_ascii=False))

    class BaselineBrowser(GuardedBrowser):
        def new_context(self, **kwargs):
            context=super().new_context(**kwargs)
            context.add_init_script("""(() => {
                const NativeDate=Date;
                class BaselineDate extends NativeDate {
                    constructor(...args) { super(...(args.length ? args : [FIXED_AS_OF])); }
                    static now() { return FIXED_AS_OF; }
                }
                window.Date=BaselineDate;
            })();""".replace("FIXED_AS_OF",str(AS_OF)))
            return context

    server=ThreadingHTTPServer(("127.0.0.1",0),partial(StaticHandler,root=root))
    server.daemon_threads=True
    thread=Thread(target=server.serve_forever,daemon=True)
    thread.start()
    result={"pass":False,"environment":metadata,"checks":[],"metrics":{},"unexpected_events":[],"server_closed":False}
    deadline=time.monotonic()+args.max_seconds
    try:
        with sync_playwright() as playwright:
            browser=playwright.chromium.launch(headless=True,args=["--no-proxy-server","--disable-background-networking"])
            metadata["browser"]=browser.version
            try:
                base=f"http://127.0.0.1:{server.server_port}"
                runner=Runner(browser,base,output,[],data_factory=ProfileData)
                runner.browser=BaselineBrowser(browser,runner.events,base)
                real_factory=runner.data_factory
                def factory(name):
                    data=real_factory(name)
                    data.unexpected=runner.events
                    return data
                runner.data_factory=factory
                for name,profile,page_name,width in specs:
                    if time.monotonic()>deadline:
                        raise TimeoutError("Baseline suite exceeded its bounded budget")
                    path, selector, field=PAGES[page_name]
                    def inspect(page,data):
                        quantity=data.fixture[field] if field=="request_count" else len(data.fixture[field])
                        if quantity:
                            expect(page.locator(selector).first).to_be_visible()
                        else:
                            expect(page.locator(".content-state--empty").first).to_be_visible()
                        if page_name == "sites":
                            identities = page.locator(selector).evaluate_all("rows => rows.map(row => row.dataset.siteId)")
                        elif page_name == "accounts":
                            identities = page.locator(selector).evaluate_all("rows => rows.map(row => row.dataset.accountId)")
                        elif page_name == "channels":
                            identities = page.locator(selector + " .channel-name small").all_text_contents()
                            identities = [identity.removeprefix("#") for identity in identities]
                        elif page_name == "routing":
                            identities = page.locator(selector + " strong").evaluate_all("rows => rows.map(row => row.title)")
                        else:
                            import re
                            identities = [re.search(r"pf_req_[0-9a-f]{32}", label).group(0) for label in
                                          page.locator(selector).evaluate_all("rows => rows.map(row => row.getAttribute('aria-label'))")]
                        validate_visible_identities(data.fixture, page_name, identities)
                        expect(page.locator(".content-state--error, .operation-notice--error")).to_have_count(0)
                        measurements=page.evaluate("""() => ({usable_ms:performance.now(),dom_nodes:document.querySelectorAll('*').length,
                            timezone:Intl.DateTimeFormat().resolvedOptions().timeZone, observed_date_ms:Date.now(),
                            resource_count:performance.getEntriesByType('resource').length,
                            transferred_bytes:performance.getEntriesByType('resource').reduce((sum,e)=>sum+e.transferSize,0)})""")
                        measurements.update(profile=data.profile,page=data.page,width=width,fixture_identity=data.fixture["fixture_identity"],
                                            sites=len(data.sites),accounts=len(data.accounts),channels=len(data.channels),models=len(data.inventory),
                                            request_count=data.fixture["request_count"],visible_rows=page.locator(selector).count())
                        runner.metrics[name]=measurements
                        runner.check(not data.unexpected,"No unexpected or mutating API call")
                        # Font rasterization on fresh Windows contexts may exceed the
                        # interaction timeout. Keep screenshot capture bounded and required.
                        page.set_default_timeout(15000)
                        if args.interactions and width == 1440 and name.endswith("-r1"):
                            # Keep the initial baseline evidence before exercising queries/navigation.
                            page.screenshot(path=str(output / f"{name}-initial.jpg"), type="jpeg", quality=82)
                            audited = []
                            if profile == "pagination" and page_name == "sites":
                                seen = set()
                                pager = page.get_by_role("navigation", name="站点分页", exact=True)
                                for number, expected_count in ((1, 50), (2, 50), (3, 20)):
                                    expect(pager.locator(".pagination-controls > strong")).to_have_text(f"{number} / 3")
                                    expect(page.locator(selector)).to_have_count(expected_count)
                                    ids = set(page.locator(selector).evaluate_all("rows => rows.map(row => row.dataset.siteId)"))
                                    runner.check(not seen.intersection(ids), "Site pagination repeats identities")
                                    seen.update(ids)
                                    if number < 3:
                                        pager.get_by_role("button", name="下一页", exact=True).click()
                                runner.check(seen == {str(site["id"]) for site in data.fixture["sites"]}, "Site pagination lost records")
                                audited.append("120-site-50/50/20-complete")
                            if profile == "personal" and page_name == "logs":
                                page.get_by_role("combobox", name="最终结果", exact=True).select_option("error")
                                expect(page.locator(".request-filter-count")).to_have_text("20000 个请求")
                                cards = page.locator(".request-stat-card")
                                expect(cards.nth(0).locator("strong")).to_have_text("20,000")
                                expect(cards.nth(1).locator("strong")).to_have_text("0")
                                expect(cards.nth(2).locator("strong")).to_have_text("20,000")
                                page.get_by_role("textbox", name="搜索完整请求", exact=True).fill("never-match-baseline")
                                expect(page.locator(".request-filter-count")).to_have_text("0 个请求")
                                expect(cards.nth(0).locator("strong")).to_have_text("0")
                                audited.append("filtered-list-summary-search")
                            if profile == "single" and page_name == "logs":
                                first_id = request_page(profile, 0, 1)["items"][0]["request_id"]
                                page.locator(selector).first.click()
                                dialog = page.get_by_role("dialog")
                                expect(dialog).to_contain_text(first_id)
                                expect(dialog.locator(".request-timeline")).to_be_visible()
                                audited.append("request-detail-with-attempt")
                            if profile in ("empty", "personal") and page_name == "routing":
                                page.get_by_role("textbox", name="请求模型", exact=True).fill("baseline-model-0000")
                                page.get_by_role("button", name="查看路由", exact=True).click()
                                expected_channels = 0 if profile == "empty" else 1
                                region = page.get_by_role("region", name="相关渠道", exact=True)
                                expect(region).to_contain_text("共 0 个渠道" if not expected_channels else "渠道 1–1 / 1")
                                expect(page.locator(".model-route-channel")).to_have_count(expected_channels)
                                if expected_channels:
                                    expect(page.locator(".model-route-channel")).to_have_attribute("data-channel-id", "3000")
                                audited.append("fixture-scoped-diagnostic")
                            measurements["interaction_checks"] = audited
                    runner.case(name,inspect,path=path,width=width,height=900 if width==1440 else 844,touch=width==390,wait_until="domcontentloaded")
                result.update(checks=runner.results,metrics=runner.metrics,unexpected_events=runner.events)
            finally:
                browser.close()
    except Exception as error:
        result["fatal_error"]=f"{type(error).__name__}: {error}"[:1000]
    finally:
        server.shutdown();server.server_close();thread.join(timeout=5)
        result["server_closed"]=not thread.is_alive()
        groups={}
        for measurement in result["metrics"].values():
            key=f"{measurement['profile']}/{measurement['page']}/{measurement['width']}"
            groups.setdefault(key,[]).append(measurement["usable_ms"])
        result["timings"]={key:{"samples_ms":values,"sample_p95_ms":sorted(values)[math.ceil(.95*len(values))-1]} for key,values in groups.items()}
        result["pass"]=report_passed(result, [spec[0] for spec in specs])
        (output/"result.json").write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding="utf-8")
        print(json.dumps({"pass":result["pass"],"checks":len(result["checks"]),"failed":[c["case"] for c in result["checks"] if not c["pass"]],"fatal_error":result.get("fatal_error"),"unexpected_events":len(result["unexpected_events"]),"server_closed":result["server_closed"]},ensure_ascii=True))
    return 0 if result["pass"] else 1


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root",type=Path,default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output",type=Path)
    parser.add_argument("--profile",action="append",choices=tuple(PROFILES))
    parser.add_argument("--repeats",type=int,default=3)
    parser.add_argument("--max-seconds",type=int,default=600)
    parser.add_argument("--list-cases",action="store_true")
    parser.add_argument("--case", action="append", help="Run only a listed case; repeat to select several")
    parser.add_argument("--interactions", action="store_true", help="Also verify fixture-scoped pagination, filters, diagnostics and detail")
    args=parser.parse_args()
    if not 1<=args.repeats<=5 or not 1<=args.max_seconds<=900:
        parser.error("repeats must be 1–5 and max-seconds 1–900")
    if args.profile and len(args.profile) != len(set(args.profile)):
        parser.error("duplicate profiles are not allowed")
    try:
        specs = selected_cases(args)
    except ValueError as error:
        parser.error(str(error))
    if args.list_cases:
        print("\n".join(c[0] for c in specs))
        return 0
    if not args.output:
        parser.error("--output is required")
    return run(args)


if __name__ == "__main__":
    raise SystemExit(main())
