(function (root, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  if (root) root.PivotFlowAuth = api;
})(typeof window !== 'undefined' ? window : globalThis, function () {
  const TOKEN_KEY = 'pivotflow_token';
  const EXPIRY_KEY = 'pivotflow_token_expiry';
  const ROLE_KEY = 'pivotflow_web_role';
  const CONSOLE_PATH = '/web/console/';

  function getStorage(getter) {
    try { return getter(); } catch (_) { return null; }
  }

  function clearSession(storage) {
    if (!storage) return false;
    let cleared = true;
    [TOKEN_KEY, EXPIRY_KEY, ROLE_KEY, 'pivotflow_api_token'].forEach(function (key) {
      try { storage.removeItem(key); } catch (_) { cleared = false; }
    });
    return cleared;
  }

  function storeAdminSession(storage, data, now = Date.now()) {
    clearSession(storage);
    try {
      if (!storage || typeof data.token !== 'string' || !data.token || !Number.isFinite(Number(data.expiresIn)) || Number(data.expiresIn) <= 0) return false;
      // Publish the token last, after its expiry and role have been persisted.
      storage.setItem(EXPIRY_KEY, String(now + Number(data.expiresIn) * 1000));
      storage.setItem(ROLE_KEY, 'admin');
      storage.setItem(TOKEN_KEY, data.token);
      return true;
    } catch (_) {
      clearSession(storage);
      return false;
    }
  }

  function hasUsableSession(storage, now = Date.now()) {
    try {
      const token = storage.getItem(TOKEN_KEY);
      const expiry = Number(storage.getItem(EXPIRY_KEY) || 0);
      return Boolean(token) && Number.isFinite(expiry) && expiry >= 0 && (expiry === 0 || now < expiry);
    } catch (_) { return false; }
  }

  function getSafeConsolePath(redirect, origin) {
    if (!redirect || typeof redirect !== 'string') return CONSOLE_PATH;
    const candidate = redirect.trim();
    if (!candidate.startsWith('/') || candidate.startsWith('//')) return CONSOLE_PATH;
    try {
      const url = new URL(candidate, origin);
      if (url.origin !== origin) return CONSOLE_PATH;
      if (url.pathname !== '/web/console' && !url.pathname.startsWith('/web/console/')) return CONSOLE_PATH;
      return `${CONSOLE_PATH}${url.search}${url.hash}`;
    } catch (_) {
      return CONSOLE_PATH;
    }
  }

  return { TOKEN_KEY, EXPIRY_KEY, ROLE_KEY, CONSOLE_PATH, getStorage, clearSession, storeAdminSession, hasUsableSession, getSafeConsolePath };
});
