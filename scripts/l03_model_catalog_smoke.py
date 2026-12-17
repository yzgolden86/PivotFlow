"""Verify the built model fact page with local synthetic, read-only responses."""

import argparse
import copy
import json
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import Error, expect, sync_playwright

from console_layout_smoke import GuardedBrowser, LayoutData
from model_routes_smoke import build_diagnostic
from ui_refinement_smoke import Runner, StaticHandler


def model_fact(name, status='unknown', price=None):
    known = status in ('known', 'stale')
    evidence = [{'source': 'models.dev', 'observed_at': '2026-12-12T00:00:00Z',
                 'stale': status == 'stale', 'detail': name}] if known else []

    def field(value):
        return {'status': status, 'value': value, 'evidence': copy.deepcopy(evidence)}

    return {
        'model': name, 'canonical_model': 'model-base' if name == 'model-base-mini' else name,
        'aliases': [], 'alias_count': 0, 'variant_family': 'synthetic-family' if known else '',
        'sources': evidence or [{'source': 'channel_configuration'}],
        'configured_channels': 2, 'enabled_channels': 1,
        'provider': field('openai' if known else ''),
        'capabilities': {
            'input_modalities': field(['text', 'image'] if known else None),
            'output_modalities': field(['text'] if known else None),
            'context_tokens': field(128000 if known else 0),
            'max_output_tokens': field(8192 if known else 0),
            'tools': field(known), 'structured_output': field(known),
            'reasoning': field(known),
            'translation_thinking': {'status': 'known', 'value': True,
                                     'evidence': [{'source': 'cliproxy_static', 'detail': 'synthetic-frozen-snapshot'}]},
        },
        'pricing': {'status': status, 'currency': 'USD' if known else '',
                    'kind': 'token' if known else 'unknown',
                    'input_price': price, 'output_price': price,
                    'cache_read_price': None, 'cache_write_price': None, 'per_call_price': None,
                    'tiers': [], 'sources': evidence, 'stale': status == 'stale',
                    'observed_at': '2026-10-01T00:00:00Z' if status == 'stale' else '2026-12-12T00:00:00Z' if known else ''},
    }


class CatalogData(LayoutData):
    def __init__(self, case):
        super().__init__(case)
        for number, token in enumerate(self.tokens, start=101):
            token['id'] = number
        self.catalog_mode = 'error' if case == 'catalog-initial-error' else 'ready'
        self.scope_mode = 'ready'
        self.held = []
        self.catalog_calls = []
        self.override_records = {}
        self.override_writes = []
        self.held_override_responses = []
        self.override_conflict_next = False
        self.override_mode = ''
        self.facts = [model_fact('model-base', 'known', 0), model_fact('model-base-mini'),
                      model_fact('model-old', 'stale', 0.0000001)]
        self.facts.extend(model_fact(f'model-private-{number:02d}') for number in range(24))

    def payload(self, query):
        selected = query.get('model', [''])[0]
        items = copy.deepcopy(self.facts)
        for item in items:
            override = self.override_records.get(item['model'])
            if not override or not override.get('fields'):
                continue
            item['override'] = {'revision': override['revision'], 'fields': list(override['fields']),
                                'updated_at': override.get('updated_at', '')}
            item['sources'].append({'source': 'manual_override', 'observed_at': override.get('updated_at', '')})
            for name, field in override['fields'].items():
                if name in ('tools', 'structured_output', 'reasoning'):
                    item['capabilities'][name] = {**field, 'evidence': [{'source': 'manual_override',
                                                                           'observed_at': override.get('updated_at', '')}]}
        existing = {item['model'] for item in items}
        for model_name, override in self.override_records.items():
            if model_name in existing or not override.get('fields'):
                continue
            item = model_fact(model_name)
            item.update(canonical_model=model_name, configured_channels=0, enabled_channels=0,
                        sources=[{'source': 'manual_override', 'observed_at': override.get('updated_at', '')}],
                        override={'revision': override['revision'], 'fields': list(override['fields']),
                                  'updated_at': override.get('updated_at', '')})
            for name, field in override['fields'].items():
                if name in ('tools', 'structured_output', 'reasoning'):
                    item['capabilities'][name] = {**field, 'evidence': [{'source': 'manual_override',
                                                                           'observed_at': override.get('updated_at', '')}]}
            items.append(item)
        items.sort(key=lambda item: item['model'])
        if selected:
            items = [item for item in items if item['model'] == selected]
        search = query.get('search', [''])[0].casefold()
        if search:
            items = [item for item in items if search in item['model'].casefold()]
        for key, matches in [
            ('provider', lambda item, value: item['provider']['value'] == value),
            ('pricing_status', lambda item, value: item['pricing']['status'] == value),
            ('capability', lambda item, value: item['capabilities'].get(value, {}).get('status') == 'known'),
            ('source', lambda item, value: any(source['source'] == value for source in item['sources'])),
        ]:
            if key in query:
                items = [item for item in items if matches(item, query[key][0])]
        if query.get('free_only') == ['true']:
            items = [item for item in items if item['pricing']['status'] == 'known'
                     and item['pricing']['input_price'] == 0 and item['pricing']['output_price'] == 0]
        limit, offset = int(query.get('limit', ['24'])[0]), int(query.get('offset', ['0'])[0])
        payload = {'version': 1, 'items': items[offset:offset + limit], 'total': len(items),
                   'offset': offset, 'limit': limit, 'observed_at': '2026-12-12T00:00:00Z',
                   'catalog_fetched_at': '2026-12-12T00:00:00Z', 'catalog_source': 'synthetic_cache',
                   'providers': ['openai']}
        if selected:
            diagnostic = build_diagnostic(selected, query.get('client_protocol', ['openai'])[0],
                                          query.get('token_id', [''])[0], 0, 20, channel_count=2)
            if query.get('token_id') == ['101']:
                diagnostic['token'].update(admission='blocked', model_allowed=False)
                diagnostic['token']['reasons'] = [{'code': 'model_denied', 'message': '合成令牌未允许此模型。',
                                                  'blocking': True, 'stage': 'admission'}]
                diagnostic['policy'].update(candidate_count=0, attemptable_count=0)
            payload['scope'] = diagnostic
        return payload

    def permits_mutation(self, request):
        return (request.method == 'PUT' and urlsplit(request.url).path == '/admin/model-catalog/override'
                and request.url.startswith('http://127.0.0.1:'))

    def route(self, route):
        parsed = urlsplit(route.request.url)
        if parsed.path == '/admin/model-catalog/override':
            self.calls.append({'path': parsed.path, 'method': route.request.method})
            model_name = parse_qs(parsed.query).get('model', [''])[0]
            if route.request.method == 'GET':
                record = copy.deepcopy(self.override_records.get(model_name, {
                    'version': 1, 'model': model_name, 'revision': 0, 'fields': {}, 'history': [],
                }))
                self.fulfill(route, record)
                return
            request = json.loads(route.request.post_data or '{}')
            self.override_writes.append(request)
            current = self.override_records.get(request['model'], {
                'version': 1, 'model': request['model'], 'revision': 0, 'fields': {}, 'history': [],
            })
            if self.override_conflict_next:
                self.override_conflict_next = False
                self.override_records[request['model']] = {
                    'version': 1, 'model': request['model'], 'revision': current['revision'] + 1,
                    'fields': {'reasoning': {'status': 'known', 'value': True}},
                    'updated_at': '2026-12-12T12:00:00Z', 'note': 'synthetic concurrent edit',
                    'history': [],
                }
                route.fulfill(status=409, content_type='application/json',
                              body='{"success":false,"error":"revision_conflict","data":{"message":"reload required"}}')
                return
            if request['expected_revision'] != current['revision']:
                route.fulfill(status=409, content_type='application/json',
                              body='{"success":false,"error":"revision_conflict"}')
                return
            updated = {
                'version': 1, 'model': request['model'], 'revision': current['revision'] + 1,
                'fields': request['fields'], 'updated_at': '2026-12-12T12:30:00Z',
                'note': request.get('note', ''), 'history': current.get('history', []),
            }
            if current['revision']:
                updated['history'] = current.get('history', []) + [{
                    'revision': current['revision'], 'updated_at': current.get('updated_at', ''),
                    'note': current.get('note', ''), 'previous': current['fields'],
                }]
            self.override_records[request['model']] = updated
            if self.override_mode == 'commit_then_unknown':
                route.fulfill(status=503, content_type='application/json',
                              body='{"success":false,"error":"outcome_unknown","data":{"message":"reload required"}}')
                return
            if self.override_mode == 'commit_then_hold':
                self.held_override_responses.append((route, updated))
                return
            self.fulfill(route, {'record': updated, 'replica_degraded': False})
            return
        if parsed.path != '/admin/model-catalog':
            return super().route(route)
        query = parse_qs(parsed.query)
        self.calls.append({'path': parsed.path, 'method': route.request.method, 'query': query})
        self.catalog_calls.append(query)
        mode = self.scope_mode if query.get('model') else self.catalog_mode
        if mode == 'hold':
            self.held.append((route, query))
        elif mode == 'error':
            route.fulfill(status=503, content_type='application/json',
                          body='{"success":false,"error":"synthetic_catalog_unavailable"}')
        elif mode == 'malformed':
            self.fulfill(route, {'version': 1, 'items': [{}]})
        else:
            self.fulfill(route, self.payload(query))

    def release(self):
        for route, query in self.held:
            try:
                self.fulfill(route, self.payload(query))
            except Error:
                pass
        self.held.clear()

    def release_override_responses(self):
        for route, record in self.held_override_responses:
            try:
                self.fulfill(route, {'record': record, 'replica_degraded': False})
            except Error:
                pass
        self.held_override_responses.clear()


def cases(runner):
    def ready(page, data):
        expect(page.get_by_role('heading', name='模型资料', exact=True)).to_be_visible()
        expect(page.locator('.model-facts-card')).to_have_count(24)
        card = page.locator('[data-model="model-base-mini"]')
        expect(card).to_contain_text('未知')
        expect(card).not_to_contain_text('USD 0')
        card_heights_before = page.locator('.model-facts-card').evaluate_all('(items) => items.map(item => Math.round(item.getBoundingClientRect().height))')
        card.locator('.model-facts-details-button').click()
        dialog = page.get_by_role('dialog')
        expect(dialog).to_contain_text('转换器思考参数')
        expect(dialog).to_contain_text('静态协议转换目录')
        page.get_by_role('button', name='关闭弹窗', exact=True).click()
        expect(dialog).to_have_count(0)
        card_heights_after = page.locator('.model-facts-card').evaluate_all('(items) => items.map(item => Math.round(item.getBoundingClientRect().height))')
        runner.check(card_heights_before == card_heights_after,
                     'Opening model details must not resize the catalog grid')
        runner.check(all(call.get('model') is None for call in data.catalog_calls),
                     'Opening the directory requested scoped diagnostics')
        summary_heights = page.locator('.model-facts-card-summary').evaluate_all('(items) => items.map(item => item.getBoundingClientRect().height)')
        runner.check(max(summary_heights) <= 380, 'Catalog summaries should stay compact instead of reserving large fixed height')
        card_heights = page.locator('.model-facts-card').evaluate_all('(items) => items.map(item => Math.round(item.getBoundingClientRect().height))')
        runner.check(len(set(card_heights)) == 1, 'Catalog cards should align to one consistent height')
        columns = page.locator('.model-facts-grid').evaluate('(grid) => getComputedStyle(grid).gridTemplateColumns.split(" ").length')
        if page.viewport_size['width'] >= 1200:
            runner.check(columns == 4, 'Desktop catalog should cap at four columns')
        elif page.viewport_size['width'] <= 420:
            runner.check(columns == 1, 'Mobile catalog should collapse to one column')

    runner.case('catalog-desktop', ready, path='/model-catalog')
    runner.case('catalog-mobile-dark', ready, path='/model-catalog', width=390, height=844,
                touch=True, theme='dark')

    def filters(page, data):
        page.get_by_label('能力筛选', exact=True).select_option('tools')
        expect(page.locator('.model-facts-card')).to_have_count(1)
        page.get_by_label('仅零参考 token 价', exact=True).check()
        expect(page.locator('.model-facts-card')).to_have_count(1)
        expect(page.locator('.model-facts-card')).to_contain_text('USD 0')
        runner.check(data.catalog_calls[-1].get('capability') == ['tools']
                     and data.catalog_calls[-1].get('free_only') == ['true'], 'Capability/zero-price filter was not sent')
        page.get_by_label('能力筛选', exact=True).select_option('')
        page.get_by_label('仅零参考 token 价', exact=True).uncheck()
        page.get_by_label('价格状态筛选', exact=True).select_option('stale')
        expect(page.locator('.model-facts-card')).to_have_count(1)
        expect(page.locator('.model-facts-card')).to_contain_text('USD 1e-7（旧值）')

    runner.case('catalog-filters', filters, path='/model-catalog')

    def scoped(page, data):
        result = page.get_by_label('模型可用性检查结果', exact=True)
        expect(result).to_contain_text('令牌准入被阻断')
        expect(page.locator('.model-facts-card')).to_have_count(24)
        page.get_by_label('检查所用令牌', exact=True).select_option('102')
        expect(result).to_contain_text('令牌准入允许')
        page.get_by_label('检查客户端协议', exact=True).select_option('gemini')
        expect(page.get_by_role('link', name='查看完整路由', exact=True)).to_have_attribute('href', '#/routing?client_protocol=gemini&model=model-base&token_id=102')
        page.locator('[data-model="model-base-mini"]').get_by_role('link', name='检查此模型', exact=True).click()
        expect(result).to_contain_text('model-base-mini')
        runner.check(data.catalog_calls[-1].get('model') == ['model-base-mini'], 'Variant observation used a canonical name')

    scoped_path = '/model-catalog?model=model-base&client_protocol=codex&token_id=101'
    runner.case('catalog-scope', scoped, path=scoped_path)

    def retained(page, data):
        expect(page.locator('.model-facts-card')).to_have_count(24)
        data.catalog_mode = 'error'
        page.get_by_role('button', name='刷新模型资料', exact=True).click()
        expect(page.get_by_role('alert')).to_contain_text('保留当前范围的上次结果')
        expect(page.locator('.model-facts-card')).to_have_count(24)
        data.catalog_mode = 'ready'
        page.get_by_role('button', name='重试目录', exact=True).click()
        expect(page.get_by_role('alert')).to_have_count(0)

    runner.case('catalog-list-retention', retained, path='/model-catalog')

    def scope_failure(page, data):
        result = page.get_by_label('模型可用性检查结果', exact=True)
        expect(result).to_contain_text('令牌准入被阻断')
        data.scope_mode = 'error'
        page.get_by_role('button', name='刷新模型资料', exact=True).click()
        expect(page.get_by_role('alert')).to_contain_text('保留上次结果')
        expect(result).to_contain_text('令牌准入被阻断')
        expect(page.locator('.model-facts-card')).to_have_count(24)
        data.scope_mode = 'ready'
        page.get_by_role('button', name='重试检查', exact=True).click()
        expect(page.get_by_role('alert')).to_have_count(0)

    runner.case('catalog-scope-retention', scope_failure, path=scoped_path)

    def late_scope(page, data):
        expect(page.get_by_label('模型可用性检查结果', exact=True)).to_contain_text('model-base')
        data.scope_mode = 'hold'
        page.get_by_role('button', name='刷新模型资料', exact=True).click()
        page.wait_for_function('document.querySelector(".model-facts-results[aria-busy=false]") !== null')
        runner.check(bool(data.held), 'No old scope response was held')
        data.scope_mode = 'ready'
        page.locator('[data-model="model-base-mini"]').get_by_role('link', name='检查此模型', exact=True).click()
        expect(page.get_by_label('模型可用性检查结果', exact=True)).to_contain_text('model-base-mini')
        data.release()
        page.wait_for_load_state('networkidle')
        expect(page.get_by_label('模型可用性检查结果', exact=True)).to_contain_text('model-base-mini')

    runner.case('catalog-late-scope', late_scope, path=scoped_path)

    def malformed(page, data):
        data.catalog_mode = 'malformed'
        page.get_by_role('button', name='刷新模型资料', exact=True).click()
        expect(page.get_by_role('alert')).to_contain_text('模型资料响应不完整')
        expect(page.locator('.model-facts-card')).to_have_count(24)
        data.catalog_mode = 'ready'
        page.get_by_role('button', name='重试目录', exact=True).click()
        expect(page.get_by_role('alert')).to_have_count(0)

    runner.case('catalog-malformed-retention', malformed, path='/model-catalog')

    def first_error(page, data):
        expect(page.get_by_role('alert')).to_contain_text('数据加载失败')
        data.catalog_mode = 'ready'
        page.get_by_role('button', name='重试', exact=True).click()
        expect(page.locator('.model-facts-card')).to_have_count(24)

    runner.case('catalog-initial-error', first_error, path='/model-catalog')

    def paging(page, data):
        expect(page.locator('.model-facts-card')).to_have_count(24)
        page.get_by_role('navigation', name='模型资料分页').get_by_role('button', name='下一页', exact=True).click()
        expect(page.locator('.model-facts-card')).to_have_count(3)
        runner.check(data.catalog_calls[-1].get('offset') == ['24'], 'Catalog offset was not advanced')
        page.get_by_label('搜索模型资料', exact=True).fill('model-base-mini')
        page.get_by_role('button', name='搜索', exact=True).click()
        expect(page.locator('.model-facts-card')).to_have_count(1)
        expect(page.locator('.model-facts-card')).to_contain_text('未知')
        runner.check(data.catalog_calls[-1].get('offset') == ['0'], 'Search did not reset pagination')

    runner.case('catalog-pagination-search', paging, path='/model-catalog')

    def invalid_scope(page, data):
        expect(page.get_by_role('alert')).to_contain_text('令牌 ID 无效')
        expect(page.locator('.model-facts-card')).to_have_count(24)
        runner.check(not any(call.get('model') for call in data.catalog_calls), 'Invalid scope triggered a scoped read')

    runner.case('catalog-invalid-scope', invalid_scope,
                path='/model-catalog?model=model-base&token_id=0')

    def override_conflict_clear(page, data):
        card = page.locator('[data-model="model-base-mini"]')
        data.override_conflict_next = True
        card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        expect(dialog).to_be_visible()
        dialog.get_by_label('工具调用覆盖状态', exact=True).select_option('known')
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog.get_by_role('region', name='核对最新资料')).to_be_visible()
        expect(dialog.get_by_label('模型推理覆盖状态', exact=True)).to_have_value('known')
        expect(dialog.get_by_label('工具调用覆盖状态', exact=True)).to_have_value('known')
        runner.check(len(data.override_writes) == 1 and data.override_writes[0]['expected_revision'] == 0,
                     'Conflict triggered an automatic write retry')
        expect(dialog.get_by_text('Revision 1', exact=False)).to_be_visible()
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog).to_have_count(0)
        expect(card).to_contain_text('人工覆盖 · r2')
        runner.check(len(data.override_writes) == 2 and data.override_writes[1]['expected_revision'] == 1
                     and data.override_writes[1]['fields']['tools'] == {'status': 'known', 'value': True}
                     and data.override_writes[1]['fields']['reasoning'] == {'status': 'known', 'value': True},
                     'Explicit conflict recovery did not preserve the exact draft and refreshed revision')
        card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        dialog.get_by_role('button', name='撤销覆盖并恢复来源', exact=True).click()
        expect(dialog).to_have_count(0)
        expect(card).not_to_contain_text('人工覆盖 · r')
        runner.check(len(data.override_writes) == 3 and data.override_writes[-1]['expected_revision'] == 2
                     and data.override_writes[-1]['fields'] == {}, 'Restore-source action did not use the current revision')

    runner.case('catalog-manual-override-revision', override_conflict_clear, path='/model-catalog')

    def unknown_save_result(page, data):
        card = page.locator('[data-model="model-base"]')
        data.override_mode = 'commit_then_unknown'
        card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        dialog.get_by_label('工具调用覆盖状态', exact=True).select_option('known')
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog).to_contain_text('保存结果暂不确定')
        expect(dialog).to_contain_text('Revision 1')
        expect(dialog.get_by_label('工具调用覆盖状态', exact=True)).to_have_value('known')
        runner.check(len(data.override_writes) == 1, 'Unknown save outcome triggered an automatic replay')
        data.override_mode = ''
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog).to_have_count(0)
        expect(card).to_contain_text('人工覆盖 · r2')
        runner.check(len(data.override_writes) == 2 and data.override_writes[-1]['expected_revision'] == 1,
                     'User-confirmed save did not use the reread revision')

    runner.case('catalog-unknown-save-outcome', unknown_save_result, path='/model-catalog')

    def saving_modal_blocks_dismissal(page, data):
        data.override_mode = 'commit_then_hold'
        card = page.locator('[data-model="model-base"]')
        card.get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        dialog.get_by_label('工具调用覆盖状态', exact=True).select_option('known')
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        expect(dialog.get_by_role('button', name='保存中…', exact=True)).to_be_visible()
        expect(dialog.get_by_role('button', name='关闭弹窗', exact=True)).to_be_disabled()
        expect(dialog.get_by_role('button', name='取消', exact=True)).to_be_disabled()
        page.locator('.modal-layer').click(position={'x': 2, 'y': 2}, force=True)
        page.keyboard.press('Escape')
        expect(dialog).to_be_visible()
        runner.check(len(data.held_override_responses) == 1 and len(data.override_writes) == 1,
                     'Pending save was not held for the close-path check')
        data.release_override_responses()
        expect(dialog).to_have_count(0)
        expect(card).to_contain_text('人工覆盖 · r1')

    runner.case('catalog-saving-modal-protected', saving_modal_blocks_dismissal, path='/model-catalog')

    def editor_mobile_dark(page, data):
        page.locator('[data-model="model-base"]').get_by_role('button', name='编辑人工覆盖', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        expect(dialog).to_be_visible()
        dialog.get_by_label('价格覆盖状态', exact=True).select_option('known')
        dialog.get_by_label('参考价类型', exact=True).select_option('call')
        expect(dialog.get_by_label('输入参考价', exact=True)).to_have_count(0)
        expect(dialog.get_by_label('每次参考价', exact=True)).to_be_visible()
        dialog.get_by_label('参考价类型', exact=True).select_option('token')
        dialog.get_by_label('输入参考价', exact=True).fill('0')
        dialog.get_by_label('输出参考价', exact=True).fill('0.0000001')
        dialog.get_by_role('button', name='添加价格分档', exact=True).click()
        dialog.get_by_label('最大输入 token', exact=True).fill('1024')
        dialog.get_by_label('第 1 档输入价', exact=True).fill('1')
        dialog.get_by_label('第 1 档输出价', exact=True).fill('2')
        dialog.get_by_label('第 1 档缓存读取价', exact=True).fill('0.25')
        expect(dialog.get_by_label('第 1 档缓存读取价', exact=True)).to_have_value('0.25')
        runner.check(not data.override_writes, 'Opening or editing the form issued a write')

    runner.case('catalog-override-editor-mobile-dark', editor_mobile_dark, path='/model-catalog',
                width=390, height=844, touch=True, theme='dark')

    def manual_only_mobile(page, data):
        page.get_by_label('新增人工模型名', exact=True).fill('aaa-manual-only')
        page.get_by_role('button', name='新增人工资料', exact=True).click()
        dialog = page.get_by_role('dialog', name='模型资料人工覆盖')
        expect(dialog).to_be_visible()
        expect(dialog).to_contain_text('Revision 0')
        dialog.get_by_label('工具调用覆盖状态', exact=True).select_option('known')
        dialog.get_by_role('button', name='保存人工覆盖', exact=True).click()
        card = page.locator('[data-model="aaa-manual-only"]')
        expect(card).to_contain_text('人工覆盖 · r1')
        expect(card).to_contain_text('0 / 0')
        expect(card).to_contain_text('已知支持')
        page.get_by_label('来源筛选', exact=True).select_option('manual_override')
        expect(page.locator('.model-facts-card')).to_have_count(1)
        runner.check(len(data.override_writes) == 1 and data.override_writes[0]['model'] == 'aaa-manual-only'
                     and data.override_writes[0]['expected_revision'] == 0,
                     'Manual-only catalog entry changed identity or revision')

    runner.case('catalog-manual-only-mobile-dark', manual_only_mobile, path='/model-catalog', width=390,
                height=844, touch=True, theme='dark')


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
    result = {'pass': False, 'fixture': 'local_synthetic_only'}
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(headless=True, args=['--no-proxy-server', '--disable-background-networking'])
            try:
                base = f'http://127.0.0.1:{server.server_port}'
                runner = Runner(browser, base, output, [], data_factory=CatalogData)
                runner.browser = GuardedBrowser(browser, runner.events, base,
                                                allowed_mutations={('PUT', '/admin/model-catalog/override')})

                def make_data(name):
                    data = CatalogData(name)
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
    result['pass'] = (len(result.get('checks', [])) == 16 and all(item['pass'] for item in result['checks'])
                      and not result.get('unexpected_events') and not result.get('fatal_error') and result['server_closed'])
    (output / 'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(result, ensure_ascii=False))
    raise SystemExit(0 if result['pass'] else 1)


if __name__ == '__main__':
    main()
