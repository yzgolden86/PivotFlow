"""R04 isolated connection reads against built assets and synthetic APIs only."""
import argparse
import copy
import hashlib
import json
import re
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright
from personal_baseline_smoke import asset_identity, command_output
from ui_refinement_smoke import RefinementData, StaticHandler


class ConnectData(RefinementData):
    def __init__(self, case):
        super().__init__(case)
        template=copy.deepcopy(self.tokens[0]);self.token_template=copy.deepcopy(template)
        self.create_writes=[];self.fail_create=case=='create-write-failure';self.fail_metadata_after_create=case=='create-metadata-retry'
        self.tokens=[{**copy.deepcopy(template),'id':7000+i,'description':f'个人令牌 {i}',
                     'is_active':True,'expires_at':0,'cost_limit_usd':0,'cost_used_usd':0,
                     'allowed_models':[],'allowed_protocols':[],'allowed_channel_ids':[],
                     'token_recoverable':True,'token':''} for i in (1,2)]
        self.hold_facts=case in ('token-ready-with-hung-facts','configuration-timeout-retry','configuration-collapse-late')
        self.fail_tokens=case=='token-failure-not-empty'
        self.hold_tokens=case=='token-timeout-retry-late'
        self.malformed_tokens=case=='token-malformed'
        self.hold_reveal=case in ('reveal-timeout-retry-late','reveal-token-change-late')
        self.wrong_reveal=case=='reveal-wrong-id'
        self.hold_model_protocol='codex' if case=='model-protocol-late' else ''
        self.fail_model=case=='model-failure-not-empty'
        self.model_revision=''
        self.model_empty=case=='model-empty'
        self.hold_model_protocol='codex' if case in ('model-protocol-late','model-timeout-retry-late','model-unmount-late') else self.hold_model_protocol
        self.config_source='inventory' if 'inventory-' in case else 'channels' if 'channels-' in case else 'facts'
        self.hold_config=case.startswith('config-') and '-timeout-' in case
        self.fail_config=case.startswith('config-') and '-failure-' in case
        self.probe_pending=[];self.probe_calls=[];self.hold_probe=case=='probe-cancel-late'
        if case=='token-empty':self.tokens=[]
        if case=='token-inactive':self.tokens[0]['is_active']=False
        if case=='token-budget-used':self.tokens[0].update(cost_limit_usd=1,cost_used_usd=1)
        if case=='token-expired':self.tokens[0]['expires_at']=1
        if 'long' in case:
            for token in self.tokens:token['description']='个人常用令牌与很长的用途说明 ' * 10
        self.pending=[];self.model_reads=[];self.secret_reads=[]

    def reply(self, route, kind, payload, status=200, hold=False):
        response=json.dumps(payload)
        if hold:self.pending.append((kind,route,response,status))
        else:route.fulfill(status=status,content_type='application/json',body=response)

    def route(self, route):
        request=route.request;parsed=urlsplit(request.url);path=parsed.path
        if path=='/admin/auth-tokens' and request.method=='POST':
            payload=request.post_data_json
            assert payload['description']=='新建个人合成令牌' and payload['is_active'] is True,'Wrong synthetic create payload'
            self.create_writes.append(payload)
            if self.fail_create:self.reply(route,'create',{'success':False,'error':'synthetic_create_save_failed'},503)
            else:
                token={**self.token_template,**payload,'id':7003,'token':'pf-r04-7003-synthetic-only','token_recoverable':True,'expires_at':0}
                self.tokens.append(token)
                self.reply(route,'create',{'success':True,'data':token})
                if self.fail_metadata_after_create:self.fail_tokens=True
        elif path=='/v1/responses' and request.method=='POST':
            body=request.post_data_json
            assert body['model']=='r04-7001-codex' and body['max_output_tokens']==256 and body['stream'] is False,'Wrong synthetic probe selection'
            assert request.headers.get('authorization')=='Bearer pf-r04-7001-synthetic-only','Wrong probe token'
            self.probe_calls.append({'path':path,'model':body['model']})
            payload={'status':'completed','output':[{'type':'message','role':'assistant','content':[{'type':'output_text','text':'synthetic OK'}]}]}
            if self.hold_probe:self.probe_pending.append(route)
            else:route.fulfill(status=200,content_type='application/json',headers={'X-PivotFlow-Request-Id':'pf_req_r04_synthetic'},body=json.dumps(payload))
        elif path in ('/admin/site-inventory','/admin/channels','/admin/site-models') and path=={'inventory':'/admin/site-inventory','channels':'/admin/channels','facts':'/admin/site-models'}[self.config_source] and (self.hold_config or self.fail_config):
            self.calls.append({'path':path,'method':'GET','query':parse_qs(parsed.query)})
            if self.fail_config:self.reply(route,'configuration',{'success':False,'error':'synthetic_config_unavailable'},503)
            else:
                if self.config_source=='inventory':payload={'success':True,'data':{'sites':self.sites,'accounts':self.accounts,'latest_checkins':{}}}
                elif self.config_source=='channels':payload={'success':True,'data':self.channels,'total':len(self.channels)}
                else:payload={'success':True,'data':[],'total':0}
                self.reply(route,'configuration',payload,hold=True)
        elif path=='/admin/auth-tokens':
            self.calls.append({'path':path,'method':request.method,'query':parse_qs(parsed.query)})
            payload={'success':False,'error':'synthetic_r04_tokens_unavailable'} if self.fail_tokens else {'success':True,'data':{'tokens':None if self.malformed_tokens else self.tokens,'is_today':True}}
            self.reply(route,'tokens',payload,503 if self.fail_tokens else 200,self.hold_tokens)
        elif path=='/admin/site-models' and self.hold_facts:
            self.calls.append({'path':path,'method':'GET','query':parse_qs(parsed.query)})
            self.reply(route,'facts',{'success':True,'data':[],'total':0},hold=True)
        elif re.fullmatch(r'/admin/auth-tokens/700[123]/reveal',path):
            requested=int(path.split('/')[3]);token_id=7002 if self.wrong_reveal else requested
            self.secret_reads.append(requested)
            self.reply(route,'reveal',{'success':True,'data':{'id':token_id,'token':f'pf-r04-{token_id}-synthetic-only','token_hint':'r04-masked'}},hold=self.hold_reveal)
        elif path in ('/v1/models','/v1beta/models'):
            protocol='gemini' if path.startswith('/v1beta') else parse_qs(parsed.query).get('protocol',[''])[0]
            auth=request.headers.get('authorization','').replace('Bearer ','') or request.headers.get('x-goog-api-key','')
            token_id=next((i for i in (7001,7002,7003) if auth==f'pf-r04-{i}-synthetic-only'),0)
            assert token_id and protocol in ('codex','openai','anthropic','gemini'),'Wrong credential/protocol scope'
            self.model_reads.append({'token_id':token_id,'protocol':protocol})
            model=f'r04-{token_id}-{protocol}'+self.model_revision
            payload={'models':[{'name':'models/'+model},{'name':'models/'+model+'-second'}]} if protocol=='gemini' else {'object':'list','data':[{'id':model,'object':'model'},{'id':model+'-second','object':'model'}]}
            if self.model_empty:payload={'models':[]} if protocol=='gemini' else {'object':'list','data':[]}
            if self.fail_model:payload={'error':{'code':'synthetic_model_unavailable'}}
            self.reply(route,'models',payload,503 if self.fail_model else 200,self.hold_model_protocol==protocol)
        else:super().route(route)

    def release_pending(self, kind=None, fail=False):
        selected=[item for item in self.pending if kind is None or item[0]==kind]
        self.pending=[item for item in self.pending if item not in selected]
        for _,route,response,status in selected:
            route.fulfill(status=503 if fail else status,content_type='application/json',body='{"success":false,"error":"synthetic_late_failure"}' if fail else response)

    def release(self):
        self.hold_facts=False;self.hold_tokens=False;self.hold_reveal=False;self.hold_model_protocol=''
        while self.pending:self.release_pending()
        self.release_probe()

    def release_probe(self):
        pending=self.probe_pending;self.probe_pending=[]
        for route in pending:
            route.fulfill(status=200,content_type='application/json',body='{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"late synthetic OK"}]}]}')


def normal(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled()
    assert not data.secret_reads and not data.model_reads,'Opening page must not reveal a token or fetch permission models'
    button.click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-codex')
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_enabled()
    expect(page.get_by_label('配置预览',exact=True)).to_be_visible()
    assert data.secret_reads==[7001] and data.model_reads==[{'token_id':7001,'protocol':'codex'}]


def hung_facts(page,data):
    page.locator('.connect-guide > summary').click()
    wait_pending(page,data,'facts')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    assert data.pending,'The configuration read must actually be held'
    normal(page,data)


def token_failure(page,data):
    expect(page.get_by_role('alert')).to_be_visible()
    selector=page.get_by_role('combobox',name='下游访问令牌',exact=True)
    expect(selector).to_contain_text('不可用')
    assert '尚未创建' not in selector.inner_text(),'Unavailable token metadata must not mean no tokens exist'
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_disabled()


def lazy(page,data):
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    assert not [c for c in data.calls if c['path'] in ('/admin/site-inventory','/admin/channels','/admin/site-models')], 'Collapsed configuration guide performed unrelated catalogue reads'
    page.locator('.connect-guide > summary').click()
    expect(page.locator('.connect-guide ol')).to_be_visible()
    page.wait_for_function("document.querySelector('.connect-guide ol')?.textContent.includes('渠道配置')")


def metadata_only(page,data):
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    calls=[c for c in data.calls if c['path']=='/admin/auth-tokens']
    assert calls and all('range' not in c['query'] for c in calls), 'Token metadata selection requested daily statistics scans'


def wait_pending(page,data,kind):
    end=time.monotonic()+5
    while time.monotonic()<end and not any(item[0]==kind for item in data.pending):
        page.evaluate('() => new Promise(resolve => requestAnimationFrame(resolve))')
    assert any(item[0]==kind for item in data.pending),f'No held {kind} read'


def token_timeout(page,data):
    expect(page.get_by_role('alert')).to_contain_text('12 秒')
    expect(page.get_by_role('combobox',name='下游访问令牌',exact=True)).to_contain_text('不可用')
    data.hold_tokens=False;data.tokens=data.tokens[1:]
    page.get_by_role('button',name='重试令牌列表',exact=True).click()
    expect(page.get_by_role('combobox',name='下游访问令牌',exact=True)).to_have_value('7002')
    data.release_pending('tokens',fail=True)
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    expect(page.get_by_role('alert')).to_have_count(0)


def reveal_timeout(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click();wait_pending(page,data,'reveal')
    expect(page.get_by_role('alert')).to_contain_text('12 秒')
    expect(button).to_be_enabled()
    data.hold_reveal=False;button.click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-codex')
    data.release_pending('reveal',fail=True)
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_enabled()
    expect(page.get_by_role('alert')).to_have_count(0)


def reveal_change(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click();wait_pending(page,data,'reveal')
    page.evaluate("location.hash='/connect?token=7002'")
    expect(page.get_by_role('combobox',name='下游访问令牌',exact=True)).to_have_value('7002')
    expect(button).to_be_enabled();data.hold_reveal=False;button.click()
    expect(page.locator('#connect-model')).to_have_value('r04-7002-codex')
    data.release_pending('reveal')
    expect(page.locator('#connect-model')).to_have_value('r04-7002-codex')
    assert data.model_reads==[{'token_id':7002,'protocol':'codex'}]


def wrong_reveal(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click()
    expect(page.get_by_role('alert')).to_contain_text('完整令牌读取失败')
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
    assert not data.model_reads,'Wrong-ID secret must not fetch models'


def protocol_late(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click();wait_pending(page,data,'models')
    page.get_by_role('button',name=re.compile('Claude Code')).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-anthropic')
    data.release_pending('models')
    expect(page.locator('#connect-model')).to_have_value('r04-7001-anthropic')
    assert data.model_reads==[{'token_id':7001,'protocol':'codex'},{'token_id':7001,'protocol':'anthropic'}]


def metadata_refresh(page,data):
    normal(page,data)
    data.fail_tokens=True
    page.get_by_role('button',name='刷新接入状态',exact=True).click()
    expect(page.get_by_role('alert')).to_contain_text('synthetic_r04_tokens_unavailable')
    expect(page.locator('#connect-model')).to_contain_text('令牌状态未确认')
    expect(page.get_by_role('button',name='刷新可用模型',exact=True)).to_be_disabled()
    expect(page.locator('.connect-warning').filter(has_text='没有可见模型')).to_have_count(0)
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
    expect(page.get_by_label('配置预览',exact=True)).to_have_count(0)
    data.fail_tokens=False;data.model_revision='-new-permission'
    page.get_by_role('button',name='重试令牌列表',exact=True).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-codex-new-permission')
    assert len(data.model_reads)==2,'Fresh token status must re-read permission models'


def model_failure(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click()
    expect(page.locator('#connect-model')).to_contain_text('不可用')
    expect(page.get_by_role('alert')).to_be_visible()
    assert '此协议暂无可用模型' not in page.locator('#connect-model').inner_text()
    data.fail_model=False
    page.get_by_role('button',name='刷新可用模型',exact=True).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-codex')


def configuration_retry(page,data):
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    page.locator('.connect-guide > summary').click()
    expect(page.get_by_role('button',name='重试站点模型条件',exact=True)).to_be_enabled()
    before={path:len([call for call in data.calls if call['path']==path]) for path in ('/admin/site-inventory','/admin/channels','/admin/site-models')}
    data.hold_facts=False
    page.get_by_role('button',name='重试站点模型条件',exact=True).click()
    expect(page.get_by_role('button',name='重试站点模型条件',exact=True)).to_have_count(0)
    data.release_pending('facts',fail=True)
    expect(page.get_by_role('alert')).to_have_count(0)
    for path in ('/admin/site-inventory','/admin/channels'):
        assert len([call for call in data.calls if call['path']==path])==before[path],f'Local retry re-read {path}'


def collapse_late(page,data):
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    summary=page.locator('.connect-guide > summary');summary.click();wait_pending(page,data,'facts');summary.click()
    data.release_pending('facts',fail=True);data.hold_facts=False
    expect(page.get_by_role('alert')).to_have_count(0)
    summary.click()
    expect(page.locator('.connect-guide ol')).to_be_visible()
    expect(page.get_by_role('alert')).to_have_count(0)


def preferences_reload(page,data):
    selector=page.get_by_role('combobox',name='下游访问令牌',exact=True)
    expect(selector).to_be_enabled();selector.select_option('7002')
    page.get_by_role('button',name=re.compile('Claude Code')).click()
    page.get_by_role('combobox',name='终端环境',exact=True).select_option('bash')
    page.get_by_role('textbox',name='客户端访问地址',exact=True).fill('https://personal.example.invalid/gateway')
    page.get_by_role('button',name='读取现有令牌',exact=True).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7002-anthropic')
    page.locator('#connect-model').select_option('r04-7002-anthropic-second')
    storage=page.evaluate('JSON.stringify({session:{...sessionStorage},local:{...localStorage}})')
    assert all(f'pf-r04-{token_id}-synthetic-only' not in storage for token_id in (7001,7002)),'Downstream secret persisted'
    before=(len(data.secret_reads),len(data.model_reads))
    page.reload(wait_until='domcontentloaded')
    expect(selector).to_have_value('7002')
    expect(page.get_by_role('button',name=re.compile('Claude Code'))).to_have_attribute('aria-pressed','true')
    expect(page.get_by_role('combobox',name='终端环境',exact=True)).to_have_value('bash')
    expect(page.get_by_role('textbox',name='客户端访问地址',exact=True)).to_have_value('https://personal.example.invalid/gateway')
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
    assert before==(len(data.secret_reads),len(data.model_reads)),'Restoration automatically read secret/models'
    page.get_by_role('button',name='读取现有令牌',exact=True).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7002-anthropic-second')


def config_failure_recovery(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled()
    # App starts an independent inventory/checkin prefetch after 600ms.
    # Observe that request before measuring the guide-local retry so it
    # cannot enter this assertion window and impersonate a duplicate read.
    deadline=time.monotonic()+6
    while not any(call['path']=='/admin/checkin-attempts' for call in data.calls) and time.monotonic()<deadline:
        page.evaluate('() => new Promise(resolve => requestAnimationFrame(resolve))')
    assert any(call['path']=='/admin/checkin-attempts' for call in data.calls),'App shell prefetch was not observed'
    page.locator('.connect-guide > summary').click()
    retry_name={'inventory':'重试站点与账号条件','channels':'重试渠道条件','facts':'重试站点模型条件'}[data.config_source]
    retry=page.get_by_role('button',name=retry_name,exact=True)
    expect(retry).to_be_enabled()
    before={path:len([call for call in data.calls if call['path']==path]) for path in ('/admin/site-inventory','/admin/channels','/admin/site-models')}
    data.fail_config=False;data.hold_config=False
    retry.click();expect(retry).to_have_count(0)
    data.release_pending('configuration',fail=True)
    expect(page.locator('.connect-guide').get_by_role('alert')).to_have_count(0)
    expect(button).to_be_enabled()
    own={'inventory':'/admin/site-inventory','channels':'/admin/channels','facts':'/admin/site-models'}[data.config_source]
    assert all(len([c for c in data.calls if c['path']==path])==count for path,count in before.items() if path!=own),'Local source retry fetched unrelated scopes'


def token_empty(page,data):
    selector=page.get_by_role('combobox',name='下游访问令牌',exact=True)
    expect(selector).to_be_enabled();expect(selector).to_contain_text('尚未创建')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_disabled()
    expect(page.get_by_role('button',name='创建令牌',exact=True)).to_be_enabled()
    expect(page.get_by_role('alert')).to_have_count(0)


def unavailable_token(page,data):
    selector=page.get_by_role('combobox',name='下游访问令牌',exact=True)
    expect(selector).to_be_enabled();selector.select_option('7001')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_disabled()
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
    expect(page.locator('.connect-warning').first).to_be_visible()
    assert not data.secret_reads and not data.model_reads


def model_empty(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click()
    expect(page.locator('#connect-model')).to_contain_text('此协议暂无可用模型')
    expect(page.locator('.connect-warning')).to_contain_text('没有可见模型')
    expect(page.get_by_role('alert')).to_have_count(0)


def model_timeout(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click();wait_pending(page,data,'models')
    expect(page.locator('#connect-model')).to_contain_text('不可用')
    expect(page.get_by_role('button',name='刷新可用模型',exact=True)).to_be_enabled()
    data.hold_model_protocol=''
    page.get_by_role('button',name='刷新可用模型',exact=True).click()
    expect(page.locator('#connect-model')).to_have_value('r04-7001-codex')
    data.release_pending('models',fail=True)
    expect(page.get_by_role('alert')).to_have_count(0)
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_enabled()


def model_unmount(page,data):
    button=page.get_by_role('button',name='读取现有令牌',exact=True)
    expect(button).to_be_enabled();button.click();wait_pending(page,data,'models')
    page.get_by_role('link',name='站点管理',exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    data.release_pending('models');data.hold_model_protocol=''
    page.go_back(wait_until='domcontentloaded')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
    assert len(data.secret_reads)==1 and len(data.model_reads)==1,'Unmount/remount recovered a secret automatically'


def storage_denied(page,data):
    selector=page.get_by_role('combobox',name='下游访问令牌',exact=True)
    expect(selector).to_be_enabled();selector.select_option('7002')
    page.get_by_role('link',name='站点管理',exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(selector).to_have_value('7002')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    assert not data.secret_reads


def missing_preference(page,data):
    expect(page.get_by_role('button',name='刷新接入状态',exact=True)).to_be_enabled()
    expect(page.get_by_role('combobox',name='下游访问令牌',exact=True)).to_have_value('0')
    expect(page.get_by_role('alert')).to_contain_text('不存在或已被删除')
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_disabled()
    assert not data.secret_reads


def keyboard_guide(page,data):
    expect(page.get_by_role('button',name='读取现有令牌',exact=True)).to_be_enabled()
    summary=page.locator('.connect-guide > summary');summary.focus();page.keyboard.press('Enter')
    expect(page.locator('.connect-guide ol')).to_be_visible()
    page.keyboard.press('Space')
    expect(page.locator('.connect-guide ol')).to_have_count(0)


def clipboard_failure(page,data):
    normal(page,data)
    page.evaluate("Object.defineProperty(navigator,'clipboard',{value:{writeText:async()=>{throw new Error('synthetic clipboard denied')}}})")
    page.get_by_role('button',name='复制内容',exact=True).click()
    expect(page.locator('.connect-copy-notice')).to_contain_text('复制失败')
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_enabled()


def export_artifact(page,data):
    normal(page,data)
    with page.expect_download() as event:page.get_by_role('button',name='下载文件',exact=True).click()
    download=event.value
    assert download.suggested_filename,'Missing generated configuration file name'
    text=Path(download.path()).read_text(encoding='utf-8')
    assert 'r04-7001-codex' in text,'Export lost selected model'
    expect(page.locator('.connect-copy-notice')).to_contain_text('已下载')


def explicit_probe(page,data):
    normal(page,data)
    button=page.get_by_role('button',name='发送验证请求',exact=True)
    button.click()
    if data.hold_probe:
        end=time.monotonic()+5
        while time.monotonic()<end and not data.probe_pending:page.evaluate('() => new Promise(resolve => requestAnimationFrame(resolve))')
        assert data.probe_pending,'Expected in-flight synthetic probe'
        page.get_by_role('button',name='停止等待',exact=True).click()
        expect(page.locator('.connect-result')).to_contain_text('结果尚未确认')
        data.release_probe()
        expect(page.locator('.connect-result')).to_contain_text('结果尚未确认')
        expect(page.locator('.connect-result')).not_to_contain_text('late synthetic OK')
    else:expect(page.locator('.connect-result')).to_contain_text('当前网关已返回有效响应')
    assert len(data.probe_calls)==1,'A single explicit probe was repeated'


def create_token(page,data):
    expect(page.get_by_role('button',name='创建令牌',exact=True)).to_be_enabled()
    page.get_by_role('button',name='创建令牌',exact=True).click()
    dialog=page.get_by_role('dialog',name='创建令牌',exact=True)
    dialog.get_by_role('textbox',name='名称',exact=True).fill('新建个人合成令牌')
    dialog.get_by_role('button',name='保存',exact=True).click()
    if data.fail_create:
        expect(dialog.locator('.modal-error')).to_contain_text('synthetic_create_save_failed')
        assert len(data.create_writes)==1 and len(data.tokens)==2,'Failed save changed visible records'
        expect(page.locator('#connect-model')).to_be_disabled()
        data.fail_create=False
        dialog.get_by_role('button',name='保存',exact=True).click()
    expect(dialog).to_have_count(0)
    if data.fail_metadata_after_create:
        expect(page.get_by_role('alert')).to_contain_text('synthetic_r04_tokens_unavailable')
        expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_disabled()
        assert not data.model_reads,'Created token bypassed failed metadata confirmation'
        data.fail_tokens=False
        page.get_by_role('button',name='重试令牌列表',exact=True).click()
    expect(page.get_by_role('combobox',name='下游访问令牌',exact=True)).to_have_value('7003')
    expect(page.locator('#connect-model')).to_have_value('r04-7003-codex')
    expect(page.get_by_role('button',name='发送验证请求',exact=True)).to_be_enabled()
    assert not data.secret_reads,'Creation result should not be revealed a second time automatically'
    storage=page.evaluate('JSON.stringify({session:{...sessionStorage},local:{...localStorage}})')
    assert 'pf-r04-7003-synthetic-only' not in storage,'Created secret persisted'
    assert len(data.create_writes)==(2 if data.case=='create-write-failure' else 1)


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root',type=Path,default=Path(__file__).resolve().parents[1])
    parser.add_argument('--output',type=Path,required=True)
    parser.add_argument('--case',action='append')
    args=parser.parse_args();root=args.root.resolve()
    specs=[('normal',normal,1440),('token-ready-with-hung-facts',hung_facts,1440),
           ('token-failure-not-empty',token_failure,1440),('configuration-lazy',lazy,1440),
           ('token-metadata-only',metadata_only,1440),('token-timeout-retry-late',token_timeout,1440),
           ('token-malformed',token_failure,1440),('reveal-timeout-retry-late',reveal_timeout,1440),
           ('reveal-token-change-late',reveal_change,1440),('reveal-wrong-id',wrong_reveal,1440),
           ('model-protocol-late',protocol_late,1440),('metadata-refresh-permission',metadata_refresh,1440),
           ('model-failure-not-empty',model_failure,1440),('configuration-timeout-retry',configuration_retry,1440),
           ('configuration-collapse-late',collapse_late,1440),('preferences-reload',preferences_reload,1440),
           ('config-inventory-failure-retry',config_failure_recovery,1440),('config-channels-failure-retry',config_failure_recovery,1440),
           ('config-facts-failure-retry',config_failure_recovery,1440),('config-inventory-timeout-retry',config_failure_recovery,1440),
           ('config-channels-timeout-retry',config_failure_recovery,1440),('config-facts-timeout-retry',config_failure_recovery,1440),
           ('token-empty',token_empty,1440),('token-inactive',unavailable_token,1440),('token-budget-used',unavailable_token,1440),
           ('token-expired',unavailable_token,1440),('model-empty',model_empty,1440),('model-timeout-retry-late',model_timeout,1440),
           ('model-unmount-late',model_unmount,1440),('preferences-storage-denied',storage_denied,1440),
           ('preferences-missing',missing_preference,1440),('preferences-corrupted',normal,1440),('guide-keyboard',keyboard_guide,1440),
           ('clipboard-failure',clipboard_failure,1440),('export-config',export_artifact,1440),('probe-explicit-once',explicit_probe,1440),
           ('probe-cancel-late',explicit_probe,1440),('normal-390',normal,390),('normal-1024',normal,1024),('normal-1280',normal,1280),
           ('normal-dark',normal,1440),('normal-long-390',normal,390),('create-success',create_token,1440),('create-write-failure',create_token,1440),('create-metadata-retry',create_token,1440)]
    if args.case:
        if set(args.case)-{s[0] for s in specs}:parser.error('unknown case')
        specs=[s for s in specs if s[0] in args.case]
    args.output.mkdir(parents=True,exist_ok=False)
    server=ThreadingHTTPServer(('127.0.0.1',0),partial(StaticHandler,root=root));server.daemon_threads=True
    thread=Thread(target=server.serve_forever,daemon=True);thread.start()
    result={'pass':False,'checks':[],'unexpected_events':[],'server_closed':False,
            'environment':{'source_commit':command_output(root,['git','-c','safe.directory='+str(root),'rev-parse','HEAD']),
                           'assets':asset_identity(root),'database':'none; synthetic intercepted APIs',
                           'timeout_test_clock_ms':{'timeout_cases':800,'other_cases':12000},'network_simulated_latency_ms':200,'gateway_deadline_test_clock_ms':{'model_timeout_case':800,'other_cases':60000},
                           'product_sources':{name:hashlib.sha256((root/name).read_bytes()).hexdigest() for name in ('console/src/api.ts','console/src/pages/ConnectPage.tsx','console/src/pages/ConnectConfigurationGuide.tsx','console/src/pages/connectConfigurationReads.ts','console/src/pages/connectPresentation.ts','console/src/pages/connectPreferences.ts')},
                           'test_source_sha256':hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}}
    try:
        with sync_playwright() as pw:
            browser=pw.chromium.launch(headless=True,args=['--no-proxy-server','--disable-background-networking'])
            try:
                origin=f'127.0.0.1:{server.server_port}'
                for name,callback,width in specs:
                    context=browser.new_context(viewport={'width':width,'height':844 if width==390 else 900},color_scheme='dark' if name.endswith('dark') else 'light',reduced_motion='reduce',has_touch=width==390,service_workers='block')
                    context.set_default_timeout(6000);context.set_default_navigation_timeout(30000)
                    context.add_init_script("localStorage.setItem('pivotflow_token','r04-synthetic-admin');localStorage.setItem('pivotflow_web_role','admin');")
                    if 'timeout' in name:
                        context.add_init_script("const timer=window.setTimeout;window.setTimeout=(fn,ms,...args)=>timer(fn,ms===12000?800:ms,...args)")
                    if name=='model-timeout-retry-late':
                        context.add_init_script("const nativeTimeout=AbortSignal.timeout.bind(AbortSignal);AbortSignal.timeout=(ms)=>nativeTimeout(ms===60000?800:ms)")
                    context.add_init_script("const nativeFetch=window.fetch.bind(window);window.fetch=async(...args)=>{const url=String(args[0]);if(url.startsWith('/admin/')||url.startsWith('/v1/')||url.startsWith('/v1beta/'))await new Promise(resolve=>setTimeout(resolve,200));return nativeFetch(...args)}")
                    context.add_init_script(f"localStorage.setItem('pivotflow_theme',{json.dumps('dark' if name.endswith('dark') else 'light')})")
                    if name=='preferences-storage-denied':
                        context.add_init_script("const get=Storage.prototype.getItem,set=Storage.prototype.setItem;Storage.prototype.getItem=function(key){if(key==='pivotflow.connect-preferences.v1')throw new DOMException('denied','SecurityError');return get.call(this,key)};Storage.prototype.setItem=function(key,value){if(key==='pivotflow.connect-preferences.v1')throw new DOMException('full','QuotaExceededError');return set.call(this,key,value)}")
                    if name=='preferences-missing':context.add_init_script("sessionStorage.setItem('pivotflow.connect-preferences.v1',JSON.stringify({tokenId:7999,client:'codex',shell:'powershell',model:'missing-model'}))")
                    if name=='preferences-corrupted':context.add_init_script("sessionStorage.setItem('pivotflow.connect-preferences.v1','{broken')")
                    if hasattr(context,'route_web_socket'):
                        def block(socket):result['unexpected_events'].append({'case':name,'websocket':socket.url});socket.close(code=1000)
                        context.route_web_socket('**/*',block)
                    data=ConnectData(name);page=context.new_page()
                    page.on('pageerror',lambda e:result['unexpected_events'].append({'case':name,'pageerror':str(e)}))
                    def intercept(route):
                        request=route.request;parsed=urlsplit(request.url);path=parsed.path
                        allowed_probe=name in ('probe-explicit-once','probe-cancel-late') and request.method=='POST' and path=='/v1/responses'
                        allowed_create=name in ('create-success','create-write-failure','create-metadata-retry') and request.method=='POST' and path=='/admin/auth-tokens'
                        if parsed.netloc!=origin or (request.method!='GET' and not allowed_probe and not allowed_create) or (path.startswith(('/v1/','/v1beta/')) and path not in ('/v1/models','/v1beta/models') and not allowed_probe):
                            result['unexpected_events'].append({'case':name,'blocked':path,'method':request.method});route.abort('blockedbyclient')
                        elif path.startswith(('/admin/','/dashboard/')) or path in ('/v1/models','/v1beta/models') or allowed_probe:data.route(route)
                        else:route.continue_()
                    context.route('**/*',intercept)
                    check={'case':name,'pass':False};started=time.perf_counter()
                    try:
                        page.goto(f'http://{origin}/web/console/#/connect',wait_until='domcontentloaded')
                        expect(page.get_by_role('heading',name='接入配置',exact=True)).to_be_visible()
                        callback(page,data)
                        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth+1'),'Horizontal page overflow'
                        check['pass']=True
                    except Exception as error:
                        check['error']=f'{type(error).__name__}: {error}'[:2400]
                        check['diagnostic']={'calls':data.calls,'model_reads':data.model_reads,'secret_read_ids':data.secret_reads,'created_count':len(data.create_writes),'token_ids':[token['id'] for token in data.tokens]}
                        try:check['diagnostic']['ui']=page.evaluate("({token:document.querySelector('[aria-label=\"下游访问令牌\"]')?.value,disabled:document.querySelector('[aria-label=\"下游访问令牌\"]')?.disabled,model:document.querySelector('#connect-model')?.value,errors:[...document.querySelectorAll('[role=alert]')].map(element=>element.textContent)})")
                        except Exception:pass
                    finally:
                        data.release()
                        try:
                            page.screenshot(path=str(args.output/(name+'.jpg')),type='jpeg',quality=82,full_page=False);check['evidence']=name+'.jpg'
                        except Exception as error:check.update(pass_=False,screenshot_error=str(error));check['pass']=False
                        check['seconds']=round(time.perf_counter()-started,3)
                        result['checks'].append(check)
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
