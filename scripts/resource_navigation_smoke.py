"""R03 resource navigation against built UI and isolated synthetic APIs."""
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
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from channel_read_scope_smoke import ScopeData
from ui_refinement_smoke import Runner, StaticHandler
from personal_baseline_smoke import asset_identity, baseline_source_identity, command_output


class NavigationData(ScopeData):
    def __init__(self, case):
        super().__init__(case)
        self.hold_inventory = 'read-timeout' in case or 'slow-target' in case
        self.fail_inventory = 'read-failure' in case
        self.inventory_pending = []
        self.editor_reads = []
        self.hold_editor = 'editor-timeout' in case or 'editor-late' in case
        self.editor_mismatch = 'editor-mismatch' in case
        self.editor_pending = []
        if 'editor-missing' in case: self.channels = [c for c in self.channels if c['id'] != 3000]
        if 'editor-list-slow' in case: self.hold = True

    def route(self, route):
        path = urlsplit(route.request.url).path
        if route.request.method != 'GET':
            raise AssertionError('Navigation must not write: '+path)
        if path == '/admin/site-inventory':
            self.calls.append({'path': path, 'query': {}})
            if self.hold_inventory:
                self.inventory_pending.append((route, copy.deepcopy(self.sites), copy.deepcopy(self.accounts)))
            else:
                self.inventory_response(route, self.sites, self.accounts)
            return
        if re.fullmatch(r'/admin/channels/\d+/editor', path):
            self.editor_reads.append(path)
            if self.hold_editor:
                self.editor_pending.append(route)
                return
            self.editor_response(route)
            return
        super().route(route)

    def editor_response(self, route):
        path = urlsplit(route.request.url).path
        channel = next((c for c in self.channels if c['id'] == int(path.split('/')[3])), None)
        if self.editor_mismatch and channel:
            channel = copy.deepcopy(channel); channel['id'] = 3999
        if channel is None:
            route.fulfill(status=404, content_type='application/json', body='{"success":false,"error":"channel_not_found"}')
        else:
            self.fulfill(route, {'channel': channel, 'keys': [], 'model_stats': {'available': True, 'items': []},
                'url_stats': {'available': True, 'items': []}, 'features': {'scheduled_check_enabled': False}})
        return

    def inventory_response(self, route, sites, accounts, fail=None):
        failed = self.fail_inventory if fail is None else fail
        if failed:
            route.fulfill(status=503, content_type='application/json', body='{"success":false,"error":"synthetic_navigation_inventory_failed"}')
        else:
            self.fulfill(route, {'sites': sites, 'accounts': accounts, 'latest_checkins': {}})

    def release_inventory(self, index=0, fail=None):
        route, sites, accounts = self.inventory_pending.pop(index)
        self.inventory_response(route, sites, accounts, fail)


def frames(page):
    page.evaluate('() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))')


def no_false_missing(page):
    messages = page.locator('.operation-notice--error').all_text_contents()
    assert not any(re.search('未找到(站点|账号)', message) for message in messages), messages


def offpage(page, data):
    row = page.locator('[data-site-id="1000"]')
    expect(row).to_be_visible()
    frames(page)
    no_false_missing(page)
    expect(row).to_be_focused()
    expect(page.get_by_role('navigation', name='站点分页')).to_contain_text('3')


def hidden(page, data):
    expect(page.locator('.site-row')).to_have_count(1)
    no_false_missing(page)
    expect(page.locator('.resource-navigation-status')).to_contain_text('被当前筛选隐藏')
    page.screenshot(path=str(data.output / f'{data.case}-hidden-before-clear.jpg'),type='jpeg',quality=82,full_page=False)
    page.get_by_role('button', name='清除筛选并定位', exact=True).click()
    expect(page.locator('[data-site-id="1000"]')).to_be_focused()
    no_false_missing(page)


def reduced(page, data):
    if 'app-motion' in data.case:
        page.emulate_media(reduced_motion='no-preference')
        page.evaluate("document.documentElement.dataset.motion='reduced'; location.hash='/sites?focus_site_id=1118'")
        row = page.locator('[data-site-id="1118"]')
    else:
        row = page.locator('[data-site-id="1119"]')
    expect(row).to_be_visible()
    page.wait_for_function("window.__navigationScrolls.some(call => call.id === '1118')" if 'app-motion' in data.case else 'window.__navigationScrolls.length > 0')
    calls = page.evaluate('window.__navigationScrolls')
    if 'app-motion' in data.case: calls = [call for call in calls if call['id']=='1118']
    assert calls and all(call['behavior'] != 'smooth' for call in calls), calls
    expect(row).to_be_focused()


def return_sites(page, data):
    expect(page.locator('.site-row')).to_have_count(50)
    page.get_by_role('combobox', name='站点排序', exact=True).select_option('name')
    page.get_by_role('button', name='下一页', exact=True).click()
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id', '1050')
    page.evaluate('window.scrollTo(0, 430)')
    frames(page)
    before = page.evaluate('scrollY')
    page.get_by_role('link', name='账号管理', exact=True).first.click()
    expect(page.get_by_role('heading', name='账号管理', exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id', '1050')
    expect(page.get_by_role('combobox', name='站点排序', exact=True)).to_have_value('name')
    frames(page)
    assert abs(page.evaluate('scrollY')-before) <= 3, (before, page.evaluate('scrollY'))


def account_offpage(page, data):
    row = page.locator('[data-account-id="2000"]')
    expect(row).to_be_focused()
    no_false_missing(page)
    page.keyboard.press('Tab')
    expect(row.get_by_role('checkbox')).to_be_focused()
    if 'credential' in data.case:
        expect(page.get_by_role('dialog')).to_contain_text('更新凭证')


def account_hidden(page, data):
    expect(page.locator('.resource-navigation-status')).to_contain_text('被当前筛选隐藏')
    expect(page.get_by_role('dialog')).to_have_count(0)
    page.get_by_role('button', name='清除筛选并定位', exact=True).click()
    expect(page.locator('[data-account-id="2000"]')).to_be_focused()


def missing(page, data):
    expect(page.locator('.resource-navigation-status')).to_contain_text('不存在或已删除')
    expect(page.locator('.row-focus-highlight')).to_have_count(0)
    expect(page.get_by_role('dialog')).to_have_count(0)


def invalid(page, data):
    expect(page.locator('.resource-navigation-status')).to_contain_text('参数无效')
    expect(page.locator('.row-focus-highlight')).to_have_count(0)
    expect(page.get_by_role('dialog')).to_have_count(0)


def wait_inventory(page, data):
    deadline = time.monotonic()+4
    while not data.inventory_pending and time.monotonic()<deadline: page.wait_for_timeout(10)
    assert data.inventory_pending, 'Expected controlled inventory read'


def read_failure(page, data):
    expect(page.locator('.resource-navigation-status')).to_contain_text('暂时无法确认')
    no_false_missing(page)
    data.fail_inventory = False; data.hold_inventory = False
    page.get_by_role('button', name='重新读取定位', exact=True).click()
    expect(page.locator('[data-site-id="1000"], [data-account-id="2000"]')).to_be_focused()
    expect(page.locator('.resource-navigation-status')).to_have_count(0)
    while data.inventory_pending: data.release_inventory(fail=True)
    frames(page)
    expect(page.locator('[data-site-id="1000"], [data-account-id="2000"]')).to_be_focused()


def slow_target(page, data):
    wait_inventory(page,data)
    expect(page.locator('.resource-navigation-status')).to_contain_text('正在读取')
    no_false_missing(page)
    page.evaluate("location.hash='/sites?focus_site_id=1001'")
    data.hold_inventory = False
    while data.inventory_pending: data.release_inventory()
    expect(page.locator('[data-site-id="1001"]')).to_be_focused()
    expect(page.locator('[data-site-id="1000"]')).not_to_have_class(re.compile('row-focus-highlight'))
    no_false_missing(page)


def manual_page(page, data):
    expect(page.locator('[data-site-id="1000"]')).to_be_focused()
    page.get_by_role('button', name='上一页', exact=True).click()
    expect(page.locator('.site-row')).to_have_count(50)
    expect(page.locator('[data-site-id="1000"]')).to_have_count(0)
    frames(page)
    expect(page.locator('.site-row')).to_have_count(50)


def return_accounts(page, data):
    expect(page.locator('[data-account-id]').first).to_have_attribute('data-account-id','2119')
    page.get_by_role('combobox', name='账号排序', exact=True).select_option('name')
    page.get_by_role('combobox', name='账号状态', exact=True).select_option('healthy')
    page.get_by_role('button', name='下一页', exact=True).click()
    expect(page.locator('[data-account-id]').first).to_have_attribute('data-account-id','2050')
    data.nav_states=[('before-leave',page.evaluate("({state:history.state,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})"))]
    page.evaluate('scrollTo(0,360)'); frames(page)
    page.get_by_role('link', name='站点管理', exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    try: expect(page.locator('[data-account-id]').first).to_have_attribute('data-account-id','2050')
    except Exception as error: raise AssertionError(('after-back',data.nav_states,page.evaluate("({state:history.state,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})"))) from error
    expect(page.get_by_role('combobox', name='账号状态', exact=True)).to_have_value('healthy')
    if 'reload' in data.case:
        data.nav_states.append(('before-reload',page.evaluate("({state:history.state,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})")))
        page.reload(wait_until='domcontentloaded')
        try: expect(page.locator('[data-account-id]').first).to_have_attribute('data-account-id','2050')
        except Exception as error: raise AssertionError(('after-reload',data.nav_states,page.evaluate("({state:history.state,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})"))) from error
        expect(page.get_by_role('combobox', name='账号排序', exact=True)).to_have_value('name')
    frames(page)
    assert abs(page.evaluate('scrollY')-360)<=3, page.evaluate('scrollY')


def channel_return(page, data):
    expect(page.locator('.channel-row')).to_have_count(50)
    page.get_by_role('combobox',name='渠道状态',exact=True).select_option('enabled')
    page.get_by_role('combobox',name='渠道排序',exact=True).select_option('name')
    page.get_by_role('button',name='下一页',exact=True).click()
    expect(page.locator('.channel-row').first.locator('.channel-name small')).to_have_text('#3062')
    page.evaluate('scrollTo(0,320)');frames(page)
    page.get_by_role('link',name='站点管理',exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(page.get_by_role('combobox',name='渠道状态',exact=True)).to_have_value('enabled')
    expect(page.get_by_role('combobox',name='渠道排序',exact=True)).to_have_value('name')
    expect(page.locator('.channel-row').first.locator('.channel-name small')).to_have_text('#3062')
    frames(page)
    assert abs(page.evaluate('scrollY')-320)<=3,page.evaluate('scrollY')


def editor_target(page, data):
    dialog=page.get_by_role('dialog')
    if 'missing' in data.case or 'timeout' in data.case or 'mismatch' in data.case:
        expect(dialog.locator('.content-state--error')).to_be_visible()
        expect(dialog.get_by_role('button',name='保存渠道',exact=True)).to_have_count(0)
        if 'timeout' in data.case:
            data.hold_editor=False
            dialog.get_by_role('button',name='重试',exact=True).click()
            expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 001')
    else:
        expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 001')
    assert '/admin/channels/3000/editor' in data.editor_reads


def entries(page, data):
    expect(page.locator('.site-row')).to_have_count(50)
    page.get_by_role('combobox',name='站点排序',exact=True).select_option('name')
    page.get_by_role('button',name='下一页',exact=True).click()
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id','1050')
    data.navigation_history = [page.evaluate("({state:history.state,url:location.hash,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})")]
    page.evaluate("location.hash='/sites?search=120'")
    frames(page)
    data.navigation_history.append(page.evaluate("({state:history.state,url:location.hash,storage:sessionStorage.getItem('pivotflow.resource-list-navigation.v1')})"))
    try: expect(page.locator('.site-row')).to_have_count(1)
    except Exception as error: raise AssertionError(str(data.navigation_history)) from error
    page.get_by_role('textbox',name='搜索站点',exact=True).fill('119')
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id','1118')
    page.go_back(wait_until='domcontentloaded')
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id','1050')
    expect(page.get_by_role('textbox',name='搜索站点',exact=True)).to_have_value('')
    page.go_forward(wait_until='domcontentloaded')
    expect(page.locator('.site-row').first).to_have_attribute('data-site-id','1118')
    expect(page.get_by_role('textbox',name='搜索站点',exact=True)).to_have_value('119')


def editor_late(page, data):
    deadline=time.monotonic()+3
    while not data.editor_pending and time.monotonic()<deadline: page.wait_for_timeout(10)
    assert data.editor_pending
    page.evaluate("location.hash='/channels?focus_channel_id=3001'")
    deadline=time.monotonic()+3
    while len(data.editor_pending)<2 and time.monotonic()<deadline: page.wait_for_timeout(10)
    assert len(data.editor_pending)>=2
    data.editor_response(data.editor_pending.pop())
    expect(page.get_by_role('dialog').get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 002')
    while data.editor_pending: data.editor_response(data.editor_pending.pop(0))
    frames(page)
    expect(page.get_by_role('dialog').get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 002')
    page.keyboard.press('Escape')
    expect(page.get_by_role('dialog')).to_have_count(0)


def unmount_late(page, data):
    expect(page.locator('.site-row')).to_have_count(50)
    data.hold_inventory=True
    page.get_by_role('button',name='刷新站点',exact=True).click()
    wait_inventory(page,data)
    page.get_by_role('link',name='渠道分发',exact=True).first.click()
    expect(page.get_by_role('heading',name='渠道分发',exact=True)).to_be_visible()
    data.hold_inventory=False
    while data.inventory_pending: data.release_inventory(fail='error' in data.case)
    frames(page)
    expect(page.get_by_role('heading',name='渠道分发',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(page.locator('.site-row')).to_have_count(50)
    no_false_missing(page)
    expect(page.locator('.content-state--error')).to_have_count(0)


def shrink(page,data):
    expect(page.locator('.site-row')).to_have_count(50)
    page.get_by_role('button',name='下一页',exact=True).click()
    page.get_by_role('button',name='下一页',exact=True).click()
    expect(page.locator('.site-row')).to_have_count(20)
    data.sites=data.sites[:20]
    page.get_by_role('button',name='刷新站点',exact=True).click()
    expect(page.locator('.site-row')).to_have_count(20)
    expect(page.get_by_role('navigation',name='站点分页')).to_contain_text('1 / 1')


def credential(page,data):
    dialog=page.get_by_role('dialog')
    expect(dialog).to_contain_text('更新凭证 · 合成账号 001')
    page.keyboard.press('Escape')
    expect(dialog).to_have_count(0)
    expect(page.locator('[data-account-id="2000"]')).to_be_focused()


def account_intent_change(page,data):
    expect(page.get_by_role('dialog')).to_contain_text('更新凭证 · 合成账号 001')
    page.evaluate("location.hash='/accounts?focus_account_id=2001'")
    expect(page.get_by_role('dialog')).to_have_count(0)
    expect(page.locator('[data-account-id="2001"]')).to_be_focused()


def editor_back(page,data):
    expect(page.get_by_role('dialog').get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 001')
    page.evaluate("location.hash='/channels'")
    expect(page.get_by_role('dialog')).to_have_count(0)
    expect(page.locator('.channel-row')).to_have_count(50)


def create_late(page,data):
    expect(page.locator('[data-account-id]')).to_have_count(50)
    data.hold_inventory=True
    page.get_by_role('button',name='添加账号',exact=True).click()
    wait_inventory(page,data)
    page.evaluate("location.hash='/accounts?focus_account_id=2001'")
    data.hold_inventory=False
    while data.inventory_pending:data.release_inventory()
    expect(page.locator('[data-account-id="2001"]')).to_be_focused()
    frames(page)
    expect(page.get_by_role('dialog')).to_have_count(0)


def dismissed_channel(page,data):
    dialog=page.get_by_role('dialog')
    expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 001')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.evaluate("location.hash='/channels?focus_channel_id=3001'")
    expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 002')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.go_back(wait_until='domcontentloaded');frames(page)
    expect(dialog).to_have_count(0)
    page.reload(wait_until='domcontentloaded')
    expect(page.locator('.channel-row')).to_have_count(50)
    expect(dialog).to_have_count(0)


def consumed_channel_transition(page,data):
    dialog=page.get_by_role('dialog')
    expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 001')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.evaluate("location.hash='/channels?focus_channel_id=3001'")
    expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 002')
    page.go_back(wait_until='domcontentloaded');frames(page)
    expect(dialog).to_have_count(0)
    page.go_forward(wait_until='domcontentloaded')
    expect(dialog.get_by_role('textbox',name='渠道名称',exact=True)).to_have_value('合成渠道 002')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.get_by_role('link',name='站点管理',exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(page.locator('.channel-row')).to_have_count(50)
    expect(dialog).to_have_count(0)


def dismissed_account(page,data):
    dialog=page.get_by_role('dialog')
    expect(dialog).to_contain_text('更新凭证 · 合成账号 001')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.get_by_role('link',name='站点管理',exact=True).first.click()
    expect(page.get_by_role('heading',name='站点管理',exact=True)).to_be_visible()
    page.go_back(wait_until='domcontentloaded')
    expect(page.locator('[data-account-id="2000"]')).to_be_visible()
    expect(dialog).to_have_count(0)
    page.reload(wait_until='domcontentloaded')
    expect(page.locator('[data-account-id="2000"]')).to_be_visible()
    expect(dialog).to_have_count(0)


def dismissed_create(page,data):
    dialog=page.get_by_role('dialog')
    expect(dialog).to_contain_text('添加账号')
    page.keyboard.press('Escape');expect(dialog).to_have_count(0)
    page.reload(wait_until='domcontentloaded')
    expect(page.locator('[data-account-id]')).to_have_count(1)
    expect(dialog).to_have_count(0)


def failure_keeps_page(page,data):
    account=data.case.startswith('account')
    rows=page.locator('[data-account-id]' if account else '.site-row')
    expect(rows).to_have_count(50)
    page.get_by_role('combobox',name='账号排序' if account else '站点排序',exact=True).select_option('name')
    page.get_by_role('button',name='下一页',exact=True).click()
    attr='data-account-id' if account else 'data-site-id';expected='2050' if account else '1050'
    expect(rows.first).to_have_attribute(attr,expected)
    data.fail_inventory=True
    page.reload(wait_until='domcontentloaded')
    expect(page.locator('.content-state--error')).to_contain_text('synthetic_navigation_inventory_failed')
    data.fail_inventory=False
    page.locator('.content-state--error').get_by_role('button',name='重试',exact=True).click()
    expect(rows.first).to_have_attribute(attr,expected)


def site_dialog_change(page,data):
    row=page.locator('[data-site-id="1119"]')
    expect(row).to_be_focused()
    if 'details' in data.case: row.get_by_role('button',name='查看 合成站点 120 详情',exact=True).click()
    else: row.get_by_role('button',name='编辑 合成站点 120',exact=True).click()
    expect(page.get_by_role('dialog')).to_be_visible()
    page.evaluate("location.hash='/sites?focus_site_id=1000'")
    expect(page.get_by_role('dialog')).to_have_count(0)
    expect(page.locator('[data-site-id="1000"]')).to_be_focused()


def create_timeout(page,data):
    expect(page.locator('[data-account-id]')).to_have_count(50)
    data.hold_inventory=True
    button=page.get_by_role('button',name='添加账号',exact=True)
    button.click();wait_inventory(page,data)
    expect(button).to_be_enabled()
    expect(page.locator('.operation-notice--error')).to_contain_text('12 秒')
    expect(page.get_by_role('dialog')).to_have_count(0)
    data.hold_inventory=False
    button.click()
    expect(page.get_by_role('dialog')).to_contain_text('添加账号')
    while data.inventory_pending:data.release_inventory(fail=True)
    frames(page)
    expect(page.get_by_role('dialog')).to_contain_text('添加账号')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--case', action='append')
    args = parser.parse_args()
    specs = [('site-offpage', offpage, '/sites?focus_site_id=1000', 1440),
             ('site-hidden', hidden, '/sites?focus_site_id=1000&search=120', 1440),
             ('site-hidden-390', hidden, '/sites?focus_site_id=1000&search=120', 390),
             ('site-reduced-motion', reduced, '/sites?focus_site_id=1119', 1440),
             ('site-back-range', return_sites, '/sites', 1440),
             ('site-offpage-390', offpage, '/sites?focus_site_id=1000',390),
             ('site-offpage-1280', offpage, '/sites?focus_site_id=1000',1280),
             ('site-offpage-dark', offpage, '/sites?focus_site_id=1000',1440),
             ('site-app-motion', reduced, '/sites?focus_site_id=1119',1440),
             ('site-missing',missing,'/sites?focus_site_id=99999',1440),
             ('site-invalid',invalid,'/sites?focus_site_id=0x10',1440),
             ('site-read-failure',read_failure,'/sites?focus_site_id=1000',1440),
             ('site-read-timeout',read_failure,'/sites?focus_site_id=1000',1440),
             ('site-slow-target',slow_target,'/sites?focus_site_id=1000',1440),
             ('site-manual-page',manual_page,'/sites?focus_site_id=1000',1440),
             ('site-history-entries',entries,'/sites',1440),
             ('site-storage-denied',return_sites,'/sites',1440),
             ('account-offpage',account_offpage,'/accounts?focus_account_id=2000',1440),
             ('account-offpage-1024',account_offpage,'/accounts?focus_account_id=2000',1024),
             ('account-hidden',account_hidden,'/accounts?focus_account_id=2000&site_id=1001',1440),
             ('account-missing',missing,'/accounts?focus_account_id=99999&open_credential=1',1440),
             ('account-invalid',invalid,'/accounts?focus_account_id=2000&focus_account_id=2001&open_credential=1',1440),
             ('account-read-failure',read_failure,'/accounts?focus_account_id=2000',1440),
             ('account-read-timeout',read_failure,'/accounts?focus_account_id=2000',1440),
             ('account-back-reload',return_accounts,'/accounts',1440),
             ('channel-back-range',channel_return,'/channels',1440),
             ('channel-editor-offpage',editor_target,'/channels?focus_channel_id=3000',1440),
             ('channel-editor-list-slow',editor_target,'/channels?focus_channel_id=3000',1440),
             ('channel-editor-missing',editor_target,'/channels?focus_channel_id=3000',1440),
             ('channel-editor-timeout',editor_target,'/channels?focus_channel_id=3000',1440),
             ('channel-editor-mismatch',editor_target,'/channels?focus_channel_id=3000',1440),
             ('channel-editor-late',editor_late,'/channels?focus_channel_id=3000',1440),
             ('site-unmount-late-success',unmount_late,'/sites',1440),
             ('site-unmount-late-error',unmount_late,'/sites',1440),
             ('site-shrink',shrink,'/sites',1440),
             ('account-credential',credential,'/accounts?focus_account_id=2000&open_credential=1',1440),
             ('account-intent-change',account_intent_change,'/accounts?focus_account_id=2000&open_credential=1',1440),
             ('channel-editor-back',editor_back,'/channels?focus_channel_id=3000',1440),
             ('account-create-late',create_late,'/accounts',1440),
             ('review-channel-dismissed',dismissed_channel,'/channels?focus_channel_id=3000',1440),
             ('review-channel-consumed-transition',consumed_channel_transition,'/channels?focus_channel_id=3000',1440),
             ('review-account-dismissed',dismissed_account,'/accounts?focus_account_id=2000&open_credential=1',1440),
             ('review-create-dismissed',dismissed_create,'/accounts?site_id=1000&create=1',1440),
             ('site-review-failure-keeps-page',failure_keeps_page,'/sites',1440),
             ('account-review-failure-keeps-page',failure_keeps_page,'/accounts',1440),
             ('review-site-dialog-change',site_dialog_change,'/sites?focus_site_id=1119',1440),
             ('review-site-details-change',site_dialog_change,'/sites?focus_site_id=1119',1440),
             ('review-create-timeout',create_timeout,'/accounts',1440)]
    if args.case:
        if set(args.case)-{s[0] for s in specs}: parser.error('unknown case')
        specs = [s for s in specs if s[0] in args.case]
    args.output.mkdir(parents=True, exist_ok=False)
    server = ThreadingHTTPServer(('127.0.0.1', 0), partial(StaticHandler, root=args.root.resolve()))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True); thread.start()
    result = {'pass': False, 'checks': [], 'unexpected_events': [], 'server_closed': False,
              'environment': {'source_commit': command_output(args.root, ['git', '-c', 'safe.directory='+str(args.root.resolve()), 'rev-parse', 'HEAD']),
                              'assets': asset_identity(args.root), 'test_sources': baseline_source_identity(),
                              'product_sources': {name: hashlib.sha256((args.root/name).read_bytes()).hexdigest() for name in ('console/src/pages/SitesPage.tsx','console/src/pages/AccountsPageV2.tsx','console/src/pages/ChannelsPage.tsx','console/src/pages/routeNavigation.ts','console/src/pages/resourceListNavigation.ts','console/src/pages/useResourceListNavigation.ts','console/src/pages/useResourceTargetFocus.ts','console/src/pages/ResourceNavigationStatus.tsx','console/src/pages/resourceNavigation.css')},
                              'timeout_test_clock_ms': 800, 'network_simulated_latency_ms': {'channel_list': 200, 'inventory': 0}, 'database': 'none; synthetic intercepted API'}}
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(headless=True, args=['--no-proxy-server', '--disable-background-networking'])
            try:
                current_name = ['']
                class GuardedBrowser:
                    def new_context(self, **kwargs):
                        context = browser.new_context(**kwargs, service_workers='block')
                        context.add_init_script('''window.__navigationScrolls=[];const scroll=Element.prototype.scrollIntoView;Element.prototype.scrollIntoView=function(options){window.__navigationScrolls.push({id:this.dataset.siteId||this.dataset.accountId,behavior:options?.behavior});return scroll.call(this,options)};''')
                        if hasattr(context, 'route_web_socket'):
                            def block(socket):
                                runner.events.append({'unexpected_websocket': socket.url}); socket.close(code=1000)
                            context.route_web_socket('**/*', block)
                        context.add_init_script("const setTimer=window.setTimeout; window.setTimeout=(callback,ms,...args)=>setTimer(callback,ms===12000?800:ms,...args);")
                        if current_name[0] == 'site-storage-denied':
                            context.add_init_script("const get=Storage.prototype.getItem,set=Storage.prototype.setItem;Storage.prototype.getItem=function(key){if(this===sessionStorage)throw new DOMException('denied','SecurityError');return get.call(this,key)};Storage.prototype.setItem=function(key,value){if(this===sessionStorage)throw new DOMException('full','QuotaExceededError');return set.call(this,key,value)}")
                        return context
                runner = Runner(GuardedBrowser(), f'http://127.0.0.1:{server.server_port}', args.output, [], data_factory=NavigationData)
                for name, callback, path, width in specs:
                    current_name[0]=name
                    def checked(page, data):
                        data.output=args.output
                        try: callback(page, data)
                        finally:
                            data.hold_inventory = False
                            while data.inventory_pending: data.release_inventory()
                            while data.pending: data.release()
                            while data.editor_pending: data.editor_response(data.editor_pending.pop(0))
                    runner.case(name, checked, path=path, width=width, height=844 if width == 390 else 900,
                                touch=width == 390, theme='dark' if name.endswith('dark') else 'light', wait_until='domcontentloaded')
                result.update(checks=runner.results, unexpected_events=runner.events)
            finally: browser.close()
    except Exception as error: result['fatal_error'] = f'{type(error).__name__}: {error}'
    finally:
        server.shutdown(); server.server_close(); thread.join(timeout=5)
        result['server_closed'] = not thread.is_alive()
    result['pass'] = (len(result['checks']) == len(specs) and all(c['pass'] for c in result['checks'])
                      and not result['unexpected_events'] and not result.get('fatal_error') and result['server_closed'])
    (args.output/'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({'pass': result['pass'], 'checks': len(result['checks']),
                      'failed': [c['case'] for c in result['checks'] if not c['pass']], 'server_closed': result['server_closed']}))
    return 0 if result['pass'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
