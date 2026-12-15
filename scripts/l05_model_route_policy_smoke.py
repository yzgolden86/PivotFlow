"""Exercise the built L05 routing-policy panel with isolated synthetic APIs."""

import argparse
import copy
import json
import time
from functools import partial
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import parse_qs, urlencode, urlsplit

from playwright.sync_api import expect, sync_playwright

import docs_screenshots as fixtures
from model_routes_smoke import MODEL, ModelRoutesData, ModelRoutesRunner, build_diagnostic, screenshot
from ui_accessibility_smoke import ROOT, StaticHandler


def initial_policy():
    return {
        'model': MODEL,
        'mode': 'enabled',
        'preset': 'manual',
        'min_samples': 20,
        'hysteresis_percent': 10,
        'weights': [{'channel_id': 201, 'multiplier': 20}],
    }


class L05Data(ModelRoutesData):
    def __init__(self, policy=None, conflict_once=False):
        super().__init__()
        self.route_policy = copy.deepcopy(policy)
        self.conflict_once = conflict_once
        self.conflict_revision = ''
        self.allowed_mutation_paths = {'/admin/routing/policy'}

    def fulfil_conflict(self, route):
        route.fulfill(
            status=409,
            content_type='application/json',
            body=json.dumps({
                'success': False,
                'data': {'current_revision': self.policy_revision()},
                'error': 'model_route_policy_revision_conflict',
            }, ensure_ascii=False),
        )

    def fulfil_policy(self, route, requested):
        self.fulfill(route, self.policy_view(requested))

    def handle_mutation(self, route):
        parsed = urlsplit(route.request.url)
        query = parse_qs(parsed.query)
        self.calls.append({
            'path': parsed.path,
            'method': route.request.method,
            'query': query,
            'url': route.request.url,
        })
        if route.request.method == 'PUT':
            payload = route.request.post_data_json or {}
            self.policy_writes.append(payload)
            if self.conflict_once:
                self.conflict_once = False
                self.route_policy = {
                    'model': MODEL,
                    'mode': 'shadow',
                    'preset': 'balanced',
                    'min_samples': 20,
                    'hysteresis_percent': 10,
                    'weights': [],
                }
                self.conflict_revision = self.policy_revision()
                self.fulfil_conflict(route)
                return True
            self.route_policy = {
                'model': MODEL,
                'mode': payload['mode'],
                'preset': payload['preset'],
                'min_samples': payload['min_samples'],
                'hysteresis_percent': payload['hysteresis_percent'],
                'weights': copy.deepcopy(payload.get('weights', [])),
            }
            self.fulfil_policy(route, payload['model'])
            return True
        if route.request.method == 'DELETE':
            expected = query.get('expected_revision', [''])[0]
            if expected != self.policy_revision():
                self.fulfil_conflict(route)
                return True
            self.route_policy = None
            self.fulfil_policy(route, query.get('model', [''])[0])
            return True
        return False

    def route(self, route):
        if self.handle_mutation(route):
            return
        super().route(route)

    def fulfill_diagnostic(self, route, marker=''):
        parsed = urlsplit(route.request.url)
        query = parse_qs(parsed.query)
        model = query.get('model', [''])[0]
        protocol = query.get('client_protocol', ['openai'])[0]
        token_id = query.get('token_id', [''])[0]
        offset = int(query.get('offset', ['0'])[0])
        limit = int(query.get('limit', ['20'])[0])
        payload = build_diagnostic(
            model, protocol, token_id, offset, limit, marker, self.diagnostic_channel_count,
        )
        policy = self.route_policy
        if policy and self.policy_canonical(model) == MODEL:
            applied = policy['mode'] == 'enabled'
            payload['policy']['model_group_policy'] = {
                'configured': True,
                'model': MODEL,
                'mode': policy['mode'],
                'preset': policy['preset'],
                'min_samples': policy['min_samples'],
                'hysteresis_percent': policy['hysteresis_percent'],
                'status': 'enabled_applied' if applied else 'shadow_ready',
                'applied_to_requests': applied,
                'summary': [
                    f"组策略：{'已启用' if applied else '影子对照'} · {policy['preset']}；"
                    f"样本门槛 {policy['min_samples']}，迟滞 {policy['hysteresis_percent']}%。",
                    '仅改变同层平滑轮询权重；优先级、冷却、令牌和失败转移保持不变。',
                ],
            }
            weights = {item['channel_id']: item['multiplier'] for item in policy.get('weights', [])}
            for channel in payload['channels']:
                if not channel['candidate']:
                    continue
                multiplier = weights.get(channel['channel_id'], 1)
                baseline = channel['routing_weight']
                channel['policy_experiment'] = {
                    'configured': True,
                    'mode': policy['mode'],
                    'preset': policy['preset'],
                    'status': 'manual' if multiplier != 1 else 'baseline',
                    'reason': '使用该渠道的人工倍率；基础 Key 容量仍保留。',
                    'baseline_weight': baseline,
                    'weight_multiplier': multiplier,
                    'effective_weight': baseline * multiplier,
                    'baseline_share': 0.25,
                    'effective_share': 0.5 if multiplier != 1 else 0.25,
                    'health_sample_count': channel['health_sample_count'],
                    'ttfb_sample_count': channel['ttfb_sample_count'],
                    'average_ttfb_seconds': channel['average_ttfb_seconds'],
                    'hysteresis_applied': False,
                }
        self.fulfill(route, payload)


def policy_scope():
    return '/routing?' + urlencode({'model': MODEL, 'client_protocol': 'openai'})


def cases(runner):
    def conflict_keeps_draft(page, data):
        panel = page.get_by_role('region', name='组路由实验')
        expect(panel).to_contain_text('跟随全局路由策略')
        panel.get_by_role('button', name='新建实验', exact=True).click()
        panel.get_by_label('策略生效模式', exact=True).select_option('enabled')
        panel.get_by_label('策略预设', exact=True).select_option('manual')
        panel.get_by_label('策略样本门槛', exact=True).fill('35')
        panel.get_by_label('策略迟滞阈值', exact=True).fill('12.5')
        weight = panel.get_by_label('合成路由渠道 201 人工倍率', exact=True)
        weight.fill('20')
        screenshot(runner, page, 'l05-desktop-editing')
        panel.get_by_role('button', name='保存组策略', exact=True).click()
        expect(panel).to_contain_text('当前草稿已保留')
        expect(panel).to_contain_text('当前 revision')
        runner.check(
            panel.get_by_label('策略生效模式', exact=True).input_value() == 'enabled',
            'Conflict reset the selected mode instead of retaining the draft',
        )
        runner.check(
            panel.get_by_label('策略预设', exact=True).input_value() == 'manual',
            'Conflict reset the selected preset instead of retaining the draft',
        )
        runner.check(
            panel.get_by_label('策略样本门槛', exact=True).input_value() == '35',
            'Conflict reset the sample threshold instead of retaining the draft',
        )
        runner.check(
            panel.get_by_label('策略迟滞阈值', exact=True).input_value() == '12.5',
            'Conflict reset the hysteresis instead of retaining the draft',
        )
        runner.check(
            panel.get_by_label('合成路由渠道 201 人工倍率', exact=True).input_value() == '20',
            'Conflict reset the manual multiplier instead of retaining the draft',
        )
        panel.get_by_role('button', name='保存组策略', exact=True).click()
        expect(panel).to_contain_text('组策略已启用并热生效')
        runner.check(len(data.policy_writes) == 2, 'Conflict recovery did not issue exactly one explicit retry')
        runner.check(
            data.policy_writes[1]['expected_revision'] == data.conflict_revision,
            'Explicit retry did not use the revision refreshed after conflict',
        )
        saved_weight = next(
            (item['multiplier'] for item in data.route_policy['weights'] if item['channel_id'] == 201),
            None,
        )
        runner.check(saved_weight == 20, 'Saved manual channel multiplier did not reach the API payload')
        expect(panel).to_contain_text('已启用 · 人工倍率')
        runner.record(
            'conflict-draft',
            policy_writes=len(data.policy_writes),
            refreshed_revision=data.conflict_revision,
            retained_weight=saved_weight,
        )

    runner.data_factory = lambda: L05Data(conflict_once=True)
    runner.case('l05-conflict-retains-draft-and-retries-explicitly', conflict_keeps_draft, path=policy_scope())

    def restore_global(page, data):
        panel = page.get_by_role('region', name='组路由实验')
        expect(panel).to_contain_text('已启用 · 人工倍率')
        expect(panel).to_contain_text('20×')
        page.once('dialog', lambda dialog: dialog.accept())
        panel.get_by_role('button', name='恢复全局策略', exact=True).click()
        expect(panel).to_contain_text('已删除该模型组的实验策略')
        expect(panel).to_contain_text('跟随全局路由策略')
        runner.check(data.route_policy is None, 'Restoring global policy did not delete the synthetic saved policy')
        runner.record('restore-global', policy_reads=data.policy_reads, policy_writes=len(data.policy_writes))

    runner.data_factory = lambda: L05Data(policy=initial_policy())
    runner.case('l05-restore-global-policy', restore_global, path=policy_scope())

    def mobile_layout(page, data):
        panel = page.get_by_role('region', name='组路由实验')
        panel.get_by_role('button', name='新建实验', exact=True).click()
        panel.get_by_label('策略预设', exact=True).select_option('manual')
        expect(panel.get_by_label('合成路由渠道 201 人工倍率', exact=True)).to_be_visible()
        runner.check(
            page.evaluate('document.documentElement.scrollWidth <= innerWidth + 1'),
            'L05 mobile editor causes document-level horizontal overflow',
        )
        runner.check(
            panel.evaluate('(element) => element.scrollWidth <= element.clientWidth + 1'),
            'L05 mobile policy panel overflows horizontally',
        )
        page.locator('.model-route-policy-form-actions').scroll_into_view_if_needed()
        panel.get_by_role('button', name='保存组策略', exact=True).focus()
        expect(panel.get_by_role('button', name='保存组策略', exact=True)).to_be_focused()
        screenshot(runner, page, 'l05-mobile-editing')
        runner.record('mobile-layout', width=390, height=844, overflow=False)

    runner.data_factory = lambda: L05Data()
    runner.case('l05-mobile-no-horizontal-overflow', mobile_layout, path=policy_scope(), width=390, height=844)


def parse_args():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=ROOT)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--case', action='append', default=[])
    return parser.parse_args()


def main():
    args = parse_args()
    root = args.root.resolve()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    server = ThreadingHTTPServer(('127.0.0.1', 0), partial(StaticHandler, root=root))
    server.daemon_threads = True
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    runner = None
    fatal_error = ''
    try:
        with sync_playwright() as playwright:
            browser = playwright.chromium.launch(
                headless=True,
                args=['--no-proxy-server', '--disable-background-networking'],
            )
            try:
                base = f'http://127.0.0.1:{server.server_port}'
                runner = ModelRoutesRunner(browser, base, output, root, args.case)
                cases(runner)
            finally:
                browser.close()
    except Exception as error:
        fatal_error = f'{type(error).__name__}: {error}'
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)

    checks = runner.results if runner else []
    events = runner.events if runner else []
    server_closed = not thread.is_alive()
    result = {
        'pass': bool(checks) and all(item['pass'] for item in checks) and not events
                and server_closed and not fatal_error,
        'checks': checks,
        'evidence': runner.evidence if runner else [],
        'unexpected_events': events,
        'server_closed': server_closed,
        'fatal_error': fatal_error,
    }
    (output / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n',
        encoding='utf-8',
    )
    print(json.dumps({
        'pass': result['pass'],
        'passed': sum(item['pass'] for item in checks),
        'total': len(checks),
        'events': len(events),
        'server_closed': server_closed,
        'result': str(output / 'result.json'),
    }, ensure_ascii=False))
    for item in checks:
        if not item['pass']:
            print(item['name'] + ': ' + item['error'].splitlines()[0])
    if fatal_error:
        print(fatal_error)
    return 0 if result['pass'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
