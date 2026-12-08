"""R05 built-browser session actions against loopback synthetic APIs only."""
import argparse
import hashlib
import json
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from personal_baseline_smoke import asset_identity, command_output
from ui_refinement_smoke import RefinementData, StaticHandler


class SessionStaticHandler(StaticHandler):
    def do_GET(self):
        path=urlsplit(self.path).path
        if not path.startswith('/web/auth/'):
            return super().do_GET()
        relative=path.lstrip('/')+('index.html' if path.endswith('/') else '')
        target=(self.root/relative).resolve()
        if not target.is_relative_to((self.root/'web/auth').resolve()) or not target.is_file():
            self.send_error(404);return
        raw=target.read_bytes()
        self.send_response(200)
        self.send_header('Content-Type',{'.html':'text/html; charset=utf-8','.js':'text/javascript; charset=utf-8','.css':'text/css; charset=utf-8'}.get(target.suffix,'application/octet-stream'))
        self.send_header('Content-Length',str(len(raw)));self.send_header('Cache-Control','no-store');self.end_headers()
        try:self.wfile.write(raw)
        except (BrokenPipeError,ConnectionResetError,ConnectionAbortedError):pass


class SessionData(RefinementData):
    def __init__(self,case):
        super().__init__(case)
        self.actions=[];self.pending=[];self.fail=case.startswith(('logout-failure-retry','revoke-failure-retry','revoke-unknown'))
        self.hold='timeout' in case or 'late' in case or 'duplicate' in case
        self.bad='malformed' in case
        self.offline='network' in case;self.invalid=False;self.read_pending=[];self.extra_evidence=[]
        self.rechecking=False;self.startup_pending=[];self.startup_identities=[];self.contrast=[]
        if 'recheck-late' in case:self.hold=False;self.fail=True

    def route(self,route):
        request=route.request;path=urlsplit(request.url).path
        if path=='/dashboard/session' and self.rechecking:
            self.startup_identities.append(request.headers.get('authorization'))
            self.startup_pending.append(route)
        elif path=='/admin/auth-tokens' and self.case.startswith('api-late-'):
            self.read_pending.append(route)
        elif path=='/dashboard/session' and self.invalid:
            route.fulfill(status=401,content_type='application/json',body='{"success":false,"error":"expired"}')
        elif path in ('/logout','/admin/sessions/revoke-all'):
            assert request.method=='POST','Session action method must be POST'
            assert request.headers.get('authorization')=='Bearer synthetic-r05-old-session','Session action used wrong captured identity'
            self.actions.append(path)
            if self.case=='revoke-unknown-recheck':self.invalid=True
            if self.offline:route.abort('failed')
            elif self.hold:self.pending.append(route)
            else:self.reply(route)
        else:super().route(route)

    def reply(self,route):
        route.fulfill(status=503 if self.fail else 200,content_type='application/json',body='not-json' if self.bad else json.dumps({'success':not self.fail,'error':'synthetic_session_save_unavailable' if self.fail else '', 'data':None if self.fail else {'revoked':True,'message':'synthetic confirmed revocation'}}))

    def release(self):
        self.hold=False
        while self.startup_pending:
            route=self.startup_pending.pop(0)
            try:route.fulfill(status=200,content_type='application/json',body=json.dumps({'success':True,'data':{'role':'admin'}}))
            except Exception:pass
        while self.read_pending:
            route=self.read_pending.pop(0)
            try:route.fulfill(status=200,content_type='application/json',body=json.dumps({'success':True,'data':{'tokens':self.tokens}}))
            except Exception:pass
        while self.pending:
            route=self.pending.pop(0)
            try:self.reply(route)
            except Exception:pass


def sidebar(page,width):
    if width==390:page.get_by_role('button',name='打开导航',exact=True).click()


def wait_action(page,data):
    until=time.monotonic()+5
    while not data.actions and time.monotonic()<until:page.wait_for_timeout(30)
    assert data.actions,'Explicit session action not sent'


def stays_signed_in(page):
    assert '/web/console/' in page.url,'Unconfirmed server logout navigated away'
    assert page.evaluate("localStorage.getItem('pivotflow_token') === 'synthetic-r05-old-session'"),'Unconfirmed server logout discarded retry identity'


def normal(page,data,width):
    sidebar(page,width)
    page.get_by_role('button',name='退出登录',exact=True).click()
    page.wait_for_url('**/web/auth/**')
    expect(page.get_by_role('heading',name='登录控制台',exact=True)).to_be_visible()
    assert page.evaluate("localStorage.getItem('pivotflow_token') === null"),'Confirmed logout retained bearer'
    assert data.actions==['/logout']


def failed(page,data,width):
    sidebar(page,width)
    page.get_by_role('button',name='退出登录',exact=True).click()
    wait_action(page,data)
    expect(page.get_by_role('alert').filter(has_text='退出未完成')).to_be_visible(timeout=4000)
    stays_signed_in(page)
    data.fail=False
    page.get_by_role('button',name='重试退出',exact=True).click()
    page.wait_for_url('**/web/auth/**')
    expect(page.get_by_role('heading',name='登录控制台',exact=True)).to_be_visible()
    assert data.actions==['/logout','/logout']


def late_new_session(page,data,width):
    sidebar(page,width)
    page.get_by_role('button',name='退出登录',exact=True).click()
    wait_action(page,data)
    page.evaluate("localStorage.setItem('pivotflow_token','synthetic-r05-new-session');localStorage.setItem('pivotflow_token_expiry',String(Date.now()+3600000));localStorage.setItem('pivotflow_web_role','admin')")
    data.release()
    page.wait_for_timeout(450)
    assert page.evaluate("localStorage.getItem('pivotflow_token') === 'synthetic-r05-new-session'"),'Late old-session logout erased a newer login'
    assert '/web/console/' in page.url,'Late old-session logout navigated a newer session away'


def revoke_cancel(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    dialog=page.get_by_role('dialog')
    expect(dialog).to_be_visible()
    if 'large-text' in data.case:
        page.evaluate("""() => {for (const el of document.querySelectorAll('.console-modal p,.console-modal h2,.console-modal button')) { const size=parseFloat(getComputedStyle(el).fontSize);el.style.fontSize=(size*2)+'px';el.style.lineHeight='1.5' }}""")
        assert page.evaluate('document.documentElement.scrollWidth<=innerWidth+1'),'200% text caused page overflow'
        evidence=data.case+'-open.jpg';page.screenshot(path=str(data.output/evidence),type='jpeg',quality=82);data.extra_evidence.append(evidence)
    dialog.get_by_role('button',name='取消',exact=True).click()
    expect(dialog).not_to_be_visible()
    assert not data.actions,'Cancel caused a server mutation'
    stays_signed_in(page)


def revoke_success(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    dialog=page.get_by_role('dialog')
    expect(dialog).to_be_visible();assert not data.actions
    dialog.get_by_role('button',name='确认全部退出',exact=True).click()
    page.wait_for_url('**/web/auth/**')
    expect(page.get_by_role('heading',name='登录控制台',exact=True)).to_be_visible()
    assert data.actions==['/admin/sessions/revoke-all']
    assert page.evaluate("localStorage.getItem('pivotflow_token')===null")


def revoke_failure(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    dialog=page.get_by_role('dialog');dialog.get_by_role('button',name='确认全部退出',exact=True).click()
    expect(dialog.get_by_role('alert')).to_contain_text('退出未完成')
    stays_signed_in(page)
    if '-dark' in data.case:
        evidence=data.case+'-error.jpg';page.screenshot(path=str(data.output/evidence),type='jpeg',quality=82);data.extra_evidence.append(evidence)
    if data.case=='revoke-unknown-recheck':
        dialog.get_by_role('button',name='重新检查登录状态',exact=True).click()
    else:
        data.fail=False;dialog.get_by_role('button',name='重试全部退出',exact=True).click()
    page.wait_for_url('**/web/auth/**')
    expect(page.get_by_role('heading',name='登录控制台',exact=True)).to_be_visible()
    assert len(data.actions)==(1 if data.case=='revoke-unknown-recheck' else 2)


def revoke_keyboard(page,data,width):
    button=page.get_by_role('button',name='退出所有管理员会话',exact=True)
    button.focus();page.keyboard.press('Enter')
    expect(page.get_by_role('dialog')).to_be_visible()
    page.keyboard.press('Escape')
    expect(page.get_by_role('dialog')).not_to_be_visible()
    expect(button).to_be_focused()
    assert not data.actions


def recover_read_error(page,data,width):
    sidebar(page,width)
    page.get_by_role('button',name='退出登录',exact=True).click()
    wait_action(page,data)
    expect(page.get_by_role('alert')).to_contain_text('退出未完成')
    stays_signed_in(page)
    if 'timeout' in data.case:
        assert data.pending,'Timeout must hold an actual request'
        data.release();page.wait_for_timeout(300);stays_signed_in(page)
    data.bad=False;data.offline=False
    page.get_by_role('button',name='重试退出',exact=True).click()
    page.wait_for_url('**/web/auth/**')
    assert len(data.actions)==2


def duplicate(page,data,width):
    sidebar(page,width)
    button=page.get_by_role('button',name='退出登录',exact=True)
    button.evaluate("button=>{button.dispatchEvent(new MouseEvent('click',{bubbles:true}));button.dispatchEvent(new MouseEvent('click',{bubbles:true}))}")
    wait_action(page,data);expect(button).to_be_disabled()
    page.wait_for_timeout(300);assert len(data.actions)==1,'Duplicate click caused repeated mutation'
    data.release();page.wait_for_url('**/web/auth/**')


def storage_failure(page,data,width):
    sidebar(page,width)
    method='getItem' if 'read' in data.case else 'removeItem'
    page.evaluate("method=>{window.__r05Storage=Storage.prototype[method];Storage.prototype[method]=function(key){if(key==='pivotflow_token')throw new DOMException('synthetic denied','SecurityError');return window.__r05Storage.call(this,key)}}",method)
    page.get_by_role('button',name='退出登录',exact=True).click()
    expect(page.get_by_role('alert')).to_contain_text('站点存储')
    page.evaluate("method=>{Storage.prototype[method]=window.__r05Storage}",method)
    stays_signed_in(page)
    assert len(data.actions)==(0 if method=='getItem' else 1)
    page.get_by_role('button',name='重试退出',exact=True).click()
    page.wait_for_url('**/web/auth/**')


def api_late(page,data,width):
    until=time.monotonic()+5
    while not data.read_pending and time.monotonic()<until:page.wait_for_timeout(25)
    assert data.read_pending,'Old-session API read not actually held'
    page.evaluate("localStorage.setItem('pivotflow_token','synthetic-r05-new-session')")
    route=data.read_pending.pop(0)
    route.fulfill(status=401 if data.case.endswith('401') else 200,content_type='application/json',body=json.dumps({'success':True,'data':{'tokens':data.tokens}}))
    expect(page.get_by_role('alert').filter(has_text='会话已变化')).to_be_visible()
    assert page.evaluate("localStorage.getItem('pivotflow_token')==='synthetic-r05-new-session'")
    assert '/web/console/' in page.url
    assert not data.actions


def revoke_unmount(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    page.get_by_role('dialog').get_by_role('button',name='确认全部退出',exact=True).click()
    wait_action(page,data)
    assert data.pending,'Unmount must cancel an actual pending observer'
    page.evaluate("location.hash='#/connect'")
    expect(page.get_by_role('heading',name='接入配置',exact=True)).to_be_visible()
    data.release();page.wait_for_timeout(400)
    stays_signed_in(page)
    assert data.actions==['/admin/sessions/revoke-all']


def revoke_recheck_race(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    dialog=page.get_by_role('dialog');dialog.get_by_role('button',name='确认全部退出',exact=True).click()
    expect(dialog.get_by_role('alert')).to_contain_text('退出未完成')
    data.rechecking=True
    dialog.get_by_role('button',name='重新检查登录状态',exact=True).click()
    def wait_startup():
        until=time.monotonic()+4
        while not data.startup_pending and time.monotonic()<until:page.wait_for_timeout(25)
        assert data.startup_pending,'Current identity was not independently verified after reload'
    wait_startup()
    assert data.startup_identities==['Bearer synthetic-r05-old-session']
    page.evaluate("localStorage.setItem('pivotflow_token','synthetic-r05-new-session');localStorage.setItem('pivotflow_token_expiry',String(Date.now()+3600000));localStorage.setItem('pivotflow_web_role','pending-new-verification')")
    old=data.startup_pending.pop(0)
    old.fulfill(status=401 if data.case.endswith('401') else 200,content_type='application/json',body=json.dumps({'success':True,'data':{'role':'admin'}}))
    wait_startup()
    assert data.startup_identities==['Bearer synthetic-r05-old-session','Bearer synthetic-r05-new-session']
    assert page.evaluate("localStorage.getItem('pivotflow_token')==='synthetic-r05-new-session'"),'Old recheck erased a new login'
    assert page.evaluate("localStorage.getItem('pivotflow_web_role')==='pending-new-verification'"),'Old successful role published before new identity verification'
    assert '/web/console/' in page.url
    expect(page.get_by_role('heading',name='系统设置',exact=True)).not_to_be_visible()
    current=data.startup_pending.pop(0)
    current.fulfill(status=200,content_type='application/json',body=json.dumps({'success':True,'data':{'role':'admin'}}))
    expect(page.get_by_role('heading',name='系统设置',exact=True)).to_be_visible()
    assert page.evaluate("localStorage.getItem('pivotflow_token')==='synthetic-r05-new-session' && localStorage.getItem('pivotflow_web_role')==='admin'")
    assert data.actions==['/admin/sessions/revoke-all']


def revoke_contrast(page,data,width):
    page.get_by_role('button',name='退出所有管理员会话',exact=True).click()
    button=page.get_by_role('dialog').get_by_role('button',name='确认全部退出',exact=True)
    def measure(state):
        colors=button.evaluate(r"""button => {
          const style=getComputedStyle(button), canvas=document.createElement('canvas');canvas.width=1;canvas.height=1;
          const context=canvas.getContext('2d');
          const rgb=color=>{context.clearRect(0,0,1,1);context.fillStyle=color;context.fillRect(0,0,1,1);return [...context.getImageData(0,0,1,1).data]};
          const stops=style.backgroundImage.match(/(?:rgba?|color)\([^)]*\)/g);return {opacity:Number(style.opacity),foreground:rgb(style.color),backgrounds:stops ? stops.map(rgb) : [rgb(style.backgroundColor)]};
        }""")
        assert colors['opacity']==1 and all(color[3]==255 for color in colors['backgrounds']),f'Contrast calculation needs opaque action colors: {colors}'
        def luminance(values):
            linear=[x/255/12.92 if x/255<=0.04045 else ((x/255+0.055)/1.055)**2.4 for x in values[:3]]
            return sum(x*w for x,w in zip(linear,(.2126,.7152,.0722)))
        foreground=luminance(colors['foreground'])
        ratio=min((max(foreground,luminance(background))+.05)/(min(foreground,luminance(background))+.05) for background in colors['backgrounds'])
        data.contrast.append({'state':state,'ratio':round(ratio,3),'colors':colors})
        assert ratio>=4.5,f'{state} confirmation button contrast {ratio:.2f}:1 below4.5:1; colors={colors}'
        evidence=data.case+'-'+state+'.jpg';page.screenshot(path=str(data.output/evidence),type='jpeg',quality=82);data.extra_evidence.append(evidence)
    measure('normal');button.hover();measure('hover')
    data.hold=True;button.click();wait_action(page,data)
    button=page.get_by_role('dialog').get_by_role('button',name='正在确认退出',exact=True)
    expect(button).to_be_disabled();measure('waiting')
    data.release();page.wait_for_url('**/web/auth/**')
    assert data.actions==['/admin/sessions/revoke-all']


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root',type=Path,default=Path(__file__).resolve().parents[1])
    parser.add_argument('--output',type=Path,required=True)
    parser.add_argument('--case',action='append')
    args=parser.parse_args();root=args.root.resolve()
    specs=[('logout-normal',normal,1440),('logout-normal-390',normal,390),
        ('logout-failure-retry',failed,1440),('logout-failure-retry-390',failed,390),
        ('logout-late-new-session',late_new_session,1440),('logout-malformed',recover_read_error,1440),
        ('logout-network',recover_read_error,1440),('logout-timeout-late',recover_read_error,1440),
        ('logout-duplicate-click',duplicate,1440),('logout-storage-read-denied',storage_failure,1440),
        ('logout-storage-remove-denied',storage_failure,1440),('api-late-401',api_late,1440),('api-late-200',api_late,1440),
        ('revoke-confirm-cancel',revoke_cancel,1440),('revoke-keyboard-cancel',revoke_keyboard,1440),
        ('revoke-success',revoke_success,1440),('revoke-success-390',revoke_success,390),
        ('revoke-failure-retry',revoke_failure,1440),('revoke-failure-retry-390',revoke_failure,390),
        ('revoke-unknown-recheck',revoke_failure,1440),('revoke-success-1024',revoke_success,1024),
        ('revoke-success-1280',revoke_success,1280),('revoke-failure-retry-dark',revoke_failure,1440),
        ('revoke-large-text-390',revoke_cancel,390),('revoke-unmount-late',revoke_unmount,1440),('revoke-recheck-late-401',revoke_recheck_race,1440),('revoke-recheck-late-200',revoke_recheck_race,1440),('revoke-contrast-light',revoke_contrast,1440),('revoke-contrast-dark',revoke_contrast,1440)]
    if args.case:
        assert not set(args.case)-{s[0] for s in specs},'Unknown case'
        specs=[s for s in specs if s[0] in args.case]
    args.output.mkdir(parents=True,exist_ok=False)
    result={'pass':False,'checks':[],'unexpected_events':[],'server_closed':False,'environment':{'source_commit':command_output(root,['git','-c','safe.directory='+root.as_posix(),'rev-parse','HEAD']),'assets':asset_identity(root),'database':'none; synthetic intercepted API','network_simulated_latency_ms':200,'timeout_test_clock_ms':{'timeout_cases':800,'other_cases':12000},'test_source_sha256':hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),'product_sources':{name:hashlib.sha256((root/name).read_bytes()).hexdigest() for name in ('console/src/main.tsx','console/src/sessionBootstrap.ts','web/auth/loginRequest.js','console/src/api.ts','console/src/App.tsx','console/src/sessionActions.ts','console/src/sessionActions.css','console/src/pages/AdminSessionsPanel.tsx','console/src/pages/SystemSettingsPageV2.tsx')}}}
    server=ThreadingHTTPServer(('127.0.0.1',0),partial(SessionStaticHandler,root=root))
    thread=Thread(target=server.serve_forever,daemon=True);thread.start();origin=f'127.0.0.1:{server.server_port}'
    try:
        with sync_playwright() as pw:
            browser=pw.chromium.launch()
            try:
                for name,callback,width in specs:
                    data=SessionData(name);data.output=args.output
                    context=browser.new_context(viewport={'width':width,'height':900},reduced_motion='reduce',color_scheme='dark' if '-dark' in name else 'light')
                    context.add_init_script("""if (!sessionStorage.getItem('__r05initialized')) { sessionStorage.setItem('__r05initialized','1');localStorage.setItem('pivotflow_token','synthetic-r05-old-session');localStorage.setItem('pivotflow_token_expiry',String(Date.now()+3600000));localStorage.setItem('pivotflow_web_role','admin'); } const rawFetch=window.fetch.bind(window);window.fetch=(...args)=>new Promise(resolve=>setTimeout(resolve,200)).then(()=>rawFetch(...args));""")
                    if 'timeout' in name:
                        context.add_init_script("const rawTimer=window.setTimeout.bind(window);window.setTimeout=(callback,delay,...rest)=>rawTimer(callback,delay===12000?800:delay,...rest)")
                    page=context.new_page();page.set_default_timeout(5000);page.set_default_navigation_timeout(15000)
                    page.on('pageerror',lambda error,n=name:result['unexpected_events'].append({'case':n,'pageerror':str(error)}))
                    def intercept(route):
                        request=route.request;parsed=urlsplit(request.url);path=parsed.path
                        allowed=request.method=='POST' and path in ('/logout','/admin/sessions/revoke-all')
                        if parsed.netloc!=origin or (request.method!='GET' and not allowed) or path.startswith(('/v1/','/v1beta/')):
                            result['unexpected_events'].append({'case':name,'blocked':path,'method':request.method});route.abort('blockedbyclient')
                        elif path.startswith(('/admin/','/dashboard/','/public/')) or path=='/logout':data.route(route)
                        else:route.continue_()
                    context.route('**/*',intercept)
                    context.route_web_socket('**/*',lambda socket: (result['unexpected_events'].append({'case':name,'websocket':'blocked'}),socket.close()))
                    started=time.perf_counter();check={'case':name,'pass':False}
                    try:
                        route='/system?section=system-access' if name.startswith('revoke') else '/connect'
                        page.goto(f'http://{origin}/web/console/#{route}',wait_until='domcontentloaded')
                        expect(page.get_by_role('heading',name='系统设置' if name.startswith('revoke') else '接入配置',exact=True)).to_be_visible()
                        callback(page,data,width)
                        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth+1'),'Page horizontal overflow'
                        check['pass']=True
                    except Exception as error:
                        check['error']=f'{type(error).__name__}: {error}'[:2000]
                    finally:
                        check['actions']=data.actions.copy();check['extra_evidence']=data.extra_evidence.copy();check['startup_identities']=data.startup_identities.copy();check['contrast']=data.contrast.copy()
                        data.release()
                        try:page.screenshot(path=str(args.output/(name+'.jpg')),type='jpeg',quality=82);check['evidence']=name+'.jpg'
                        except Exception as error:check['pass']=False;check['screenshot_error']=str(error)
                        check['seconds']=round(time.perf_counter()-started,3);result['checks'].append(check)
                        context.unroute_all(behavior='ignoreErrors');context.close()
            finally:browser.close()
    except Exception as error:result['fatal_error']=f'{type(error).__name__}: {error}'
    finally:
        server.shutdown();server.server_close();thread.join(timeout=5);result['server_closed']=not thread.is_alive()
    result['pass']=len(result['checks'])==len(specs) and all(c['pass'] for c in result['checks']) and not result['unexpected_events'] and not result.get('fatal_error') and result['server_closed']
    (args.output/'result.json').write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps({'pass':result['pass'],'checks':len(result['checks']),'failed':[c['case'] for c in result['checks'] if not c['pass']],'server_closed':result['server_closed']}))
    return 0 if result['pass'] else 1


if __name__=='__main__':raise SystemExit(main())
