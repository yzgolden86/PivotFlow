(function (root, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  if (root) root.PivotFlowLogin = api;
})(typeof window !== 'undefined' ? window : globalThis, function () {
  const REQUEST_TIMEOUT_MS = 12000;
  function failure(kind, message, retryAfter) {
    const error = new Error(message);
    error.kind = kind;
    error.retryAfter = retryAfter || 0;
    return error;
  }
  function retrySeconds(value) {
    const seconds = Number(value);
    return Number.isFinite(seconds) && seconds > 0 ? Math.min(86400, Math.ceil(seconds)) : 0;
  }
  async function requestLogin(password, options) {
    options = options || {};
    const transport = options.fetch || fetch;
    const controller = new AbortController();
    let timer;
    const deadline = new Promise(function (_, reject) {
      timer = setTimeout(function () {
        reject(failure('timeout', '登录请求超时，请重试。'));
        controller.abort();
      }, options.timeoutMs || REQUEST_TIMEOUT_MS);
    });
    const operation = async function () {
      const response = await transport('/login', {
        method: 'POST', cache: 'no-store', redirect: 'error', credentials: 'omit',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mode: 'admin', password: password }), signal: controller.signal,
      });
      if (response.status === 401) throw failure('password', '密码错误，请重新输入。');
      if (response.status === 403) throw failure('origin', '登录来源被拒绝，请从本站入口重试，并核对部署的外部 Origin 配置。');
      if (response.status >= 500) throw failure('service', '登录服务暂时不可用，请稍后重试。');
      const payload = await response.json().catch(function () { return null; });
      if (response.status === 429) {
        const seconds = retrySeconds(payload && payload.data && payload.data.lockout_seconds) || retrySeconds(response.headers.get('Retry-After'));
        throw failure('locked', '登录尝试过多，请稍后重试。', seconds);
      }
      if (!response.ok) throw failure('service', '登录请求未完成，请稍后重试。');
      if (!payload || payload.success !== true || !payload.data || typeof payload.data.token !== 'string' || !payload.data.token || !Number.isFinite(Number(payload.data.expiresIn)) || Number(payload.data.expiresIn) <= 0 || payload.data.role !== 'admin') {
        throw failure('format', '登录服务返回了无法识别的数据，请稍后重试。');
      }
      return payload.data;
    };
    try {
      return await Promise.race([operation(), deadline]);
    } catch (error) {
      if (error && error.kind) throw error;
      throw failure('network', '无法连接登录服务，请检查网络后重试。');
    } finally { clearTimeout(timer); }
  }
  return { requestLogin, REQUEST_TIMEOUT_MS };
});
