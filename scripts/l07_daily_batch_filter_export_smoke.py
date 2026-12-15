"""Verify L07 saved filters, redacted export, and inline priority editing.

The built React console is served from local assets. Admin APIs are synthetic,
mutations are limited to the priority endpoint, and no real credentials,
databases, upstream requests, or billing data are used.
"""
import argparse
import json
import re
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from console_history_smoke import CANONICAL, HistoryData
from ui_accessibility_smoke import StaticHandler
from ui_refinement_smoke import Runner


SAVED_FILTER_KEY = 'pivotflow.saved-request-filters.v1'
SEARCH_ONLY_MARKER = 'search-only-marker-not-persisted'
SYNTHETIC_TOKEN_ID = '1'


class L07Data(HistoryData):
    def __init__(self, case):
        super().__init__(case)
        self.case = case
        self.export_requests = []
        self.export_pending = []
        self.priority_writes = []
        self.priority_conflict_returned = False
        for index, channel in enumerate(self.channels):
            channel['revision'] = 41 + index
            channel['priority'] = 10 + index

    def permits_mutation(self, request):
        path = urlsplit(request.url).path
        priority_edit = (
            self.case.startswith('priority-')
            and request.method == 'PATCH'
            and re.fullmatch(r'/admin/channels/\d+/priority', path)
        )
        return bool(priority_edit or super().permits_mutation(request))

    def route(self, route):
        parsed = urlsplit(route.request.url)
        path, query = parsed.path, parse_qs(parsed.query)
        if path == '/admin/request-traces/export':
            self.export_requests.append({'query': query, 'method': route.request.method})
            if self.case == 'export-cancel':
                self.export_pending.append(route)
            else:
                self.fulfill(route, self._export_document(query))
            return
        if path == '/admin/channels' and route.request.method == 'GET':
            self.calls.append({'path': path, 'method': 'GET', 'query': query})
            offset = int(query.get('offset', ['0'])[0])
            limit = int(query.get('limit', ['50'])[0])
            self.fulfill(route, self.channels[offset:offset + limit], len(self.channels))
            return
        if re.fullmatch(r'/admin/channels/\d+/priority', path) and route.request.method == 'PATCH':
            self._update_priority(route, path)
            return
        super().route(route)

    def release_export(self):
        pending, self.export_pending = self.export_pending, []
        for route in pending:
            try:
                route.abort('aborted')
            except Exception:
                pass

    def _export_document(self, query):
        truncated = self.case == 'export-truncated'
        exported = 3 if truncated else 2
        total = 41 if truncated else exported
        rows = [self._export_row(trace) for trace in self.request_traces[:exported]]
        return {
            'version': 1,
            'generated_at': '2026-12-13T10:20:30.123Z',
            'range': query.get('range', ['today'])[0],
            'range_started_at': 1_797_000_000_000,
            'range_ended_at': 1_797_003_600_000,
            'filters': {
                'range': query.get('range', ['today'])[0],
                'outcome': query.get('outcome', [''])[0],
                'upstream_failures_only': query.get('upstream_failures', [''])[0] == '1',
                'model': query.get('model', [''])[0],
                'client_protocol': query.get('client_protocol', [''])[0],
                'search_applied': bool(query.get('search', [''])[0]),
            },
            'exported': exported,
            'total': total,
            'complete': not truncated,
            'truncated': truncated,
            'rows': rows,
        }

    def _export_row(self, trace):
        return {
            'request_id': trace['request_id'],
            'started_at': trace['started_at'],
            'model': trace['model'],
            'actual_model': trace.get('actual_model') or trace['model'],
            'channel_id': trace.get('channel_id') or 102,
            'channel_name': trace.get('channel_name') or '合成导出渠道',
            'client_protocol': trace.get('client_protocol') or 'openai',
            'transport': trace.get('transport') or 'http',
            'is_streaming': bool(trace.get('is_streaming')),
            'final_status': int(trace.get('final_status') or 200),
            'outcome': trace.get('outcome') or 'success',
            'duration': float(trace.get('duration') or 0.25),
            'wait_duration': float(trace.get('wait_duration') or 0),
            'attempt_count': int(trace.get('attempt_count') or 1),
            'upstream_attempt_count': int(trace.get('upstream_attempt_count') or 1),
            'upstream_success_count': int(trace.get('upstream_success_count') or 1),
            'timeline_truncated': bool(trace.get('truncated')),
            'cache_status': trace.get('cache_status') or 'miss',
            'cache_reason': trace.get('cache_reason') or '',
        }

    def _update_priority(self, route, path):
        channel_id = int(path.split('/')[3])
        payload = route.request.post_data_json
        channel = next((item for item in self.channels if item['id'] == channel_id), self.channels[0])
        current_revision = int(channel.get('revision') or 0)
        write = {
            'channel_id': channel_id,
            'priority': payload.get('priority'),
            'expected_revision': payload.get('expected_revision'),
            'current_revision': current_revision,
        }
        self.priority_writes.append(write)
        if self.case == 'priority-conflict' and not self.priority_conflict_returned:
            self.priority_conflict_returned = True
            channel['revision'] = current_revision + 1
            route.fulfill(
                status=409,
                content_type='application/json',
                body=json.dumps({
                    'success': False,
                    'error': '渠道配置已在其他窗口更新；当前草稿未保存，请重新核对最新版本',
                    'data': {
                        'current_revision': channel['revision'],
                        'changed_fields': ['routing'],
                    },
                }, ensure_ascii=False),
            )
            return
        if payload.get('expected_revision') != current_revision:
            route.fulfill(
                status=409,
                content_type='application/json',
                body=json.dumps({
                    'success': False,
                    'error': 'synthetic priority revision mismatch',
                    'data': {
                        'current_revision': current_revision,
                        'changed_fields': ['routing'],
                    },
                }, ensure_ascii=False),
            )
            return
        channel['priority'] = int(payload['priority'])
        channel['revision'] = current_revision + 1
        self.fulfill(route, channel)


def wait_for(page, predicate, message, timeout=5):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        page.evaluate('() => new Promise(resolve => requestAnimationFrame(resolve))')
    raise AssertionError(message)


def structured_storage(page):
    raw = page.evaluate(f"localStorage.getItem({json.dumps(SAVED_FILTER_KEY)})")
    assert raw, 'Saved-filter storage was not written'
    return json.loads(raw)


def hash_scope(page):
    raw = page.evaluate('() => location.hash.slice(1)')
    parsed = urlsplit(raw)
    return parsed.path, parse_qs(parsed.query)


def l07_cases(runner):
    def saved_filters(page, data):
        page.goto(
            f'{runner.base}/web/console/#/logs?view=requests&range=this_month&outcome=error'
            f'&upstream_failures=1&auth_token_id={SYNTHETIC_TOKEN_ID}&model={CANONICAL}'
            f'&search={SEARCH_ONLY_MARKER}&page=2',
            wait_until='domcontentloaded',
        )
        expect(page.locator('.request-filter-bar')).to_be_visible()

        trigger = page.locator('.saved-filter-trigger')
        expect(trigger).to_contain_text('已保存筛选')
        trigger.click()
        menu = page.get_by_label('已保存的请求筛选', exact=True)
        expect(menu).to_be_visible()
        menu.get_by_role('textbox', name='名称', exact=True).fill('L07 本月失败排查')
        menu.get_by_role('button', name='保存当前', exact=True).click()
        expect(menu).to_contain_text('已保存“L07 本月失败排查”')

        stored = structured_storage(page)
        assert stored['version'] == 1 and len(stored['filters']) == 1, 'Saved filter envelope changed unexpectedly'
        saved = stored['filters'][0]
        assert saved['range'] == 'this_month' and saved['outcome'] == 'error', 'Saved filter lost the selected scope'
        assert saved['upstreamFailuresOnly'] is True and saved['authTokenId'] == '1', 'Saved filter lost safe structured fields'
        assert saved['model'] == CANONICAL, 'Saved filter lost the exact model'
        storage_text = json.dumps(stored, ensure_ascii=False)
        assert SEARCH_ONLY_MARKER not in storage_text, 'Saved filter persisted the free-text search'
        assert 'page' not in saved and 'search' not in saved, 'Saved filter persisted URL-only state'

        page.goto(f'{runner.base}/web/console/#/logs?view=requests&range=today', wait_until='domcontentloaded')
        page.reload(wait_until='domcontentloaded')
        expect(page.locator('.request-filter-bar')).to_be_visible()
        trigger = page.locator('.saved-filter-trigger')
        expect(trigger).to_contain_text('已保存筛选 1')
        trigger.click()
        menu = page.get_by_label('已保存的请求筛选', exact=True)
        expect(menu).to_be_visible()
        runner.metrics.setdefault('saved_menu_after_reload', menu.inner_text())
        menu.locator('.saved-filter-apply').filter(has_text='L07 本月失败排查').click()
        wait_for(page, lambda: hash_scope(page)[0] == '/logs', 'Applying a saved filter left the request-history route')
        _, query = hash_scope(page)
        assert query.get('range') == ['this_month'], f'Applied filter did not restore range: {query}'
        assert query.get('outcome') == ['error'], f'Applied filter did not restore outcome: {query}'
        assert query.get('upstream_failures') == ['1'], f'Applied filter did not restore failed attempts: {query}'
        assert query.get('auth_token_id') == ['1'], f'Applied filter did not restore token scope: {query}'
        assert query.get('model') == [CANONICAL], f'Applied filter did not restore model: {query}'
        assert 'search' not in query and 'page' not in query, f'Applied filter restored search or page state: {query}'
        expect(page.get_by_role('textbox', name='搜索完整请求', exact=True)).to_have_value('')

        trigger = page.locator('.saved-filter-trigger')
        trigger.click()
        menu = page.get_by_label('已保存的请求筛选', exact=True)
        menu.get_by_role('button', name='删除已保存筛选 L07 本月失败排查', exact=True).click()
        expect(menu.locator('.saved-filter-empty')).to_be_visible()
        assert structured_storage(page)['filters'] == [], 'Deleting a saved filter did not persist the empty list'
        expect(page.locator('.saved-filter-trigger')).not_to_contain_text('已保存筛选 1')
    runner.case(
        'saved-filters',
        saved_filters,
        path='/logs?view=requests&range=today',
        wait_until='domcontentloaded',
    )

    def complete_export(page, data):
        downloads = []
        page.on('download', lambda download: downloads.append(download))
        expect(page.locator('.request-filter-bar')).to_be_visible()
        with page.expect_download() as event:
            page.get_by_role('button', name='导出脱敏日志', exact=True).click()
        download = event.value
        assert download.suggested_filename == 'pivotflow-request-traces-20261213T102030Z.json', download.suggested_filename
        document = json.loads(Path(download.path()).read_text(encoding='utf-8'))
        assert document['exported'] == 2 and document['total'] == 2 and document['complete'] is True, document
        assert len(document['rows']) == 2, 'Downloaded complete export omitted rows'
        assert 'auth_token_id' not in document['rows'][0], 'Export leaked auth-token ownership'
        assert 'endpoint' not in document['rows'][0] and 'key_index' not in document['rows'][0], 'Export leaked routing secrets'
        expect(page.locator('.request-export-notice')).to_contain_text('已导出 2/2 条')
        expect(page.locator('.request-export-notice')).to_contain_text('完整结果')
        request = data.export_requests[-1]
        query = request['query']
        assert request['method'] == 'GET'
        assert query.get('range') == ['this_month'] and query.get('outcome') == ['error'], query
        assert query.get('upstream_failures') == ['1'] and query.get('auth_token_id') == ['1'], query
        assert 'limit' not in query and 'offset' not in query, 'Export asked for one paginated page'
        assert len(downloads) == 1, 'Complete export created multiple downloads'
    runner.case(
        'export-complete',
        complete_export,
        path='/logs?view=requests&range=this_month&outcome=error&upstream_failures=1&auth_token_id=1',
        wait_until='domcontentloaded',
    )

    def truncated_export(page, data):
        expect(page.locator('.request-filter-bar')).to_be_visible()
        with page.expect_download() as event:
            page.get_by_role('button', name='导出脱敏日志', exact=True).click()
        download = event.value
        document = json.loads(Path(download.path()).read_text(encoding='utf-8'))
        assert document['exported'] == 3 and document['total'] == 41, document
        assert document['complete'] is False and document['truncated'] is True, document
        expect(page.locator('.request-export-notice')).to_contain_text('已导出 3/41 条')
        expect(page.locator('.request-export-notice')).to_contain_text('不是完整结果')
    runner.case(
        'export-truncated',
        truncated_export,
        path='/logs?view=requests&range=this_month',
        wait_until='domcontentloaded',
    )

    def cancelled_export(page, data):
        downloads = []
        page.on('download', lambda download: downloads.append(download))
        expect(page.locator('.request-filter-bar')).to_be_visible()
        page.get_by_role('button', name='导出脱敏日志', exact=True).click()
        wait_for(page, lambda: bool(data.export_pending), 'Export request was not actually held')
        cancel = page.get_by_role('button', name='取消导出', exact=True)
        expect(cancel).to_be_visible()
        cancel.click()
        expect(page.locator('.request-export-notice')).to_contain_text('已取消导出，未创建文件')
        expect(page.get_by_role('button', name='导出脱敏日志', exact=True)).to_be_enabled()
        page.wait_for_timeout(150)
        assert downloads == [], 'Cancelled export still created a download'
        data.release_export()
    runner.case(
        'export-cancel',
        cancelled_export,
        path='/logs?view=requests&range=today',
        wait_until='domcontentloaded',
    )

    def priority_success(page, data):
        row = page.locator('.channel-row').first
        expect(row).to_be_visible()
        trigger = row.locator('.channel-priority-value')
        expect(trigger).to_have_attribute('aria-label', re.compile(r'当前 10$'))
        trigger.click()
        editor = row.locator('.channel-priority-editor')
        field = editor.locator('input')
        expect(field).to_be_visible()
        field.fill('25')
        editor.get_by_role('button', name='保存优先级', exact=True).click()
        expect(row.locator('.channel-priority-value')).to_have_attribute('aria-label', re.compile(r'当前 25$'))
        expect(page.locator('.operation-notice')).to_contain_text('优先级为 25')
        assert len(data.priority_writes) == 1, data.priority_writes
        assert data.priority_writes[0]['priority'] == 25, data.priority_writes[0]
        assert data.priority_writes[0]['expected_revision'] == 41, data.priority_writes[0]
    runner.case('priority-success', priority_success, path='/channels', wait_until='domcontentloaded')

    def priority_conflict(page, data):
        row = page.locator('.channel-row').first
        expect(row).to_be_visible()
        row.locator('.channel-priority-value').click()
        editor = row.locator('.channel-priority-editor')
        field = editor.locator('input')
        field.fill('77')
        editor.get_by_role('button', name='保存优先级', exact=True).click()
        expect(editor.get_by_role('alert')).to_contain_text('当前优先级草稿仍保留')
        expect(editor.get_by_role('alert')).to_contain_text('当前 revision 42')
        expect(field).to_have_value('77')
        retry = editor.get_by_role('button', name='采用最新 revision 并重试', exact=True)
        expect(retry).to_be_visible()
        field.fill('78')
        expect(retry).to_be_visible()
        expect(field).to_have_value('78')
        field.fill('77')
        retry.click()
        expect(row.locator('.channel-priority-value')).to_have_attribute('aria-label', re.compile(r'当前 77$'))
        assert len(data.priority_writes) == 2, data.priority_writes
        assert data.priority_writes[0]['expected_revision'] == 41, data.priority_writes
        assert data.priority_writes[1]['expected_revision'] == 42, data.priority_writes
        assert data.priority_writes[1]['priority'] == 77, data.priority_writes
    runner.case('priority-conflict', priority_conflict, path='/channels', wait_until='domcontentloaded')

    def mobile_saved_filters(page, data):
        expect(page.locator('.request-filter-bar')).to_be_visible()
        page.locator('.saved-filter-trigger').click()
        menu = page.get_by_label('已保存的请求筛选', exact=True)
        expect(menu).to_be_visible()
        box = menu.bounding_box()
        runner.check(box and box['x'] >= -1 and box['x'] + box['width'] <= page.viewport_size['width'] + 1,
                     f'Saved-filter menu overflows a 390px viewport: {box}')
        menu.get_by_role('textbox', name='名称', exact=True).fill('移动端待排查')
        menu.get_by_role('button', name='保存当前', exact=True).click()
        expect(menu).to_contain_text('已保存“移动端待排查”')
        page.locator('.saved-filter-trigger').click()
        export = page.get_by_role('button', name='导出脱敏日志', exact=True)
        expect(export).to_be_visible()
        runner.check(export.bounding_box()['x'] >= 0 and export.bounding_box()['x'] + export.bounding_box()['width'] <= 391,
                     'Export action overflows a 390px viewport')
    runner.case(
        'saved-filters-mobile',
        mobile_saved_filters,
        path='/logs?view=requests&range=today',
        width=390,
        height=844,
        theme='dark',
        touch=True,
        wait_until='domcontentloaded',
    )

    def mobile_priority(page, data):
        row = page.locator('.channel-row').first
        expect(row).to_be_visible()
        trigger = row.locator('.channel-priority-value')
        runner.metrics.setdefault('priority_mobile_geometry', row.locator('.channel-routing').evaluate('''element => {
          const style = getComputedStyle(element), value = element.querySelector('.channel-priority-value');
          const box = element.getBoundingClientRect(), valueBox = value?.getBoundingClientRect();
          return {display: style.display, visibility: style.visibility, box: {x: box.x, width: box.width, height: box.height},
            valueDisplay: value ? getComputedStyle(value).display : null,
            valueBox: valueBox ? {x: valueBox.x, width: valueBox.width, height: valueBox.height} : null};
        }'''))
        trigger.focus()
        page.keyboard.press('Enter')
        editor = row.locator('.channel-priority-editor')
        expect(editor.locator('input')).to_be_visible()
        box = editor.bounding_box()
        runner.check(box and box['x'] >= -1 and box['x'] + box['width'] <= page.viewport_size['width'] + 1,
                     f'Inline priority editor overflows a 390px viewport: {box}')
        page.keyboard.press('Escape')
        expect(editor).to_have_count(0)
        expect(trigger).to_be_visible()
    runner.case(
        'priority-mobile',
        mobile_priority,
        path='/channels',
        width=390,
        height=844,
        theme='dark',
        touch=True,
        wait_until='domcontentloaded',
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--case', action='append', default=[])
    args = parser.parse_args()
    root, output = args.root.resolve(), args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer(('127.0.0.1', 0), partial(StaticHandler, root=root))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    result = {'pass': False, 'server_closed': False}
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(
                headless=True,
                args=['--no-proxy-server', '--disable-background-networking'],
            )
            try:
                runner = Runner(
                    browser,
                    f'http://127.0.0.1:{server.server_port}',
                    output,
                    args.case,
                    data_factory=L07Data,
                )
                l07_cases(runner)
                result.update(checks=runner.results, metrics=runner.metrics, unexpected_events=runner.events)
            finally:
                browser.close()
    except Exception as error:
        result['fatal_error'] = f'{type(error).__name__}: {error}'
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
    result['server_closed'] = not thread.is_alive()
    result['pass'] = (
        bool(result.get('checks'))
        and all(check['pass'] for check in result['checks'])
        and not result.get('unexpected_events')
        and not result.get('fatal_error')
        and result['server_closed']
    )
    (output / 'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({
        'pass': result['pass'],
        'checks': len(result.get('checks', [])),
        'failed': [check['case'] for check in result.get('checks', []) if not check['pass']],
        'unexpected_events': len(result.get('unexpected_events', [])),
        'server_closed': result['server_closed'],
        'fatal_error': result.get('fatal_error', ''),
    }, ensure_ascii=False))
    raise SystemExit(0 if result['pass'] else 1)


if __name__ == '__main__':
    main()
