"""R06 actual built-console recovery controls with isolated synthetic APIs."""
import argparse
import hashlib
import json
import re
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from resource_navigation_smoke import NavigationData
from ui_refinement_smoke import Runner, StaticHandler
from personal_baseline_smoke import asset_identity, command_output

class RecoveryData(NavigationData):
    def __init__(self, case, output=None):
        super().__init__(case)
        self.output = output
        self.kind = "antigravity" if "antigravity" in case else "codex"
        for row in self.channels[:2]:
            row["auth_type"] = self.kind + "_oauth"
        self.state = "save_pending" if "save-pending" in case else "metadata_pending" if "metadata-pending" in case else "ready"
        self.states = {3000:self.state,3001:"ready"}
        self.config_saves = []
        self.fail_config_recheck = "model-recheck-failure" in case
        if "model-" in case or "save-mutual" in case:
            self.channels[0]["models"] = [{"model":"original-model","redirect_model":"","disabled":False}]
        self.usage_reads = []
        self.contrast = []
        self.status_reads = []
        self.refresh_writes = []
        self.mutation_pending = []
        self.hold_refresh = "timeout" in case or case.startswith("late-") or "single-flight" in case or "save-mutual" in case
        self.fail_status = "status-failure" in case

    def permits_mutation(self, request):
        path = urlsplit(request.url).path
        if request.method=="PUT" and path=="/admin/channels/3000" and ("model-" in self.case or "save-mutual" in self.case): return True
        return request.method == "POST" and bool(re.fullmatch(r"/admin/channels/\d+/(oauth-usage|(?:codex|antigravity)-credential/refresh)", path))

    def editor_response(self, route):
        channel=next(c for c in self.channels if c['id']==int(urlsplit(route.request.url).path.split('/')[3]))
        self.fulfill(route,{'channel':channel,'keys':[],'oauth_model_revision':('b' if len(channel['models'])>1 else 'a')*64,
            'model_stats':{'available':True,'items':[]},'url_stats':{'available':True,'items':[]},'features':{'scheduled_check_enabled':False}})

    def status(self, route):
        time.sleep(.2)
        state=self.states.get(int(urlsplit(route.request.url).path.split('/')[3]),"ready")
        self.fulfill(route, {"credential_state": state, "credential_saved": state in ("ready", "metadata_pending"),
            "can_refresh": state == "ready", "can_recover": state in ("save_pending", "metadata_pending"), "message": "合成恢复状态"})

    def refreshed(self, route):
        channel_id=int(urlsplit(route.request.url).path.split("/")[3])
        if "unknown" in self.case:
            self.states[channel_id] = "unknown"
            route.fulfill(status=409, content_type="application/json", body=json.dumps({"success":False,"error":"synthetic-ui-private-error-material", "data":{"credential_state":"unknown","credential_saved":False}}))
        elif "metadata-error" in self.case and len(self.refresh_writes)==1:
            self.states[channel_id] = "metadata_pending"
            route.fulfill(status=503, content_type="application/json", body=json.dumps({"success":False,"error":"OAuth 凭证已保存，元数据待恢复", "data":{"credential_state":"metadata_pending","credential_saved":True}}))
        else:
            self.states[channel_id] = "ready"
            if "model-" in self.case or "save-mutual" in self.case:
                self.channels[0]["models"] = [{"model":"original-model","redirect_model":"","disabled":False},{"model":"refreshed-model","redirect_model":"","disabled":False}]
            self.fulfill(route, {"oauth_credential":{"type":self.kind,"access_token":"synthetic-ui-access-private","refresh_token":"synthetic-ui-refresh-private"}, "credential_state":"ready", "credential_saved":True})

    def route(self, route):
        path = urlsplit(route.request.url).path
        if path=="/admin/channels/3000" and route.request.method=="PUT":
            payload=route.request.post_data_json
            self.config_saves.append(payload)
            self.channels[0].update(payload)
            self.fulfill(route,self.channels[0])
            return
        if path=="/admin/channels/3000/editor" and self.refresh_writes and self.fail_config_recheck:
            self.editor_reads.append(path)
            route.fulfill(status=503,content_type="application/json",body='{"success":false,"error":"synthetic_configuration_read_failed"}')
            return
        if path.endswith("/oauth-recovery"):
            self.status_reads.append(path)
            if self.fail_status:
                route.fulfill(status=503,content_type="application/json",body='{"success":false,"error":"synthetic_status_failure"}')
            else:
                self.status(route)
            return
        if path.endswith("/oauth-usage"):
            self.usage_reads.append(path)
            self.fulfill(route,{"provider":self.kind,"windows":[]})
            return
        if path.endswith("-credential/refresh"):
            self.refresh_writes.append(route.request.post_data_json)
            if self.hold_refresh:
                self.mutation_pending.append(route)
            else:
                self.refreshed(route)
            return
        super().route(route)


def panel(page):
    result = page.get_by_role("region", name="OAuth 凭证", exact=True)
    expect(result).to_be_visible()
    result.scroll_into_view_if_needed()
    return result


def fresh(page):
    box=panel(page)
    box.get_by_role("button",name="刷新凭证",exact=True).click()
    expect(box.get_by_role("group",name="确认刷新凭证",exact=True)).to_be_visible()
    box.get_by_role("button",name="确认刷新",exact=True).click()
    return box


def entry(page,data):
    box=panel(page)
    expect(box).to_contain_text("当前凭证已保存")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_enabled()
    assert len(data.status_reads)==1
    assert data.refresh_writes==[], "Editor mount started an exchange"
    assert data.usage_reads==[], "Editor mount implicitly contacted upstream usage"


def cancel(page,data):
    box=panel(page)
    trigger=box.get_by_role("button",name="刷新凭证",exact=True)
    trigger.click()
    box.get_by_role("button",name="取消刷新",exact=True).click()
    expect(box.get_by_role("group",name="确认刷新凭证",exact=True)).to_have_count(0)
    expect(trigger).to_be_focused()
    assert data.refresh_writes==[]


def success(page,data):
    box=panel(page)
    page.get_by_role("textbox",name="渠道名称",exact=True).fill("尚未保存的个人草稿")
    fresh(page)
    expect(box).to_contain_text("凭证已保存")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_enabled()
    expect(page.get_by_role("textbox",name="渠道名称",exact=True)).to_have_value("尚未保存的个人草稿")
    assert data.refresh_writes==[{"recover_only":False}]


def recovery(page,data):
    box=panel(page)
    expect(box).to_contain_text("元数据待恢复" if "metadata" in data.case else "新凭证待保存")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    box.get_by_role("button",name="恢复已知结果",exact=True).click()
    expect(box).to_contain_text("恢复完成")
    assert data.refresh_writes==[{"recover_only":True}]


def unknown(page,data):
    box=fresh(page)
    expect(box).to_contain_text("刷新结果未知")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    expect(box.get_by_role("button",name="恢复已知结果",exact=True)).to_have_count(0)
    box.get_by_role("button",name="重新读取状态",exact=True).click()
    expect(box).to_contain_text("重新认证")
    assert len(data.refresh_writes)==1
    page.reload(wait_until="networkidle")
    box=panel(page)
    expect(box).to_contain_text("刷新结果未知")
    assert len(data.refresh_writes)==1


def status_failure(page,data):
    box=panel(page)
    expect(box).to_contain_text("状态暂不可用")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    data.fail_status=False
    box.get_by_role("button",name="重新读取状态",exact=True).click()
    expect(box).to_contain_text("当前凭证已保存")
    assert data.refresh_writes==[]


def keyboard_cancel(page,data):
    box=panel(page)
    trigger=box.get_by_role("button",name="刷新凭证",exact=True)
    trigger.focus();page.keyboard.press("Enter")
    expect(box.get_by_role("group",name="确认刷新凭证",exact=True)).to_be_visible()
    page.keyboard.press("Escape")
    expect(page.get_by_role("dialog",name="编辑渠道",exact=True)).to_be_visible()
    expect(box.get_by_role("group",name="确认刷新凭证",exact=True)).to_have_count(0)
    expect(trigger).to_be_focused()
    assert data.refresh_writes==[]


def wait_mutation(page,data):
    limit=time.monotonic()+3
    while not data.mutation_pending and time.monotonic()<limit:page.wait_for_timeout(10)
    assert data.mutation_pending,"Expected controlled pending credential operation"


def single_flight(page,data):
    box=panel(page)
    box.get_by_role("button",name="刷新凭证",exact=True).click()
    box.get_by_role("button",name="确认刷新",exact=True).evaluate("el=>{el.click();el.click()}")
    wait_mutation(page,data)
    expect(box).to_contain_text("正在处理凭证")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    assert len(data.refresh_writes)==1
    data.hold_refresh=False;data.refreshed(data.mutation_pending.pop(0))
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_enabled()
    assert len(data.refresh_writes)==1


def timeout(page,data):
    panel(page)
    page.evaluate("() => {const native=window.setTimeout;window.setTimeout=(fn,ms,...args)=>native(fn,ms===120000?600:ms,...args)}")
    box=fresh(page);wait_mutation(page,data)
    expect(box).to_contain_text("结果尚未确认")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    assert len(data.refresh_writes)==1
    box.get_by_role("button",name="重新读取状态",exact=True).click()
    expect(box).to_contain_text("当前凭证已保存")
    data.refreshed(data.mutation_pending.pop(0))
    expect(box).to_contain_text("当前凭证已保存")
    assert len(data.refresh_writes)==1


def late(page,data):
    fresh(page);wait_mutation(page,data)
    page.get_by_role("button",name="关闭弹窗",exact=True).click()
    expect(page.get_by_role("dialog")).to_have_count(0)
    page.evaluate("location.hash='/channels?focus_channel_id=3001'")
    box=panel(page)
    expect(box).to_contain_text("当前凭证已保存")
    expected_name=next(c['name'] for c in data.channels if c['id']==3001)
    expect(page.get_by_role("textbox",name="渠道名称",exact=True)).to_have_value(expected_name)
    data.refreshed(data.mutation_pending.pop(0))
    expect(box).to_contain_text("当前凭证已保存")
    expect(page.get_by_role("textbox",name="渠道名称",exact=True)).to_have_value(expected_name)
    assert len(data.refresh_writes)==1


def metadata_error(page,data):
    box=fresh(page)
    expect(box).to_contain_text("凭证已保存，元数据待恢复")
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_disabled()
    box.get_by_role("button",name="恢复已知结果",exact=True).click()
    expect(box).to_contain_text("恢复完成")
    assert data.refresh_writes==[{"recover_only":False},{"recover_only":True}]


def no_secrets(page):
    values=page.evaluate("() => ({text:document.body.innerText,url:location.href,local:{...localStorage},session:{...sessionStorage}})")
    serialized=json.dumps(values)
    assert not any(value in serialized for value in ('synthetic-ui-access-private','synthetic-ui-refresh-private','synthetic-ui-private-error-material')),"Credential or raw failure leaked into visible/persistent browser state"



def confirmation_contrast(page,data):
    box=panel(page)
    box.get_by_role("button",name="刷新凭证",exact=True).click()
    button=box.get_by_role("button",name="确认刷新",exact=True)
    for state in ("normal","hover"):
        if state=="hover": button.hover()
        colors=button.evaluate(r"""button => {
          const style=getComputedStyle(button),canvas=document.createElement('canvas');canvas.width=1;canvas.height=1;
          const context=canvas.getContext('2d');
          const rgb=color=>{context.clearRect(0,0,1,1);context.fillStyle=color;context.fillRect(0,0,1,1);return [...context.getImageData(0,0,1,1).data]};
          return {opacity:Number(style.opacity),foreground:rgb(style.color),background:rgb(style.backgroundColor)};
        }""")
        assert colors['opacity']==1 and colors['background'][3]==255,'Action colors must be opaque for measurement'
        def luminance(values):
            linear=[x/255/12.92 if x/255<=.04045 else ((x/255+.055)/1.055)**2.4 for x in values[:3]]
            return sum(x*w for x,w in zip(linear,(.2126,.7152,.0722)))
        fg,bg=luminance(colors['foreground']),luminance(colors['background'])
        ratio=(max(fg,bg)+.05)/(min(fg,bg)+.05)
        data.contrast.append({'state':state,'ratio':round(ratio,3),'colors':colors})
        page.evaluate("([state,ratio])=>document.querySelector('.oauth-refresh-confirm').dataset[state+'Contrast']=String(ratio)",[state,round(ratio,3)])
        assert ratio>=4.5,f'{state} confirmation contrast {ratio:.3f}:1 below4.5:1'
    page.screenshot(path=str(data.output/(data.case+'-confirmation.jpg')),type='jpeg',quality=82)
    box.get_by_role("button",name="取消刷新",exact=True).click()
    assert not data.refresh_writes,'Contrast inspection sent an exchange'


def model_sync(page,data):
    panel(page)
    page.get_by_role("textbox",name="渠道名称",exact=True).fill("仅修改名称的个人草稿")
    box=fresh(page)
    expect(box.get_by_role("button",name="刷新凭证",exact=True)).to_be_enabled()
    page.get_by_role("button",name="保存渠道",exact=True).click()
    expect(page.get_by_role("dialog")).to_have_count(0)
    assert len(data.config_saves)==1
    assert data.config_saves[0]["name"]=="仅修改名称的个人草稿"
    assert [m['model'] for m in data.config_saves[0]['models']]==["original-model","refreshed-model"],"Saving a name reverted models reconciled by the acknowledged refresh"


def save_mutual(page,data):
    fresh(page);wait_mutation(page,data)
    expect(page.get_by_role("button",name="保存渠道",exact=True)).to_be_disabled()
    data.hold_refresh=False;data.refreshed(data.mutation_pending.pop(0))
    expect(page.get_by_role("button",name="保存渠道",exact=True)).to_be_enabled()
    assert data.config_saves==[]


def model_conflict(page,data):
    panel(page)
    page.get_by_role("textbox",name="第 1 个上游映射",exact=True).fill("my-personal-upstream")
    fresh(page)
    expect(page.get_by_role("alert").filter(has_text="模型草稿与最新配置")).to_be_visible()
    expect(page.get_by_role("button",name="保存渠道",exact=True)).to_be_disabled()
    page.get_by_role("alert").filter(has_text="模型草稿与最新配置").scroll_into_view_if_needed()
    page.screenshot(path=str(data.output/(data.case+"-conflict.jpg")),type="jpeg",quality=82)
    page.get_by_role("button",name="保留模型草稿" if "keep" in data.case else "使用最新模型",exact=True).click()
    page.get_by_role("button",name="保存渠道",exact=True).click()
    expect(page.get_by_role("dialog")).to_have_count(0)
    assert len(data.config_saves)==1
    if "keep" in data.case:
        assert len(data.config_saves[0]['models'])==1 and data.config_saves[0]['models'][0]['redirect_model']=='my-personal-upstream'
    else:
        assert [m['model'] for m in data.config_saves[0]['models']]==["original-model","refreshed-model"]


def model_recheck_failure(page,data):
    panel(page);fresh(page)
    expect(page.get_by_role("alert").filter(has_text="配置核对未完成")).to_be_visible()
    expect(page.get_by_role("button",name="保存渠道",exact=True)).to_be_disabled()
    page.get_by_role("alert").filter(has_text="配置核对未完成").scroll_into_view_if_needed()
    page.screenshot(path=str(data.output/(data.case+"-blocked.jpg")),type="jpeg",quality=82)
    data.fail_config_recheck=False
    page.get_by_role("button",name="重新核对渠道配置",exact=True).click()
    expect(page.get_by_role("button",name="保存渠道",exact=True)).to_be_enabled()
    assert len(data.refresh_writes)==1 and len(data.editor_reads)>=3


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root",type=Path,default=Path(__file__).resolve().parents[1])
    parser.add_argument("--output",type=Path,required=True)
    parser.add_argument("--case",action="append")
    args=parser.parse_args()
    specs=[("entry",entry,1440),("cancel",cancel,1440),("success",success,1440),
        ("save-pending",recovery,1440),("metadata-pending",recovery,1440),("unknown",unknown,1440),
        ("status-failure",status_failure,1440),("antigravity-success",success,1440),
        ("entry-1280",entry,1280),("entry-1024",entry,1024),("entry-mobile",entry,390),("entry-dark",entry,1440),
        ("keyboard-cancel",keyboard_cancel,1440),("single-flight",single_flight,1440),("timeout",timeout,1440),
        ("late-success",late,1440),("late-unknown",late,1440),("metadata-error",metadata_error,1440),
        ("antigravity-save-pending",recovery,1440),("antigravity-unknown",unknown,1440),
        ("model-sync",model_sync,1440),("save-mutual",save_mutual,1440),
        ("model-conflict-latest",model_conflict,1440),("model-conflict-keep",model_conflict,1440),
        ("model-recheck-failure",model_recheck_failure,1440),
        ("confirmation-light",confirmation_contrast,1440),("confirmation-dark",confirmation_contrast,1440)]
    if args.case:
        if set(args.case)-{s[0] for s in specs}:parser.error("unknown case")
        specs=[s for s in specs if s[0] in args.case]
    args.output.mkdir(parents=True,exist_ok=False)
    server=ThreadingHTTPServer(("127.0.0.1",0),partial(StaticHandler,root=args.root.resolve()))
    server.daemon_threads=True
    thread=Thread(target=server.serve_forever,daemon=True);thread.start()
    result={"pass":False,"checks":[],"unexpected_events":[],"server_closed":False,"environment":{
        "source_commit":command_output(args.root,["git","-c","safe.directory="+str(args.root.resolve()),"rev-parse","HEAD"]),
        "assets":asset_identity(args.root),"network":"loopback static assets + intercepted synthetic APIs; no real tokens/upstream", "network_simulated_latency_ms":{"status":200},"timeout_test_clock_ms":600,"test_source_sha256":hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}}
    try:
        with sync_playwright() as pw:
            browser=pw.chromium.launch(headless=True,args=["--no-proxy-server","--disable-background-networking"])
            try:
                runner=Runner(browser,f"http://127.0.0.1:{server.server_port}",args.output,[],data_factory=lambda case: RecoveryData(case,args.output))
                for name,callback,width in specs:
                    def checked(page,data):
                        try:
                            callback(page,data)
                            no_secrets(page)
                        finally:
                            if data.contrast: result.setdefault('contrast',{})[data.case]=data.contrast
                            while data.mutation_pending:
                                data.refreshed(data.mutation_pending.pop(0))
                    runner.case(name,checked,path="/channels?focus_channel_id=3000",width=width,height=844 if width==390 else 900,
                        touch=width==390,theme="dark" if name.endswith("dark") else "light")
                result.update(checks=runner.results,unexpected_events=runner.events)
            finally:browser.close()
    except Exception as error:result["fatal_error"]=f"{type(error).__name__}: {error}"
    finally:
        server.shutdown();server.server_close();thread.join(timeout=5);result["server_closed"]=not thread.is_alive()
    result["pass"]=len(result["checks"])==len(specs) and all(c["pass"] for c in result["checks"]) and not result["unexpected_events"] and not result.get("fatal_error") and result["server_closed"]
    (args.output/"result.json").write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding="utf-8")
    print(json.dumps({"pass":result["pass"],"checks":len(result["checks"]),"failed":[c["case"] for c in result["checks"] if not c["pass"]],"server_closed":result["server_closed"]}))
    return 0 if result["pass"] else 1

if __name__=="__main__":raise SystemExit(main())
