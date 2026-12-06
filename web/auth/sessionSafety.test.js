const { test } = require('node:test');
const assert = require('node:assert/strict');
const Auth = require('./session.js');

test('unavailable storage can be checked and cleared without throwing', () => {
  const blocked = { getItem() { throw new Error('blocked'); }, removeItem() { throw new Error('blocked'); } };
  assert.equal(Auth.hasUsableSession(blocked), false);
  assert.doesNotThrow(() => Auth.clearSession(blocked));
  assert.equal(Auth.hasUsableSession(null), false);
});

test('failed session persistence rolls back a partially stored token', () => {
  const values = new Map();
  const target = {
    getItem: key => values.get(key) || null,
    removeItem: key => values.delete(key),
    setItem(key, value) {
      if (key === Auth.EXPIRY_KEY) throw new Error('quota');
      values.set(key, value);
    },
  };
  let saved;
  assert.doesNotThrow(() => { saved = Auth.storeAdminSession(target, { token: 'synthetic-session', expiresIn: 60 }); });
  assert.equal(saved, false);
  assert.equal(values.has(Auth.TOKEN_KEY), false);
});

test('session check rejects malformed expiry instead of trusting missing validation', () => {
  for (const expiry of ['NaN', 'Infinity', '-1']) {
    const values = { pivotflow_token: 'synthetic-session', pivotflow_token_expiry: expiry };
    assert.equal(Auth.hasUsableSession({ getItem: key => values[key] || null }), false);
  }
});
