const { test } = require('node:test');
const assert = require('node:assert/strict');
const { requestLogin } = require('./loginRequest.js');

for (const [status, kind] of [[401, 'password'], [403, 'origin'], [502, 'service'], [503, 'service'], [400, 'service']]) {
  test(`HTTP ${status} has category ${kind} without automatically replaying a password`, async () => {
    let calls = 0;
    await assert.rejects(requestLogin('synthetic-password', { fetch: async () => { calls++; return new Response('not JSON', { status }); } }), error => error.kind === kind);
    assert.equal(calls, 1);
  });
}

for (const value of ['not JSON', '{"success":true,"data":{}}', '{"success":true,"data":{"token":"synthetic-session","expiresIn":60,"role":"api_token"}}']) {
  test('malformed successful login response is recoverable and never treated as a password error', async () => {
    await assert.rejects(requestLogin('synthetic-password', { fetch: async () => new Response(value) }), error => error.kind === 'format');
  });
}

test('network failure is distinct from rejected credentials', async () => {
  await assert.rejects(requestLogin('synthetic-password', { fetch: async () => { throw new TypeError('offline'); } }), error => error.kind === 'network');
});

test('429 consumes structured lockout and bounds invalid values', async () => {
  for (const [value, expected] of [[2, 2], [1.1, 2], [Infinity, 0], [-1, 0], [1000000, 86400]]) {
    await assert.rejects(requestLogin('synthetic-password', {
      fetch: async () => Response.json({ data: { lockout_seconds: value } }, { status: 429 }),
    }), error => error.kind === 'locked' && error.retryAfter === expected);
  }
});

test('429 with non-JSON body can use Retry-After', async () => {
  await assert.rejects(requestLogin('synthetic-password', { fetch: async () => new Response('limited', { status: 429, headers: { 'Retry-After': '5' } }) }), error => error.kind === 'locked' && error.retryAfter === 5);
});

for (const phase of ['headers', 'body']) {
  test(`deadline bounds ${phase} even if transport ignores AbortSignal`, async () => {
    let signal;
    const transport = async (_url, options) => {
      signal = options.signal;
      if (phase === 'headers') return new Promise(() => {});
      return { status: 200, ok: true, json: () => new Promise(() => {}) };
    };
    await assert.rejects(requestLogin('synthetic-password', { fetch: transport, timeoutMs: 10 }), error => error.kind === 'timeout');
    assert.equal(signal.aborted, true);
  });
}

test('successful login posts once with no credentials in URL and returns a valid admin session', async () => {
  let calls = 0;
  const data = { token: 'synthetic-session', expiresIn: 60, role: 'admin' };
  const result = await requestLogin('synthetic-password', { fetch: async (url, options) => {
    calls++;
    assert.equal(url, '/login');
    assert.equal(options.method, 'POST');
    assert.equal(options.redirect, 'error');
    assert.equal(options.credentials, 'omit');
    assert.deepEqual(JSON.parse(options.body), { mode: 'admin', password: 'synthetic-password' });
    return Response.json({ success: true, data });
  } });
  assert.deepEqual(result, data);
  assert.equal(calls, 1);
});

test('origin rejection explains the source boundary instead of blaming the entered credential', async () => {
  await assert.rejects(requestLogin('synthetic-input', { fetch:async()=>new Response('source rejected',{status:403}) }), error=>error.kind==='origin' && /来源|Origin/.test(error.message) && !error.message.includes('密码错误'));
});
