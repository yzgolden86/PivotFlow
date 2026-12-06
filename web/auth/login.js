(function () {
  const form = document.getElementById('login-form');
  const password = document.getElementById('password');
  const togglePassword = document.getElementById('toggle-password');
  const loginButton = document.getElementById('login-button');
  const label = loginButton.querySelector('.submit-button__label');
  const errorMessage = document.getElementById('error-message');
  const status = document.getElementById('login-status');
  const storageRetry = document.getElementById('retry-storage');
  let storage = null;
  let busy = false;
  let lockedUntil = 0;
  let lockTimer;

  // Register before optional storage/dependencies. Native fallback is also POST;
  // the password deliberately has no successful-control name.
  form.addEventListener('submit', submit);

  function showError(message, invalid) {
    errorMessage.textContent = message;
    errorMessage.hidden = false;
    password.setAttribute('aria-invalid', invalid ? 'true' : 'false');
  }
  function hideError() {
    errorMessage.hidden = true;
    errorMessage.textContent = '';
    password.setAttribute('aria-invalid', 'false');
  }
  function setLoading(value) {
    busy = value;
    password.disabled = value;
    togglePassword.disabled = value;
    form.setAttribute('aria-busy', String(value));
    loginButton.setAttribute('aria-busy', String(value));
    loginButton.classList.toggle('is-loading', value);
    loginButton.disabled = value || !storage || Date.now() < lockedUntil;
    label.textContent = value ? '正在登录' : '进入控制台';
    status.textContent = value ? '正在验证管理密码…' : '';
  }
  function storageFailure() {
    storage = null;
    setLoading(false);
    showError('无法使用浏览器存储，请允许本站存储后重试。', false);
    storageRetry.hidden = false;
  }
  function prepareStorage() {
    const auth = window.PivotFlowAuth;
    if (!auth || !window.PivotFlowLogin) {
      showError('登录资源加载失败，请刷新页面重试。', false);
      return false;
    }
    storage = auth.getStorage(function () { return window.localStorage; });
    try {
      if (!storage) throw new Error('storage unavailable');
      const key = 'pivotflow_login_storage_check';
      storage.setItem(key, '1');
      if (storage.getItem(key) !== '1') throw new Error('storage unavailable');
      storage.removeItem(key);
    } catch (_) { storageFailure(); return false; }
    storageRetry.hidden = true;
    hideError();
    setLoading(false);
    return true;
  }

  async function submit(event) {
    event.preventDefault();
    if (busy || Date.now() < lockedUntil) return;
    if (!prepareStorage()) return;
    if (!password.value) {
      showError('请输入管理密码。', true);
      password.focus();
      return;
    }
    setLoading(true);
    try {
      const data = await window.PivotFlowLogin.requestLogin(password.value);
      if (!window.PivotFlowAuth.storeAdminSession(storage, data)) {
        storageFailure();
        password.focus();
        return;
      }
      password.value = '';
      status.textContent = '登录成功，正在进入控制台…';
      const redirect = window.PivotFlowAuth.getSafeConsolePath(new URLSearchParams(window.location.search).get('redirect'), window.location.origin);
      window.location.replace(redirect);
    } catch (error) {
      const locked = error.kind === 'locked' && error.retryAfter > 0;
      if (locked) {
        lockedUntil = Date.now() + error.retryAfter * 1000;
        clearTimeout(lockTimer);
        lockTimer = setTimeout(function () {
          lockedUntil = 0;
          loginButton.disabled = busy || !storage;
          status.textContent = '现在可以重新尝试登录。';
        }, error.retryAfter * 1000);
      }
      setLoading(false);
      showError(error.message || '登录失败，请重试。', error.kind === 'password');
      if (locked) status.textContent = '请在 ' + error.retryAfter + ' 秒后重试。';
      // Re-enable first; selecting a disabled input does not restore focus.
      password.focus();
      if (error.kind === 'password') password.select();
    }
  }

  togglePassword.addEventListener('click', function () {
    const visible = password.type === 'password';
    password.type = visible ? 'text' : 'password';
    togglePassword.setAttribute('aria-pressed', String(visible));
    togglePassword.setAttribute('aria-label', visible ? '隐藏密码' : '显示密码');
    password.focus();
  });
  password.addEventListener('input', function () {
    if (storage && Date.now() >= lockedUntil) hideError();
  });
  storageRetry.addEventListener('click', function () {
    if (prepareStorage()) password.focus();
  });

  if (!prepareStorage()) return;
  const auth = window.PivotFlowAuth;
  const params = new URLSearchParams(window.location.search);
  if (auth.hasUsableSession(storage)) {
    window.location.replace(auth.getSafeConsolePath(params.get('redirect'), window.location.origin));
    return;
  }
  auth.clearSession(storage);
  if (params.get('error')) showError(params.get('error'), false);
})();
