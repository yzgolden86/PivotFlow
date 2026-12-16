"""Verify L04 request-quality presentation against built assets and synthetic GETs."""

import argparse
import copy
import json
import re
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from console_history_smoke import HistoryData
from ui_accessibility_smoke import StaticHandler
from ui_refinement_smoke import Runner


EMPTY_PERCENTILES = {'samples': 0, 'p50': None, 'p90': None, 'p95': None}


def latency(success=0, ttfb=0, ttft=0, truncated=False):
    return {
        'sample_limit': 2000, 'truncated': truncated,
        'success_duration': {'samples': success, 'p50': 1.25 if success else None,
                             'p90': 2.5 if success else None, 'p95': 3.0 if success else None},
        'upstream_ttfb': {'samples': ttfb, 'p50': .25 if ttfb else None,
                          'p90': .6 if ttfb else None, 'p95': .8 if ttfb else None},
        'client_ttft': {'samples': ttft, 'p50': .1 if ttft else None,
                        'p90': .3 if ttft else None, 'p95': .4 if ttft else None},
    }


def group(model, protocol, requests, known, first_success, first_failure, recovered,
          final_success, final_errors, final_canceled, upstream_401, upstream_429,
          upstream_timeouts, cache_hits=0, no_upstream=0):
    return {
        'model': model, 'client_protocol': protocol,
        'requests': requests, 'known_requests': known,
        'first_attempt_successes': first_success, 'first_attempt_failures': first_failure,
        'first_attempt_canceled': 0, 'first_attempt_no_upstream': no_upstream,
        'recovered_requests': recovered, 'final_successes': final_success,
        'final_errors': final_errors, 'final_canceled': final_canceled,
        'upstream_401': upstream_401, 'upstream_429': upstream_429,
        'upstream_timeouts': upstream_timeouts, 'cache_hits': cache_hits,
        'no_upstream_requests': no_upstream,
        'latency': latency(final_success, max(0, first_success + first_failure - first_failure),
                           final_success),
    }


READY_GROUPS = [
    group('gpt-quality', 'openai', 4, 4, 2, 1, 1, 3, 1, 0, 2, 1, 1, cache_hits=1, no_upstream=1),
    group('claude-quality', 'anthropic', 2, 2, 1, 1, 0, 1, 1, 0, 0, 0, 0),
]


def ready_payload(model='', client_protocol=''):
    groups = copy.deepcopy(READY_GROUPS)
    if model:
        groups = [item for item in groups if item['model'] == model]
    if client_protocol:
        groups = [item for item in groups if item['client_protocol'] == client_protocol]
    if groups:
        def total(key):
            return sum(item[key] for item in groups)
        payload = {
            'requests': total('requests'),
            'known_requests': total('known_requests'),
            'unknown_requests': sum(max(0, item['requests'] - item['known_requests']) for item in groups),
            'first_attempt_successes': total('first_attempt_successes'),
            'first_attempt_failures': total('first_attempt_failures'),
            'first_attempt_canceled': 0,
            'first_attempt_no_upstream': total('first_attempt_no_upstream'),
            'recovered_requests': total('recovered_requests'),
            'final_successes': total('final_successes'),
            'final_errors': total('final_errors'),
            'final_canceled': total('final_canceled'),
            'upstream_401': total('upstream_401'),
            'upstream_429': total('upstream_429'),
            'upstream_timeouts': total('upstream_timeouts'),
            'cache_hits': total('cache_hits'),
            'no_upstream_requests': total('no_upstream_requests'),
            'latency': latency(
                total('final_successes'),
                sum(item['latency']['upstream_ttfb']['samples'] for item in groups),
                total('final_successes'),
            ),
        }
    else:
        payload = {
            'requests': 0, 'known_requests': 0, 'unknown_requests': 0,
            'first_attempt_successes': 0, 'first_attempt_failures': 0,
            'first_attempt_canceled': 0, 'first_attempt_no_upstream': 0,
            'recovered_requests': 0, 'final_successes': 0, 'final_errors': 0,
            'final_canceled': 0, 'upstream_401': 0, 'upstream_429': 0,
            'upstream_timeouts': 0, 'cache_hits': 0, 'no_upstream_requests': 0,
            'latency': latency(),
        }
    payload.update(groups=groups, group_limit=12, groups_truncated=False)
    return payload


def legacy_payload():
    return {
        'requests': 3, 'known_requests': 0, 'unknown_requests': 3,
        'first_attempt_successes': 0, 'first_attempt_failures': 0,
        'first_attempt_canceled': 0, 'first_attempt_no_upstream': 0,
        'recovered_requests': 0, 'final_successes': 0, 'final_errors': 0,
        'final_canceled': 0, 'upstream_401': 0, 'upstream_429': 0,
        'upstream_timeouts': 0, 'cache_hits': 0, 'no_upstream_requests': 0,
        'latency': latency(),
        'groups': [group('legacy-quality', 'openai', 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)],
        'group_limit': 12, 'groups_truncated': False,
    }


def empty_payload():
    payload = legacy_payload()
    payload.update(requests=0, known_requests=0, unknown_requests=0)
    return payload


class QualityData(HistoryData):
    def __init__(self, case):
        super().__init__(case)
        self.case = case
        self.quality_fail = case == 'l04-quality-error'
        self.quality_calls = []

    def route(self, route):
        parsed = urlsplit(route.request.url)
        path, query = parsed.path, parse_qs(parsed.query)
        if path == '/admin/request-traces/quality':
            self.calls.append({'path': path, 'method': route.request.method, 'query': query})
            self.quality_calls.append(query)
            if self.quality_fail:
                route.fulfill(status=503, content_type='application/json',
                              body='{"success":false,"error":"synthetic_quality_unavailable"}')
                return
            if self.case == 'l04-quality-legacy':
                self.fulfill(route, legacy_payload())
            elif self.case == 'l04-quality-empty':
                self.fulfill(route, empty_payload())
            else:
                self.fulfill(route, ready_payload(query.get('model', [''])[0],
                                                  query.get('client_protocol', [''])[0]))
            return
        super().route(route)


def hash_parts(page):
    return page.evaluate("""() => {
      const parsed = new URL(location.hash.slice(1), location.origin);
      return {path: parsed.pathname, query: Object.fromEntries(parsed.searchParams)};
    }""")


def quality_cases(runner):
    def ready(page, data):
        panel = page.locator('.request-quality-panel')
        expect(panel).to_be_visible()
        expect(panel.locator('.request-quality-heading p')).to_have_text('已知质量 6 / 6')
        expect(panel.locator('.request-quality-metric').filter(has_text='首试成功').locator('strong')).to_have_text('60.0%')
        expect(panel.locator('.request-quality-metric').filter(has_text='故障救回').locator('strong')).to_have_text('1')
        expect(panel.locator('.request-quality-metric').filter(has_text='上游 401 / 429 / 超时').locator('strong')).to_have_text('2 / 1 / 1')
        ttfb = panel.locator('.request-quality-latency-card').filter(has_text='上游 TTFB')
        expect(ttfb).to_contain_text('250ms')
        expect(ttfb).to_contain_text('3 样本')
        expect(panel.locator('.request-quality-groups')).to_contain_text('gpt-quality · OpenAI')
        expect(panel.locator('.request-quality-groups')).to_contain_text('claude-quality · Anthropic')
        runner.check(page.locator('.request-ledger-row').first.is_visible(), 'Quality delayed the request list')

        selected = panel.locator('.request-quality-group-filter').filter(has_text='claude-quality')
        selected.focus()
        expect(selected).to_be_focused()
        selected.press('Enter')
        expect(selected).to_have_attribute('aria-pressed', 'true')
        parsed = hash_parts(page)
        runner.check(parsed['path'] == '/logs', 'Group filter left the request-history route')
        runner.check(parsed['query'].get('range') == 'this_week'
                     and parsed['query'].get('auth_token_id') == '1'
                     and parsed['query'].get('model') == 'claude-quality'
                     and parsed['query'].get('client_protocol') == 'anthropic',
                     f'Group filter did not preserve the exact visible range: {parsed}')
        runner.check(any(call.get('model') == ['claude-quality']
                         and call.get('client_protocol') == ['anthropic']
                         and call.get('range') == ['this_week']
                         and call.get('auth_token_id') == ['1']
                         for call in data.quality_calls),
                     'Quality reload did not request the selected exact group')

        link = panel.get_by_role('link', name=re.compile('同范围上游日志'))
        href = link.get_attribute('href') or ''
        runner.check(href.startswith('#/logs?'), f'Upstream log link is not local: {href}')
        link_parts = page.evaluate("""href => {
          const parsed = new URL(href.slice(1), location.origin);
          return {path: parsed.pathname, query: Object.fromEntries(parsed.searchParams)};
        }""", href)
        runner.check(link_parts['path'] == '/logs'
                     and link_parts['query'].get('view') == 'history'
                     and link_parts['query'].get('range') == 'this_week'
                     and link_parts['query'].get('model') == 'claude-quality'
                     and link_parts['query'].get('auth_token_id') == '1',
                     f'Upstream log link lost the exact scope: {link_parts}')
        link.click()
        expect(page.get_by_role('tab', name='上游日志', exact=True)).to_have_attribute('aria-selected', 'true')
        expect(page.get_by_label('日志时间范围', exact=True)).to_have_value('this_week')
        expect(page.get_by_label('日志模型', exact=True)).to_have_value('claude-quality')
        expect(page.get_by_label('日志访问令牌', exact=True)).to_have_value('1')

    runner.case('l04-quality-ready', ready,
                path='/logs?view=requests&range=this_week&auth_token_id=1')

    def legacy(page, data):
        panel = page.locator('.request-quality-panel')
        expect(panel).to_be_visible()
        expect(panel).to_contain_text('质量样本不足 · 3 条旧记录未分类')
        expect(panel).to_contain_text('旧记录缺少质量标量')
        expect(panel.locator('.request-quality-metric--unknown')).to_contain_text('首试成功')
        expect(panel.locator('.request-quality-metric').filter(has_text='首试成功').locator('strong')).to_have_text('—')
        legacy_row = panel.locator('.request-quality-groups tbody tr').filter(has_text='legacy-quality')
        expect(legacy_row).to_contain_text('0 已知')
        expect(legacy_row.locator('td').nth(1).locator('strong')).to_have_text('—')
        runner.check(panel.get_by_text('100.0%').count() == 0, 'Legacy rows were presented as confirmed 100% health')

    runner.case('l04-quality-legacy', legacy, path='/logs?view=requests')

    def empty(page, data):
        panel = page.locator('.request-quality-panel')
        expect(panel).to_be_visible()
        expect(panel).to_contain_text('当前范围尚无请求样本')
        expect(panel.locator('.request-quality-metric').filter(has_text='首试成功').locator('strong')).to_have_text('—')
        expect(panel.locator('.request-quality-latency-card').filter(has_text='上游 TTFB')).to_contain_text('0 样本')
        runner.check(panel.get_by_text('100.0%').count() == 0, 'No-sample range was presented as confirmed 100% health')

    runner.case('l04-quality-empty', empty, path='/logs?view=requests')

    def independent_error(page, data):
        expect(page.locator('.request-ledger-row').first).to_be_visible()
        panel = page.locator('.request-quality-panel')
        expect(panel).to_be_visible()
        expect(panel).to_contain_text('请求质量读取失败')
        expect(page.get_by_role('button', name='重试请求质量', exact=True)).to_be_visible()
        data.quality_fail = False
        page.get_by_role('button', name='重试请求质量', exact=True).click()
        expect(panel.locator('.request-quality-metric').filter(has_text='首试成功').locator('strong')).to_have_text('60.0%')
        expect(page.locator('.request-ledger-row').first).to_be_visible()

    runner.case('l04-quality-error', independent_error, path='/logs?view=requests')

    def mobile(page, data):
        panel = page.locator('.request-quality-panel')
        expect(panel).to_be_visible()
        expect(panel).to_contain_text('请求质量')
        expect(panel.locator('.request-quality-mobile-toggle')).to_be_visible()
        expect(panel.locator('.request-quality-details')).to_be_hidden()
        box = panel.bounding_box()
        runner.check(box['x'] >= 0 and box['x'] + box['width'] <= page.viewport_size['width'] + 1,
                     'Mobile quality panel exceeds the viewport')
        panel.locator('.request-quality-mobile-toggle').click()
        expect(panel.locator('.request-quality-details')).to_be_visible()
        scroll = panel.locator('.request-quality-group-scroll')
        runner.check(scroll.evaluate('el => el.scrollWidth > el.clientWidth'),
                     'Wide group table does not own its horizontal scroll')
        runner.check(page.evaluate('document.documentElement.scrollWidth <= innerWidth + 1'),
                     'Quality panel causes document-level horizontal overflow on mobile')

    runner.case('l04-quality-mobile', mobile, path='/logs?view=requests',
                width=390, height=844, theme='dark', touch=True)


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
            browser = playwright.chromium.launch(headless=True, args=['--no-proxy-server', '--disable-background-networking'])
            try:
                runner = Runner(browser, f'http://127.0.0.1:{server.server_port}',
                                output, args.case, data_factory=QualityData)
                quality_cases(runner)
                result.update(checks=runner.results, metrics=runner.metrics,
                              unexpected_events=runner.events)
            finally:
                browser.close()
    except Exception as error:
        result['fatal_error'] = f'{type(error).__name__}: {error}'
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
    result['server_closed'] = not thread.is_alive()
    result['pass'] = (bool(result.get('checks'))
                      and all(check['pass'] for check in result['checks'])
                      and not result.get('unexpected_events')
                      and not result.get('fatal_error')
                      and result['server_closed'])
    (output / 'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({'pass': result['pass'], 'checks': len(result.get('checks', [])),
                      'unexpected_events': len(result.get('unexpected_events', [])),
                      'server_closed': result['server_closed'],
                      'fatal_error': result.get('fatal_error', '')}, ensure_ascii=False))
    raise SystemExit(0 if result['pass'] else 1)


if __name__ == '__main__':
    main()
