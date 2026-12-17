"""Verify F13/F14/F15 and model navigation against bundles built by the main thread."""

from __future__ import annotations

import argparse
import copy
import json
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from l03_model_catalog_smoke import CatalogData
from l05_model_route_policy_smoke import L05Data, policy_scope
from l07_daily_batch_filter_export_smoke import L07Data
from ui_accessibility_smoke import ROOT, StaticHandler


class LegacyCatalogData(CatalogData):
    def __init__(self):
        super().__init__('fix-f13-legacy')
        fields = {key: {'status': 'unknown', 'value': None}
                  for key in ('input_modalities', 'output_modalities')}
        self.override_records['model-base-mini'] = {
            'version': 1, 'model': 'model-base-mini', 'revision': 11,
            'updated_at': '2026-12-14T00:00:00Z', 'fields': fields,
            'history': [{'revision': index + 1, 'updated_at': '2026-12-13T00:00:00Z',
                         'previous': copy.deepcopy(fields)} for index in range(10)],
        }

    def fulfill(self, route, data, count=None):
        record = data.get('record', data) if isinstance(data, dict) else None
        if isinstance(record, dict) and isinstance(record.get('history'), list):
            record['history'] = record['history'][-10:]
        legacy_response = copy.deepcopy(data)

        def legacy_null(value):
            if isinstance(value, dict):
                for name, item in value.items():
                    if name in ('input_modalities', 'output_modalities') and isinstance(item, dict) and item.get('value') == []:
                        item['value'] = None
                    legacy_null(item)
            elif isinstance(value, list):
                for item in value:
                    legacy_null(item)

        legacy_null(legacy_response)
        super().fulfill(route, legacy_response, count)


class ConflictingCatalogData(CatalogData):
    def __init__(self):
        super().__init__('fix-catalog-conflict')
        self.override_conflict_next = True

    def fulfill(self, route, data, count=None):
        if isinstance(data, dict) and data.get('model') == 'model-base-mini' and data.get('revision') == 1:
            data['fields']['tools'] = {'status': 'unsupported', 'value': False}
        super().fulfill(route, data, count)


class DelayedExportData(L07Data):
    def __init__(self):
        super().__init__('fix-export-captured-scope')
        self.pending = None

    def route(self, route):
        parsed = urlsplit(route.request.url)
        if parsed.path == '/admin/request-traces/export':
            self.pending = (route, parse_qs(parsed.query))
            return
        super().route(route)


def catalog_roundtrip(page, data, output):
    card = page.locator('[data-model="model-base-mini"]')
    card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
    dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
    expect(dialog.get_by_label('输入模态覆盖状态', exact=True)).to_have_value('unknown')
    expect(dialog.get_by_label('输出模态覆盖状态', exact=True)).to_have_value('unknown')
    for index, (field, status) in enumerate([
        ('输入模态', 'unknown'), ('输出模态', 'unsupported'),
        ('输入模态', 'unsupported'), ('输出模态', 'unknown'),
    ]):
        dialog.get_by_label(f'{field}覆盖状态', exact=True).select_option(status)
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog).to_have_count(0)
        payload = data.override_writes[-1]
        key = 'input_modalities' if field == '输入模态' else 'output_modalities'
        assert payload['fields'][key] == {'status': status, 'value': []}, payload
        card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        expect(dialog.get_by_label(f'{field}覆盖状态', exact=True)).to_have_value(status)
        assert len(data.override_writes) == index + 1
    dialog.get_by_role('button', name='取消', exact=True).click()


def conflict_merge(page, data, output):
    page.locator('[data-model="model-base-mini"]').get_by_role('button', name='编辑人工覆盖', exact=True).click()
    dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
    dialog.get_by_label('工具调用覆盖状态', exact=True).select_option('known')
    save = dialog.get_by_role('button', name='保存人工覆盖', exact=True)
    save.click()
    comparison = dialog.get_by_role('region', name='核对最新资料')
    expect(comparison).to_contain_text('最新值：明确不支持')
    expect(dialog.get_by_label('模型推理覆盖状态', exact=True)).to_have_value('known')
    expect(dialog.get_by_label('工具调用覆盖状态', exact=True)).to_have_value('known')
    expect(save).to_be_disabled()
    dialog.get_by_role('button', name='重新读取', exact=True).click()
    expect(dialog).to_contain_text('Revision 1')
    expect(dialog.get_by_role('button', name='保留我的工具调用', exact=True)).to_be_visible()
    expect(save).to_be_disabled()
    comparison.get_by_role('button', name='保留我的工具调用', exact=True).click()
    expect(save).to_be_enabled()
    save.click()
    expect(dialog).to_have_count(0)
    fields = data.override_records['model-base-mini']['fields']
    assert fields['tools'] == {'status': 'known', 'value': True}, fields
    assert fields['reasoning'] == {'status': 'known', 'value': True}, fields
    assert len(data.override_writes) == 2, data.override_writes


def policy_paging(page, data, output):
    panel = page.get_by_role('region', name='组路由实验')
    panel.get_by_role('button', name='新建实验', exact=True).click()
    panel.get_by_label('策略预设', exact=True).select_option('manual')
    panel.get_by_label('合成路由渠道 201 人工倍率', exact=True).fill('20')
    pager = page.get_by_role('navigation', name='相关渠道分页')
    pager.get_by_role('button', name='下一页', exact=True).click()
    expect(page.get_by_role('region', name='相关渠道')).to_contain_text('渠道 21–40')
    expect(panel.get_by_label('策略预设', exact=True)).to_have_value('manual')
    pager.get_by_role('button', name='上一页', exact=True).click()
    expect(panel.get_by_label('合成路由渠道 201 人工倍率', exact=True)).to_have_value('20')
    pager.get_by_role('button', name='下一页', exact=True).click()
    expect(page.get_by_role('region', name='相关渠道')).to_contain_text('渠道 21–40')
    panel.get_by_role('button', name='保存组策略', exact=True).click()
    expect(panel.get_by_role('button', name='编辑策略', exact=True)).to_be_visible()
    assert len(data.policy_writes) == 1, data.policy_writes
    assert {'channel_id': 201, 'multiplier': 20} in data.policy_writes[0]['weights']


def export_scope(page, data, output):
    expect(page.locator('.request-ledger-row').first).to_be_visible()
    page.get_by_role('button', name='导出脱敏日志', exact=True).click()
    page.wait_for_timeout(150)
    assert data.pending is not None
    page.get_by_label('最终结果', exact=True).select_option('error')
    expect(page.get_by_label('最终结果', exact=True)).to_have_value('error')
    with page.expect_download() as pending:
        route, query = data.pending
        data.fulfill(route, data._export_document(query))
    destination = output / 'captured-scope-export.json'
    pending.value.save_as(destination)
    assert json.loads(destination.read_text(encoding='utf-8'))['filters']['outcome'] == ''
    notice = page.locator('.request-export-notice')
    expect(notice).to_contain_text('导出开始时范围')
    expect(notice).to_contain_text('全部结果')
    expect(notice).not_to_contain_text('当前筛选')


def navigation(page, data, output):
    tabs = page.get_by_role('navigation', name='模型工作区')
    expect(tabs.get_by_role('link', name='模型资料', exact=True)).to_have_attribute('aria-current', 'page')
    expect(page.locator('h1')).to_have_text('模型资料')
    expect(page.locator('.model-facts-intro')).to_have_count(0)
    help_trigger = page.locator('.page-header .help-tip-trigger')
    expect(help_trigger).to_be_visible()
    help_trigger.hover()
    expect(page.locator('.help-tip-bubble')).to_contain_text('不鉴定上游模型身份')
    page.mouse.move(0, 0)
    assert page.locator('.nav-item', has_text='模型事实').count() == 0
    tabs.get_by_role('link', name='可用模型', exact=True).click()
    expect(tabs.get_by_role('link', name='可用模型', exact=True)).to_have_attribute('aria-current', 'page')
    tabs.get_by_role('link', name='连通测试', exact=True).click()
    expect(tabs.get_by_role('link', name='连通测试', exact=True)).to_have_attribute('aria-current', 'page')
    expect(page.locator('.test-composer')).to_be_visible()
    page.go_back()
    expect(tabs.get_by_role('link', name='可用模型', exact=True)).to_have_attribute('aria-current', 'page')
    tabs.get_by_role('link', name='模型资料', exact=True).click()
    expect(page.locator('h1')).to_have_text('模型资料')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--root', type=Path, default=ROOT)
    parser.add_argument('--output', type=Path, default=ROOT / '.superpowers/fixes-20261214/console/browser')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer(('127.0.0.1', 0), partial(StaticHandler, root=args.root))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    base = f'http://127.0.0.1:{server.server_port}'
    results = []
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True, args=['--no-proxy-server', '--disable-background-networking'])
            try:
                for width in (1440, 390):
                    for name, factory, path, callback in [
                        ('f13-legacy-current-history', LegacyCatalogData, '/model-catalog', catalog_roundtrip),
                        ('catalog-three-way-merge', ConflictingCatalogData, '/model-catalog', conflict_merge),
                        ('f14-policy-paging', L05Data, policy_scope(), policy_paging),
                        ('f15-captured-export', DelayedExportData, '/logs?view=requests&range=today', export_scope),
                        ('model-navigation', lambda: CatalogData('fix-navigation'), '/model-catalog', navigation),
                    ]:
                        result = {'case': f'{name}-{width}', 'passed': False, 'errors': [], 'external_requests': []}
                        context = browser.new_context(viewport={'width': width, 'height': 1000}, accept_downloads=True)
                        context.add_init_script("localStorage.setItem('pivotflow_token','synthetic-fixes-only');localStorage.setItem('pivotflow_web_role','admin');")
                        page = context.new_page()
                        page.set_default_timeout(10_000)
                        page.on('pageerror', lambda error: result['errors'].append(str(error)))
                        data = factory()

                        def intercept(route):
                            parsed = urlsplit(route.request.url)
                            if parsed.netloc != urlsplit(base).netloc:
                                result['external_requests'].append(route.request.url)
                                route.abort('blockedbyclient')
                            elif parsed.path.startswith(('/admin/', '/dashboard/')):
                                data.route(route)
                            elif parsed.path.startswith(('/v1/', '/v1beta/')):
                                route.abort('blockedbyclient')
                            else:
                                route.continue_()

                        context.route('**/*', intercept)
                        try:
                            page.goto(base + '/web/console/#' + path, wait_until='networkidle')
                            callback(page, data, args.output)
                            assert not result['errors'], result['errors']
                            assert not result['external_requests'], result['external_requests']
                            result['passed'] = True
                        except Exception as error:
                            result['error'] = str(error)[:2400]
                        finally:
                            page.screenshot(path=str(args.output / f'{name}-{width}.png'))
                            context.unroute_all(behavior='ignoreErrors')
                            context.close()
                        results.append(result)
            finally:
                browser.close()
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
    (args.output / 'results.json').write_text(json.dumps(results, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(results, ensure_ascii=True))
    raise SystemExit(0 if all(result['passed'] for result in results) else 1)


if __name__ == '__main__':
    main()
