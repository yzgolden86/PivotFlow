"""Exercise the built L01 editor with synthetic, read-only API responses."""

import argparse
import copy
import json
import re
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit

from playwright.sync_api import Error, expect, sync_playwright

from console_layout_smoke import GuardedBrowser, LayoutData
from ui_refinement_smoke import Runner, StaticHandler


class CapabilityData(LayoutData):
    def __init__(self, case):
        super().__init__(case)
        self.mode = 'ready'
        self.held = []
        self.capability_reads = []
        self.accounts = self.accounts[:2]
        for account in self.accounts:
            account.update(credential_type='access_token', credential_configured=True,
                           enabled=True, last_error='', last_refresh_status='success')
        self.accounts[0]['label'] = 'L01 合成账号甲'
        self.accounts[1]['label'] = 'L01 合成账号乙'

    def snapshot(self, account_id):
        account = next(item for item in self.accounts if item['id'] == account_id)
        fact = {'state': 'supported', 'source': 'adapter_declaration'}
        payload = {
            'account_id': account_id, 'site_id': account['site_id'], 'provider_id': 'synthetic',
            'generated_at': 1797000000000, 'activation': 'enabled',
            'capabilities': {
                'models': copy.deepcopy(fact), 'balance': copy.deepcopy(fact),
                'announcements': copy.deepcopy(fact),
                'server_checkin': {'state': 'unknown', 'source': 'unknown'},
                'browser_checkin': {'state': 'requires_browser', 'source': 'site_observation',
                                    'observed_at': 1796999000000},
                'credential_refresh': {'state': 'supported', 'source': 'local_credential'},
            },
            'credential': {'state': 'configured', 'expiry_state': 'unknown'},
            'recovery': {'action': 'exchange_unknown' if account_id == self.accounts[0]['id']
                         else 'user_id_required'},
            'native_asset': {'state': 'current', 'quantity': 0, 'unit': 'quota',
                             'source': 'api_user_self.quota', 'protocol': 'newapi_self_quota_v1',
                             'observed_at': 1796999000000, 'checked_at': 1796999000000},
            'checkin_reset': {'state': 'unknown', 'source': 'unknown',
                              'local_timezone': 'America/New_York'},
        }
        if 'native-stale' in self.case:
            payload['native_asset'].update(state='stale', quantity=-37, checked_at=1797000000000)
        elif self.case.endswith('native-unknown'):
            payload['native_asset'] = {'state': 'unknown'}
        elif self.case.endswith('native-unavailable'):
            payload['native_asset'] = {'state': 'unavailable'}
        elif self.case.endswith('native-legacy'):
            del payload['native_asset']
            del payload['checkin_reset']
        return payload

    def route(self, route):
        match = re.fullmatch(r'/admin/site-accounts/(\d+)/capabilities', urlsplit(route.request.url).path)
        if not match:
            return super().route(route)
        account_id = int(match.group(1))
        self.capability_reads.append(account_id)
        self.calls.append({'path': urlsplit(route.request.url).path, 'method': route.request.method})
        if self.mode == 'hold':
            self.held.append((route, account_id))
        elif self.mode == 'error':
            route.fulfill(status=503, content_type='application/json',
                          body='{"success":false,"error":"synthetic_unavailable"}')
        elif self.mode == 'malformed':
            payload = self.snapshot(account_id)
            del payload['credential']
            self.fulfill(route, payload)
        elif self.mode == 'malformed_native':
            payload = self.snapshot(account_id)
            payload['native_asset']['quantity'] = '0'
            self.fulfill(route, payload)
        else:
            self.fulfill(route, self.snapshot(account_id))

    def release(self):
        for route, account_id in self.held:
            try:
                self.fulfill(route, self.snapshot(account_id))
            except Error:
                pass
        self.held.clear()


def open_editor(page, data, index=0):
    account_id = data.accounts[index]['id']
    page.locator(f'.account-records article[data-account-id="{account_id}"]').get_by_role(
        'button', name='凭证', exact=True).click()
    dialog = page.get_by_role('dialog')
    expect(dialog).to_be_visible()
    return dialog, dialog.get_by_role('region', name='账号能力与恢复')


def manual_entry(dialog):
    field = dialog.locator('.credential-update-form input').first
    expect(field).to_be_enabled()
    field.fill('synthetic-manual-credential')
    expect(field).to_have_value('synthetic-manual-credential')
    expect(dialog.get_by_role('button', name='验证凭证', exact=True)).to_be_enabled()


def cases(runner):
    def ready(page, data):
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('不要重复兑换')
        expect(panel.locator('dt')).to_have_count(6)
        expect(panel).to_contain_text('适配器声明')
        expect(panel).to_contain_text('站点观察')
        expect(panel).to_contain_text('0 额度')
        expect(panel).to_contain_text('换算与付款资产：未知')
        expect(panel).to_contain_text('上游实际重置时间：未知')
        manual_entry(dialog)
        runner.check(panel.evaluate('(element) => element.scrollWidth <= element.clientWidth + 1'),
                     'Capability panel overflows horizontally')
        runner.check(dialog.evaluate('(element) => element.scrollWidth <= element.clientWidth + 1'),
                     'Credential dialog overflows horizontally')
        runner.check(len(data.capability_reads) == 1, 'Opening one editor read multiple accounts')

    runner.case('l01-desktop-ready', ready, path='/accounts')
    runner.case('l01-mobile-ready', ready, path='/accounts', width=390, height=844, touch=True)

    def loading(page, data):
        data.mode = 'hold'
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('读取账号能力')
        manual_entry(dialog)
        data.release()
        expect(panel).to_contain_text('不要重复兑换')
        expect(dialog.locator('.credential-update-form input').first).to_have_value('synthetic-manual-credential')

    runner.case('l01-local-loading', loading, path='/accounts')

    def failure(page, data):
        data.mode = 'malformed' if data.case.endswith('malformed') else 'error'
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('仍可手工更新凭证')
        manual_entry(dialog)
        data.mode = 'ready'
        panel.get_by_role('button', name='重试', exact=True).click()
        expect(panel).to_contain_text('不要重复兑换')
        expect(dialog.locator('.credential-update-form input').first).to_have_value('synthetic-manual-credential')
        runner.check(len(data.capability_reads) == 2, 'Local retry did not issue exactly one new read')

    runner.case('l01-local-error', failure, path='/accounts')
    runner.case('l01-local-malformed', failure, path='/accounts')

    def timeout(page, data):
        data.mode = 'hold'
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('读取账号能力')
        expect(panel).to_contain_text('读取超时', timeout=11000)
        manual_entry(dialog)
        data.release()
        expect(panel).to_contain_text('读取超时')
        data.mode = 'ready'
        panel.get_by_role('button', name='重试', exact=True).click()
        expect(panel).to_contain_text('不要重复兑换')

    runner.case('l01-local-timeout', timeout, path='/accounts')

    def switch(page, data):
        data.mode = 'hold'
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('读取账号能力')
        dialog.get_by_role('button', name='关闭弹窗', exact=True).click()
        expect(dialog).not_to_be_visible()
        data.mode = 'ready'
        next_index = 0 if data.case.endswith('reopen') else 1
        dialog, panel = open_editor(page, data, next_index)
        expected = '不要重复兑换' if next_index == 0 else '需要上游用户 ID'
        expect(panel).to_contain_text(expected)
        data.release()
        expect(panel).to_contain_text(expected)
        if next_index != 0:
            expect(panel).not_to_contain_text('不要重复兑换')
        manual_entry(dialog)
        runner.check(data.capability_reads == [data.accounts[0]['id'], data.accounts[next_index]['id']],
                     'Closing and opening editors changed the requested account scope')

    runner.case('l01-account-switch', switch, path='/accounts')
    runner.case('l01-account-reopen', switch, path='/accounts')

    def native_state(page, data):
        dialog, panel = open_editor(page, data)
        if 'native-stale' in data.case:
            expect(panel).to_contain_text('上次观察（已过期）')
            expect(panel).to_contain_text('-37 额度')
        elif data.case.endswith('native-unavailable'):
            expect(panel).to_contain_text('暂时无法读取原生额度')
        else:
            expect(panel).to_contain_text('原生额度：未知')
        expect(panel).to_contain_text('上游实际重置时间：未知')
        expect(panel).not_to_contain_text('零点重置')
        expect(panel).not_to_contain_text('USD')
        manual_entry(dialog)
        runner.check(panel.evaluate('(element) => element.scrollWidth <= element.clientWidth + 1'),
                     'Native quota facts overflow horizontally')

    runner.case('l01-native-stale', native_state, path='/accounts')
    runner.case('l01-native-stale-mobile', native_state, path='/accounts', width=390, height=844, touch=True)
    runner.case('l01-native-unknown', native_state, path='/accounts')
    runner.case('l01-native-unavailable', native_state, path='/accounts')
    runner.case('l01-native-legacy', native_state, path='/accounts')

    def malformed_native(page, data):
        data.mode = 'malformed_native'
        dialog, panel = open_editor(page, data)
        expect(panel).to_contain_text('仍可手工更新凭证')
        manual_entry(dialog)
        data.mode = 'ready'
        panel.get_by_role('button', name='重试', exact=True).click()
        expect(panel).to_contain_text('0 额度')

    runner.case('l01-native-malformed', malformed_native, path='/accounts')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer(('127.0.0.1', 0), partial(StaticHandler, root=root))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    result = {'pass': False}
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True, args=['--no-proxy-server', '--disable-background-networking'])
            try:
                base = f'http://127.0.0.1:{server.server_port}'
                runner = Runner(browser, base, output, [], data_factory=CapabilityData)
                runner.browser = GuardedBrowser(browser, runner.events, base)
                original_factory = runner.data_factory

                def make_data(name):
                    data = original_factory(name)
                    data.unexpected = runner.events
                    return data

                runner.data_factory = make_data
                cases(runner)
                result.update(checks=runner.results, unexpected_events=runner.events)
            finally:
                browser.close()
    except Exception as error:
        result['fatal_error'] = f'{type(error).__name__}: {error}'
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
    result['server_closed'] = not thread.is_alive()
    result['pass'] = (len(result.get('checks', [])) == 14 and all(item['pass'] for item in result['checks'])
                      and not result.get('unexpected_events') and not result.get('fatal_error') and result['server_closed'])
    (output / 'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(result, ensure_ascii=False))
    raise SystemExit(0 if result['pass'] else 1)


if __name__ == '__main__':
    main()
