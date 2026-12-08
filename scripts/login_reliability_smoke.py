"""Login-only static harness; synthetic credentials, no real backend/profile/build."""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import secrets
import socket
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import sync_playwright


def run(root: Path, output: Path, baseline: bool, selected: list[str]):
    output.mkdir(parents=True, exist_ok=False)
    files = {"/" + str(path.relative_to(root)).replace("\\", "/"): path.read_bytes()
             for path in (root / "web/auth").glob("*") if path.suffix in (".js", ".css", ".html") and not path.name.endswith(".test.js")}
    for name in ("brand-mark.svg", "favicon.svg", "apple-touch-icon.png", "manifest.json"):
        files["/web/" + name] = (root / "web" / name).read_bytes()
    if baseline:
        original = {}
        for name in files:
            snapshot = subprocess.run(["git", "-c", "safe.directory=" + str(root).replace("\\", "/"), "show", "afbc10a:" + name.lstrip("/")], cwd=root, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
            if snapshot.returncode == 0:
                original[name] = snapshot.stdout
        files = original
    disk_hashes = {name: hashlib.sha256((root / name.lstrip("/")).read_bytes()).hexdigest() for name in files}
    files["/web/auth/"] = files["/web/auth/index.html"]
    hashes = {name: hashlib.sha256(data).hexdigest() for name, data in files.items() if not name.endswith("/")}
    state = {"leakage": False, "unexpected_server_requests": 0}
    result = {"checks": [], "screenshots": [], "fatal_error_type": None,
              "real_auth_requests": 0, "external_requests": 0, "browser_closed": False,
              "server_closed": False, "server_thread_closed": False, "source_hashes": hashes}

    # Transpile only the two owned bootstrap files in memory. Replace application
    # imports with inert render markers; execute the actual entry/DOM/retry logic.
    # This is a focused test harness, not a Vite or frontend build.
    main_source = (root / "console/src/main.tsx").read_text(encoding="utf-8")
    if baseline:
        main_source = subprocess.run(["git", "-c", "safe.directory=" + str(root).replace("\\", "/"), "show", "afbc10a:console/src/main.tsx"], cwd=root, stdout=subprocess.PIPE, check=True).stdout.decode()
    helper_source = (root / "console/src/sessionBootstrap.ts").read_text(encoding="utf-8") if (root / "console/src/sessionBootstrap.ts").exists() else "export {}"
    transform = r"""
const fs = require('node:fs');
const ts = require('./console/node_modules/typescript');
const sources = JSON.parse(fs.readFileSync(0, 'utf8'));
const stripImports = context => source => ts.factory.updateSourceFile(source, source.statements.filter(statement => !ts.isImportDeclaration(statement)));
const entry = ts.transpileModule(sources.main, {compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ESNext,jsx:ts.JsxEmit.React},transformers:{before:[stripImports]}}).outputText;
const helper = ts.transpileModule(sources.helper, {compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ESNext}}).outputText;
const prefix = `import {verifyAdminSession} from '/__audit/session.js';
const React={StrictMode:'strict',createElement:()=>({})};
const ReactDOM={createRoot:()=>({render(){document.getElementById('root').textContent='Synthetic validated administrator';}})};
const HashRouter='router',App='app';
function applyTheme(){};function readThemePreference(){return 'light'};
`;
process.stdout.write(JSON.stringify({entry:prefix+entry,helper}));
"""
    compiled = subprocess.run(["node", "-e", transform], cwd=root, input=json.dumps({"main": main_source, "helper": helper_source}).encode(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
    modules = json.loads(compiled.stdout)
    files["/__audit/entry.js"] = modules["entry"].encode()
    files["/__audit/session.js"] = modules["helper"].encode()
    files["/__audit/bootstrap"] = b'<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><style>body{font:16px system-ui}button{padding:12px} .console-boot{min-height:90vh;display:grid;place-items:center}</style></head><body><div id="root">Verifying synthetic session</div><script type="module" src="/__audit/entry.js"></script></body></html>'
    result["bootstrap_sources_sha256"] = {"console/src/main.tsx": hashlib.sha256(main_source.encode()).hexdigest(), "console/src/sessionBootstrap.ts": hashlib.sha256(helper_source.encode()).hexdigest()}

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def do_GET(self):
            parsed = urlsplit(self.path)
            if "password" in parse_qs(parsed.query):
                state["leakage"] = True
            body = files.get(parsed.path)
            if parsed.path.startswith("/web/console"):
                body = b"<!doctype html><html><body><h1>Synthetic console destination</h1></body></html>"
            if body is None:
                state["unexpected_server_requests"] += 1
                self.send_response(404)
                self.end_headers()
                return
            suffix = Path(parsed.path).suffix
            mime = {".css": "text/css", ".js": "application/javascript", ".svg": "image/svg+xml", ".png": "image/png", ".json": "application/json"}.get(suffix, "text/html; charset=utf-8")
            self.send_response(200)
            self.send_header("Content-Type", mime)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            try:
                self.wfile.write(body.replace(b"__VERSION__", b"synthetic-audit"))
            except (BrokenPipeError, ConnectionError):
                pass

        def do_POST(self):
            state["unexpected_server_requests"] += 1
            self.send_response(405)
            self.end_headers()

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.daemon_threads = True
    port = server.server_address[1]
    origin = "http://127.0.0.1:" + str(port)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    browser = None

    def check(name, predicate, evidence=None):
        result["checks"].append({"name": name, "pass": bool(predicate), "evidence": evidence})

    def shot(page, name, before_load=False):
        if before_load:
            # Playwright's normal screenshot waits for fonts/document readiness;
            # this probe deliberately holds a deferred script before that state.
            # Capture Chromium's current viewport without releasing the script.
            session = page.context.new_cdp_session(page)
            try:
                capture = session.send("Page.captureScreenshot", {"format": "jpeg", "quality": 82, "captureBeyondViewport": False})
                (output / name).write_bytes(base64.b64decode(capture["data"]))
            finally:
                session.detach()
        else:
            page.screenshot(path=str(output / name), type="jpeg", quality=82, full_page=False)
        result["screenshots"].append(name)

    def context_for(browser, width=940, js=True, storage_throw=False, appearance=None):
        context = browser.new_context(viewport={"width": width, "height": 900 if width == 1440 else 800}, java_script_enabled=js, service_workers="block", reduced_motion="reduce")
        def guard(route):
            parsed = urlsplit(route.request.url)
            if parsed.scheme + "://" + parsed.netloc != origin:
                result["external_requests"] += 1
                route.abort()
            elif route.request.method != "GET":
                route.fulfill(status=405, body="Static-only harness")
            else:
                route.continue_()
        context.route("**/*", guard)
        if storage_throw:
            context.add_init_script("Object.defineProperty(window, 'localStorage', {get(){throw new DOMException('SYNTHETIC_STORAGE_BLOCKED','SecurityError')}})")
        if appearance:
            context.add_init_script("localStorage.setItem('pivotflow_appearance', " + json.dumps(json.dumps(appearance)) + ")")
        return context

    def scenario(name, callback):
        if selected and name not in selected:
            return
        try:
            callback()
        except Exception as exc:
            # Never persist exception messages, request URLs, input values or traces.
            check(name + " execution", False, {"error_type": type(exc).__name__})

    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True)
            result["browser_version"] = browser.version
            for width in (1440, 940, 390):
                def geometry(width=width):
                    context = context_for(browser, width)
                    try:
                        page = context.new_page()
                        page.goto(origin + "/web/auth/", wait_until="networkidle")
                        evidence = page.evaluate("""() => ({client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth,cardRight:document.querySelector('.login-card, .form-wrap').getBoundingClientRect().right})""")
                        check(str(width) + "px no horizontal overflow", evidence["client"] == evidence["scroll"], evidence)
                        shot(page, "login-" + str(width) + ".jpeg")
                    finally:
                        context.close()
                scenario("geometry", geometry)

            for case, js, blocked in (("no-js", False, False), ("storage-throws", True, True)):
                def safety(case=case, js=js, blocked=blocked):
                    context = context_for(browser, js=js, storage_throw=blocked)
                    try:
                        page = context.new_page()
                        observed = []
                        page.on("request", lambda req: observed.append({"method": req.method, "query_leakage": "password" in parse_qs(urlsplit(req.url).query), "native_body_contains_password": bool(req.is_navigation_request() and req.post_data and "synthetic-" in req.post_data), "navigation": req.is_navigation_request()}))
                        page.goto(origin + "/web/auth/", wait_until="networkidle")
                        shot(page, case + ".jpeg")
                        page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                        page.locator("#password").press("Enter")
                        page.wait_for_timeout(150)
                        # Force native submission as well: even failed initialization must
                        # never put a named secret into a GET query.
                        if page.locator("form").count():
                            page.evaluate("document.querySelector('form').submit()")
                            page.wait_for_timeout(250)
                        check(case + " no GET password leakage", not any(event["query_leakage"] for event in observed), {"query_leakage": any(event["query_leakage"] for event in observed)})
                        check(case + " native fallback omits password body", not any(event["native_body_contains_password"] for event in observed))
                    finally:
                        context.close()
                scenario(case, safety)

            for case, status, body, expected in (
                ("wrong-password", 401, '{"success":false,"error":"Invalid credentials"}', "密码错误"),
                ("origin-403", 403, '{"success":false,"error":"source rejected"}', "来源"),
                ("gateway-502", 502, '<html>synthetic gateway error</html>', "服务暂时不可用"),
                ("bad-json", 200, 'not-json', "无法识别"),
                ("locked", 429, '{"success":false,"data":{"lockout_seconds":2}}', "登录尝试过多"),
            ):
                def failure(case=case, status=status, body=body, expected=expected):
                    context = context_for(browser)
                    try:
                        page = context.new_page()
                        calls = []
                        def reply(route):
                            calls.append(route.request.method)
                            route.fulfill(status=status, content_type="application/json", body=body)
                        context.route("**/login", reply)
                        page.goto(origin + "/web/auth/", wait_until="networkidle")
                        page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                        page.locator("#login-button").click()
                        page.locator("#error-message").wait_for(state="visible", timeout=3000)
                        text = page.locator("#error-message").inner_text()
                        check(case + " categorized error", expected in text)
                        check(case + " no automatic replay", calls == ["POST"])
                        if case != "locked":
                            check(case + " restores password focus", page.locator("#password").evaluate("node => node === document.activeElement && !node.disabled"))
                        else:
                            check("429 preserves cooldown", page.locator("#login-button").is_disabled())
                            page.wait_for_timeout(2200)
                            check("429 enables explicit retry", page.locator("#login-button").is_enabled() and len(calls) == 1)
                        page.locator("#password").evaluate("node => { node.value = ''; }")
                        shot(page, case + ".jpeg")
                    finally:
                        context.close()
                scenario(case, failure)

            def login_success():
                context = context_for(browser)
                try:
                    calls = []
                    def reply(route):
                        body = json.loads(route.request.post_data)
                        calls.append(body.get("mode") == "admin" and isinstance(body.get("password"), str))
                        route.fulfill(status=200, content_type="application/json", body='{"success":true,"data":{"token":"synthetic-session","expiresIn":60,"role":"admin"}}')
                    context.route("**/login", reply)
                    page = context.new_page()
                    page.goto(origin + "/web/auth/?redirect=%2Fweb%2Fconsole%2F%23%2Fsites", wait_until="networkidle")
                    page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                    page.locator("#toggle-password").click()
                    check("password toggle accessible", page.locator("#toggle-password").get_attribute("aria-pressed") == "true" and page.locator("#password").get_attribute("type") == "text")
                    page.locator("#toggle-password").click()
                    page.locator("#login-button").click()
                    page.get_by_role("heading", name="Synthetic console destination").wait_for(timeout=4000)
                    check("successful admin flow preserves safe deep link", urlsplit(page.url).fragment == "/sites" and calls == [True])
                    check("session protocol unchanged", page.evaluate("localStorage.getItem('pivotflow_web_role') === 'admin' && localStorage.getItem('pivotflow_token') === 'synthetic-session' && Number(localStorage.getItem('pivotflow_token_expiry')) > Date.now()"))
                finally:
                    context.close()
            scenario("success", login_success)

            def timeout():
                context = context_for(browser)
                try:
                    page = context.new_page()
                    page.goto(origin + "/web/auth/", wait_until="networkidle")
                    # Pending synthetic transport, no actual network or passwords logged.
                    page.evaluate("() => { window.fetch = (_url, options) => new Promise((_, reject) => options.signal.addEventListener('abort', () => reject(new DOMException('Aborted','AbortError')))); }")
                    page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                    page.locator("#login-button").click()
                    page.locator("#error-message").wait_for(state="visible", timeout=14000)
                    check("timeout restores explicit retry", "超时" in page.locator("#error-message").inner_text() and page.locator("#login-button").is_enabled())
                    check("timeout restores focus and clears busy", page.locator("#password").evaluate("node => node === document.activeElement && !node.disabled") and page.locator("#login-form").get_attribute("aria-busy") == "false")
                finally:
                    context.close()
            scenario("timeout", timeout)

            def appearance():
                context = context_for(browser, width=1440, appearance={"preference": "dark", "preset": "sand", "font": "consolas", "motion": "reduced"})
                try:
                    page = context.new_page()
                    page.goto(origin + "/web/auth/", wait_until="networkidle")
                    observed = page.evaluate("""() => ({theme:document.documentElement.dataset.theme,preset:document.documentElement.dataset.themePreset,font:document.documentElement.dataset.themeFont,motion:document.documentElement.dataset.motion,computedFont:getComputedStyle(document.body).fontFamily,background:getComputedStyle(document.querySelector('.login-panel')).backgroundColor})""")
                    check("saved appearance applied before interaction", observed["theme"] == "dark" and observed["preset"] == "sand" and observed["font"] == "consolas" and observed["motion"] == "reduced" and "Consolas" in observed["computedFont"], observed)
                    shot(page, "login-dark-sand.jpeg")
                finally:
                    context.close()
            scenario("appearance", appearance)

            def keyboard():
                context = context_for(browser, width=390)
                try:
                    page = context.new_page()
                    page.goto(origin + "/web/auth/", wait_until="networkidle")
                    page.keyboard.press("Tab")
                    check("keyboard reaches password first", page.locator("#password").evaluate("node => node === document.activeElement"))
                    page.keyboard.press("Tab")
                    check("password toggle has visible keyboard focus", page.locator("#toggle-password").evaluate("node => node === document.activeElement && getComputedStyle(node).outlineStyle !== 'none'"))
                    page.keyboard.press("Space")
                    check("keyboard toggle updates accessible state", page.locator("#toggle-password").get_attribute("aria-pressed") == "true")
                    page.keyboard.press("Tab")
                    page.keyboard.press("Tab")
                    page.keyboard.press("Enter")
                    check("empty submission associates error and focuses input", page.locator("#password").evaluate("node => node === document.activeElement && node.getAttribute('aria-invalid') === 'true' && node.getAttribute('aria-describedby').includes('error-message')"))
                    page.evaluate("() => { window.fetch = () => new Promise(() => {}); }")
                    page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                    page.locator("#login-button").click()
                    check("reduced motion disables loading animation", page.locator(".submit-button__spinner").evaluate("node => getComputedStyle(node).animationName === 'none'"))
                    check("loading is accessible", page.locator("#login-form").get_attribute("aria-busy") == "true" and "正在验证" in page.locator("#login-status").inner_text())
                finally:
                    context.close()
            scenario("keyboard", keyboard)

            def storage_recovery():
                context = context_for(browser)
                try:
                    context.add_init_script("window.__auditSetItem = Storage.prototype.setItem; Storage.prototype.setItem = function(){ throw new DOMException('Synthetic quota','QuotaExceededError'); }")
                    page = context.new_page()
                    calls = []
                    context.route("**/login", lambda route: (calls.append(True), route.fulfill(status=405, body="Synthetic blocked transport")))
                    page.goto(origin + "/web/auth/", wait_until="networkidle")
                    check("unwritable storage blocks authentication", page.locator("#login-button").is_disabled() and page.get_by_role("button", name="重新检查浏览器存储").is_visible() and not calls)
                    page.evaluate("() => { Storage.prototype.setItem = window.__auditSetItem; }")
                    page.get_by_role("button", name="重新检查浏览器存储").click()
                    check("explicit storage retry restores form without auth replay", page.locator("#login-button").is_enabled() and page.locator("#password").evaluate("node => node === document.activeElement") and not calls)
                finally:
                    context.close()
            scenario("storage-recovery", storage_recovery)

            def palette_contrast():
                context = context_for(browser)
                try:
                    page = context.new_page()
                    page.goto(origin + "/web/auth/", wait_until="networkidle")
                    ratios = page.evaluate("""() => {
                        function luminance(color) {
                            const rgb=color.match(/[\\d.]+/g).slice(0,3).map(Number).map(v=>{v/=255;return v<=.04045?v/12.92:((v+.055)/1.055)**2.4});
                            return rgb[0]*.2126+rgb[1]*.7152+rgb[2]*.0722;
                        }
                        const results=[];
                        for(const theme of ['light','dark']) for(const preset of ['jade','ocean','coral','anthropic','violet','slate','forest','plum','sand','ice','rose','ink']) {
                            document.documentElement.dataset.theme=theme;document.documentElement.dataset.themePreset=preset;
                            const style=getComputedStyle(document.querySelector('#login-button'));
                            const a=luminance(style.color),b=luminance(style.backgroundColor);
                            results.push({theme,preset,ratio:(Math.max(a,b)+.05)/(Math.min(a,b)+.05)});
                        }
                        return results;
                    }""")
                    check("all 24 theme primary labels retain contrast", all(item["ratio"] >= 4.5 for item in ratios), {"minimum_ratio": min(item["ratio"] for item in ratios), "variants": len(ratios)})
                finally:
                    context.close()
            scenario("palette-contrast", palette_contrast)

            for delayed_width in (940, 390):
                def delayed_init(delayed_width=delayed_width):
                    context = context_for(browser, width=delayed_width, appearance={"preference": "dark", "preset": "ink", "font": "consolas", "motion": "reduced"})
                    held = {}
                    try:
                        context.route("**/web/auth/login.js?*", lambda route: held.update(route=route))
                        page = context.new_page()
                        requests = []
                        page.on("request", lambda req: requests.append({"api_post": req.method == "POST", "query_leakage": "password" in parse_qs(urlsplit(req.url).query)}))
                        page.goto(origin + "/web/auth/", wait_until="commit")
                        page.locator("#password").wait_for(state="visible")
                        page.wait_for_function("document.documentElement.dataset.theme === 'dark' && document.documentElement.dataset.themePreset === 'ink'")
                        check(str(delayed_width) + " delayed init retains saved first-paint theme", page.locator("#login-button").is_disabled() and page.evaluate("document.documentElement.dataset.themeFont === 'consolas' && document.documentElement.scrollWidth === document.documentElement.clientWidth"))
                        shot(page, "login-delayed-dark-ink-" + str(delayed_width) + ".jpeg", before_load=True)
                        page.locator("#password").fill("synthetic-" + secrets.token_hex(12))
                        page.locator("#password").press("Enter")
                        page.wait_for_timeout(150)
                        check(str(delayed_width) + " delayed initialization cannot submit early", not any(item["api_post"] or item["query_leakage"] for item in requests))
                        held["route"].continue_()
                        page.wait_for_load_state("networkidle")
                        check(str(delayed_width) + " delayed initialization becomes usable without replay", page.locator("#login-button").is_enabled() and not any(item["api_post"] or item["query_leakage"] for item in requests))
                    finally:
                        if "route" in held:
                            try:
                                held["route"].abort()
                            except Exception:
                                pass
                        context.close()
                scenario("delayed-init", delayed_init)

            for failure_kind in ("502", "bad-json", "network"):
                def bootstrap_retry(failure_kind=failure_kind):
                    context = context_for(browser)
                    try:
                        context.add_init_script("localStorage.setItem('pivotflow_token','synthetic-bootstrap-session');localStorage.setItem('pivotflow_token_expiry',String(Date.now()+60000));localStorage.setItem('pivotflow_web_role','admin')")
                        calls = []
                        def respond(route):
                            calls.append(route.request.method)
                            if len(calls) > 1:
                                route.fulfill(status=200, content_type="application/json", body='{"success":true,"data":{"role":"admin"}}')
                            elif failure_kind == "network":
                                route.abort()
                            else:
                                route.fulfill(status=502 if failure_kind == "502" else 200, body='not JSON')
                        context.route("**/dashboard/session", respond)
                        page = context.new_page()
                        page.goto(origin + "/__audit/bootstrap", wait_until="networkidle")
                        retry = page.get_by_role("button", name="重试连接")
                        retry.wait_for(state="visible", timeout=1500)
                        check("bootstrap " + failure_kind + " retains session", page.evaluate("localStorage.getItem('pivotflow_token') === 'synthetic-bootstrap-session'"))
                        check("bootstrap " + failure_kind + " waits for explicit retry", calls == ["GET"])
                        shot(page, "bootstrap-" + failure_kind + "-retry.jpeg")
                        retry.focus()
                        page.keyboard.press("Enter")
                        page.get_by_text("Synthetic validated administrator", exact=True).wait_for(timeout=2000)
                        check("bootstrap " + failure_kind + " keyboard retry recovers", calls == ["GET", "GET"])
                    finally:
                        context.close()
                scenario("bootstrap", bootstrap_retry)
            browser.close()
    except Exception as exc:
        result["fatal_error_type"] = type(exc).__name__
    finally:
        # Browser.close runs before the Playwright connection is released above;
        # if normal execution finished, contexts are already closed.
        if browser is not None:
            try:
                if browser.is_connected():
                    browser.close()
                result["browser_closed"] = not browser.is_connected()
            except Exception:
                result["browser_closed"] = not browser.is_connected()
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
        result["server_closed"] = server.socket.fileno() == -1
        result["server_thread_closed"] = not thread.is_alive()
        with socket.socket() as probe:
            probe.settimeout(1)
            result["server_port_closed"] = probe.connect_ex(("127.0.0.1", port)) != 0
        result["source_unchanged_during_run"] = all(hashlib.sha256((root / name.lstrip("/")).read_bytes()).hexdigest() == digest for name, digest in disk_hashes.items())
        result["unexpected_server_requests"] = state["unexpected_server_requests"]
        result["pass"] = (result["fatal_error_type"] is None and all(item["pass"] for item in result["checks"]) and result["external_requests"] == 0 and state["unexpected_server_requests"] == 0 and result["source_unchanged_during_run"] and result["browser_closed"] and result["server_closed"] and result["server_thread_closed"] and result["server_port_closed"])
        (output / "result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
        print(json.dumps({"pass": result["pass"], "checks": len(result["checks"]), "failed_checks": [item["name"] for item in result["checks"] if not item["pass"]], "fatal_error_type": result["fatal_error_type"], "browser_closed": result["browser_closed"], "server_closed": result["server_closed"]}, ensure_ascii=False))
    return 0 if result["pass"] else 1


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--baseline", action="store_true")
    parser.add_argument("--case", action="append", default=[])
    args = parser.parse_args()
    raise SystemExit(run(args.root.resolve(), args.output.resolve(), args.baseline, args.case))
