/* img-hub · 轻量交互增强（htmx 负责数据与局部刷新） */
(function () {
  'use strict';

  const $ = (id) => document.getElementById(id);
  const ctxField = (name) => $('ctx-' + name);
  const uploadPageSize = 20;
  let uploadPage = 1;

  // 多语言文案：中文为键，英文由服务端注入词典
  const I18N = window.__IMG_HUB_I18N__ || { lang: 'zh', en: {} };
  function t(key, ...args) {
    let s = (I18N.lang === 'en' && I18N.en[key]) ? I18N.en[key] : key;
    let i = 0;
    return s.replace(/%[sd]/g, () => (i < args.length ? String(args[i++]) : ''));
  }

  // 匿名交互埋点：仅上报预定义事件名，不携带邮箱、文件名或令牌
  function track(name) {
    if (!name) return;
    try {
      const body = new URLSearchParams({ name });
      fetch('/app/event', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body,
        keepalive: true,
        credentials: 'same-origin'
      }).catch(() => {});
    } catch (e) {}
  }
  document.addEventListener('click', (e) => {
    const el = e.target.closest('[data-track]');
    if (el) track(el.dataset.track);
  });

  // 主题：服务端按 cookie 首帧直出（避免闪屏），切换同步写 cookie；兼容旧 localStorage 一次迁移
  const themeCookie = 'img_hub_theme';
  const getCookie = (name) => document.cookie.split('; ').find((s) => s.startsWith(name + '='))?.slice(name.length + 1) || '';
  if (!getCookie(themeCookie)) {
    const legacy = localStorage.getItem('img-hub-theme');
    if (legacy === 'light' || legacy === 'dark') {
      document.cookie = themeCookie + '=' + legacy + '; path=/; max-age=31536000; SameSite=Lax';
      document.documentElement.dataset.theme = legacy;
    }
    try { localStorage.removeItem('img-hub-theme'); } catch (e) {}
  }
  $('theme-toggle')?.addEventListener('click', () => {
    const next = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = next;
    document.cookie = themeCookie + '=' + next + '; path=/; max-age=31536000; SameSite=Lax';
  });

  // 登录页：密码登录 / 邮箱验证码切换与验证码发送
  const authTabs = document.querySelectorAll('[data-auth-tab]');
  if (authTabs.length) {
    const activateAuthTab = (tab) => {
      authTabs.forEach((btn) => btn.classList.toggle('active', btn.dataset.authTab === tab));
      document.querySelectorAll('[data-auth-pane]').forEach((pane) => pane.classList.toggle('active', pane.dataset.authPane === tab));
    };
    authTabs.forEach((btn) => btn.addEventListener('click', () => activateAuthTab(btn.dataset.authTab)));
  }
  document.querySelectorAll('[data-send-code]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const form = btn.closest('form');
      const email = form?.querySelector('input[name="email"]')?.value.trim();
      const box = document.querySelector('[data-code-feedback]');
      if (!email || !box) return;
      const original = btn.textContent;
      btn.disabled = true;
      btn.textContent = t('发送中…');
      box.hidden = true;
      try {
        const res = await fetch('/app/email/code', {
          method: 'POST',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
          body: new URLSearchParams({ email, purpose: btn.dataset.sendCode })
        });
        const data = await res.json();
        box.textContent = data.message || t(data.ok ? '验证码已发送，请查收邮件' : '验证码发送失败');
        box.className = 'code-feedback ' + (data.ok ? 'ok' : 'error');
        box.hidden = false;
        if (data.ok) {
          let left = 60;
          btn.textContent = left + 's';
          const timer = setInterval(() => {
            left--;
            if (left <= 0) {
              clearInterval(timer);
              btn.disabled = false;
              btn.textContent = original;
            } else {
              btn.textContent = left + 's';
            }
          }, 1000);
          return;
        }
      } catch (e) {
        box.textContent = t('网络异常，请稍后重试');
        box.className = 'code-feedback error';
        box.hidden = false;
      }
      btn.disabled = false;
      btn.textContent = original;
    });
  });

  // 从历史页等入口跳转 /app/upload#settings 时直接打开设置弹窗
  if (location.hash === '#settings') {
    const settingsModal = $('settings-modal');
    if (settingsModal) {
      settingsModal.removeAttribute('hidden');
      history.replaceState(null, '', location.pathname + location.search);
    }
  }

  // 路由 / 数据加载进度条（nprogress 风格）与面板 loading 遮罩
  const progress = $('route-progress');
  let pendingUI = 0;
  let progressShown = false;
  let progressHideTimer = null;
  let progressShowTimer = null;

  function showProgress() {
    if (progressShown || !progress) return;
    progressShown = true;
    clearTimeout(progressHideTimer);
    clearTimeout(progressShowTimer);
    progress.classList.remove('active', 'done');
    void progress.offsetWidth; // 强制回流，重启进度动画
    progress.classList.add('active');
  }
  function startLoading(immediate) {
    pendingUI++;
    if (immediate) showProgress();
    else if (!progressShown) {
      clearTimeout(progressShowTimer);
      progressShowTimer = setTimeout(() => {
        if (pendingUI > 0) showProgress();
      }, 120); // 快速请求不闪进度条
    }
  }
  function finishLoading() {
    pendingUI = Math.max(0, pendingUI - 1);
    if (pendingUI > 0) return;
    clearTimeout(progressShowTimer);
    if (!progressShown) return;
    progress.classList.remove('active');
    progress.classList.add('done');
    progressHideTimer = setTimeout(() => {
      progress.classList.remove('done');
      progressShown = false;
    }, 260);
  }
  function panelForPath(path) {
    // 左侧导航只在切仓库时局部替换，不加淡化遮罩，避免目录/分支切换时闪烁
    if (/^\/app\/(files|mkdir|upload|delete|delete-dir)(\/|$)/.test(path)) return $('files-panel');
    return null;
  }
  function clearPanelLoading() {
    if (pendingUI > 0) return;
    document.querySelectorAll('.panel.is-loading').forEach((p) => p.classList.remove('is-loading'));
  }
  document.addEventListener('htmx:beforeRequest', (e) => {
    const path = e.detail.requestConfig?.path || '';
    if (!path.startsWith('/app/')) return;
    startLoading(false);
    panelForPath(path)?.classList.add('is-loading');
  });
  document.addEventListener('htmx:afterRequest', (e) => {
    const path = e.detail.requestConfig?.path || '';
    if (!path.startsWith('/app/')) return;
    finishLoading();
    clearPanelLoading();
  });
  window.addEventListener('beforeunload', () => {
    try { sessionStorage.setItem('img-hub-navigating', '1'); } catch (e) {}
    startLoading(true);
  });
  if (document.documentElement.classList.contains('is-navigating')) {
    try { sessionStorage.removeItem('img-hub-navigating'); } catch (e) {}
    document.documentElement.classList.remove('is-navigating');
    progressShown = true;
    finishLoading();
  }

  // 视图模式（缩略图 / 文件列表）：持久化在系统账号设置中，服务端首帧直出，避免刷新闪烁；不使用 cookie
  const getViewMode = () => ($('files-panel')?.dataset.view === 'list' ? 'list' : 'grid');
  function applyViewMode() {
    const mode = getViewMode();
    document.querySelectorAll('[data-view-mode]').forEach((b) => {
      b.classList.toggle('active', b.dataset.viewMode === mode);
    });
  }

  // 地址栏同步：仅 owner / repo / path（含递归目录）/ page；
  // 分支跟随仓库默认分支、视图模式由系统账号设置保存，均不写入 URL
  let restoring = false;
  function syncUrl(mode = 'push') {
    const params = new URLSearchParams();
    for (const k of ['owner', 'repo']) {
      const v = (ctxField(k)?.value || '').trim();
      if (v) params.set(k, v);
    }
    const path = (ctxField('path')?.value || '').replace(/^\/+|\/+$/g, '');
    if (path) params.set('path', path);
    const page = ctxField('page')?.value || '1';
    if (page !== '1') params.set('page', page);
    const qs = params.toString();
    const next = location.pathname + (qs ? '?' + qs : '');
    if (next === location.pathname + location.search) return;
    if (mode === 'replace') history.replaceState(null, '', next);
    else history.pushState(null, '', next);
  }

  // 上下文状态
  function setContext(patch) {
    const scopeKeys = ['owner', 'repo', 'ref', 'path'];
    const scopeChanged = scopeKeys.some((k) => k in patch && ctxField(k)?.value !== String(patch[k] ?? ''));
    const repoChanged = ['owner', 'repo'].some((k) => k in patch && ctxField(k)?.value !== String(patch[k] ?? ''));
    if (scopeChanged && !('page' in patch)) {
      const pageEl = ctxField('page');
      if (pageEl) pageEl.value = '1';
    }
    for (const [k, v] of Object.entries(patch)) {
      const el = ctxField(k);
      if (el) el.value = v == null ? '' : String(v);
    }
    // 上传结果绑定具体仓库/分支/目录，切换上下文后立即清空，避免残留上一次的上传卡片
    if (scopeChanged) clearUploadResults();
    syncTargetLabel();
    if (!restoring) syncUrl();
    // 目录/分支/视图/翻页不改变左侧导航，只有 owner/repo 变化时才刷新它
    if (repoChanged) window.htmx?.trigger(document.body, 'repo-changed');
  }

  function syncTargetLabel() {
    const owner = ctxField('owner')?.value || '';
    const repo = ctxField('repo')?.value || '';
    const path = ctxField('path')?.value || '';
    const label = $('upload-target-label');
    if (label) label.textContent = (owner && repo) ? `${owner}/${repo}${path ? '/' + path : ''}` : t('未选择仓库');
    const btn = $('upload-btn');
    if (btn) btn.disabled = !(owner && repo) || !($('file-input')?.files?.length);
  }

  // 上传结果的上下文范围；与当前范围不一致时不得展示
  function currentUploadScope() {
    return ['owner', 'repo', 'ref', 'path'].map((k) => ctxField(k)?.value || '').join('|');
  }
  let uploadRequestScope = '';
  function clearUploadResults() {
    const root = $('upload-results');
    if (root) root.innerHTML = '';
    uploadPage = 1;
    document.body.classList.remove('results-hidden');
    const restore = $('results-restore');
    if (restore) restore.hidden = true;
  }

  function refreshAll() {
    syncTargetLabel();
    window.htmx?.trigger(document.body, 'ctx-changed');
  }

  function toast(msg, kind) {
    const slot = $('toast');
    if (!slot) return;
    slot.innerHTML = `<div class="toast toast-${kind || 'success'}"></div>`;
    slot.firstElementChild.textContent = msg;
    clearTimeout(toast._timer);
    toast._timer = setTimeout(() => { slot.innerHTML = ''; }, 3800);
  }

  // 浏览器前进/后退：仅工作台有上下文表单与 htmx，其它页面（首页/登录/历史）不参与
  window.addEventListener('popstate', () => {
    if (!$('ctx-form')) return;
    restoring = true;
    const q = new URLSearchParams(location.search);
    setContext({
      owner: q.get('owner') || '',
      repo: q.get('repo') || '',
      ref: '',
      path: q.get('path') || '',
      page: q.get('page') || '1',
    });
    applyViewMode();
    refreshAll();
    restoring = false;
  });

  // 把当前视图模式随请求发给服务端，让返回的首帧就是列表/缩略图模式，避免刷新时先闪缩略图
  document.addEventListener('htmx:configRequest', (e) => {
    e.detail.headers['X-View-Mode'] = getViewMode();
  });

  // 目录与仓库切换
  document.addEventListener('click', (e) => {
    if (e.target.closest('[data-del-dir]')) return; // 删除目录由 htmx 提交，不触发进入目录
    const pageBtn = e.target.closest('[data-page]');
    if (pageBtn && !pageBtn.disabled) {
      setContext({ page: pageBtn.dataset.page });
      refreshAll();
      return;
    }
    const viewBtn = e.target.closest('[data-view-mode]');
    if (viewBtn) {
      const mode = viewBtn.dataset.viewMode;
      const panel = $('files-panel');
      if (panel) panel.dataset.view = mode;
      applyViewMode();
      // 预览模式落库到当前系统账号，刷新/跨设备保持一致
      fetch('/app/settings/view', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: 'view=' + encodeURIComponent(mode),
        credentials: 'same-origin'
      }).catch(() => {});
      return;
    }
    const crumb = e.target.closest('[data-nav-path]');
    if (crumb) {
      setContext({ path: crumb.dataset.navPath });
      refreshAll();
      return;
    }
    const switchRepo = e.target.closest('[data-switch-repo]');
    if (switchRepo) {
      const full = switchRepo.dataset.switchRepo;
      const idx = full.indexOf('/');
      if (idx > 0) {
        // 切换仓库不携带旧分支，由服务端按 GitHub 当前默认分支定位
        setContext({
          owner: full.slice(0, idx),
          repo: full.slice(idx + 1),
          ref: '',
          path: '',
        });
        refreshAll();
      }
      return;
    }
    const repo = e.target.closest('[data-repo-full]');
    if (repo) {
      const full = repo.dataset.repoFull;
      const idx = full.indexOf('/');
      if (idx > 0) {
        setContext({
          owner: full.slice(0, idx),
          repo: full.slice(idx + 1),
          ref: '',
          path: '',
        });
        refreshAll();
      }
      return;
    }
    const copy = e.target.closest('[data-copy]');
    if (copy) {
      const text = copy.dataset.copy;
      if (navigator.clipboard?.writeText) {
        navigator.clipboard.writeText(text).then(
          () => toast(t('链接已复制到剪贴板'), 'success'),
          () => toast(t('复制失败，请手动选中链接'), 'error')
        );
      } else {
        const ta = document.createElement('textarea');
        ta.value = text;
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        ta.remove();
        toast(t('链接已复制到剪贴板'), 'success');
      }
    }
  });

  // 设置弹窗：左侧 tabs 切换 + CDN 自定义 radio 联动输入框
  document.addEventListener('click', (e) => {
    const tab = e.target.closest('[data-settings-tab]');
    if (tab) {
      const shell = tab.closest('.settings-shell');
      if (!shell) return;
      const key = tab.dataset.settingsTab;
      shell.querySelectorAll('[data-settings-tab]').forEach((t) => {
        const on = t === tab;
        t.classList.toggle('active', on);
        t.setAttribute('aria-selected', on ? 'true' : 'false');
      });
      shell.querySelectorAll('[data-settings-pane]').forEach((p) => {
        p.classList.toggle('active', p.dataset.settingsPane === key);
      });
      return;
    }
  });
  // 自定义下拉：CDN 镜像 / 格式转换 / 缩略图
  function applyQuickCDN(value) {
    const base = (value || '').trim();
    if (!base) return;
    fetch('/app/settings/cdn', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: 'cdn_base=' + encodeURIComponent(base),
      credentials: 'same-origin'
    }).then((res) => {
      if (res.ok) location.reload();
      else toast(t('切换 CDN 镜像失败'), 'error');
    }).catch(() => toast(t('切换 CDN 镜像失败'), 'error'));
  }
  const pickers = [
    { root: $('cdn-picker'), trigger: $('cdn-select'), menu: $('cdn-menu') },
    { root: $('convert-picker'), trigger: $('convert-select'), menu: $('convert-menu') },
    { root: $('thumb-picker'), trigger: $('thumb-select'), menu: $('thumb-menu') },
    { root: $('fit-picker'), trigger: $('fit-select'), menu: $('fit-menu') },
  ];
  function closePickers() {
    pickers.forEach(({ trigger, menu }) => {
      if (menu) menu.hidden = true;
      if (trigger) trigger.setAttribute('aria-expanded', 'false');
    });
  }
  pickers.forEach(({ root, trigger, menu }) => {
    trigger?.addEventListener('click', (e) => {
      e.stopPropagation();
      if (!menu) return;
      const willOpen = menu.hidden;
      closePickers();
      menu.hidden = !willOpen;
      trigger.setAttribute('aria-expanded', String(willOpen));
    });
  });

  // 格式转换与 WebP 缩略图配置（按当前系统账号持久化，与仓库无关）
  const configZone = $('config-zone');
  const thumbPresets = ['128', '256', '320', '480', '640', '1080'];
  const transformFormKeys = {
    convertFormat: 'convert_format',
    thumbEnabled: 'thumb_enabled',
    thumbWidth: 'thumb_max_width',
    thumbHeight: 'thumb_max_height',
    thumbFit: 'thumb_fit',
  };
  // 状态属性统一加 cfg 前缀，避免与下拉选项的 data-* 选择器冲突
  const transformDataKeys = {
    convertFormat: 'cfgConvertFormat',
    thumbEnabled: 'cfgThumbEnabled',
    thumbWidth: 'cfgThumbWidth',
    thumbHeight: 'cfgThumbHeight',
    thumbFit: 'cfgThumbFit',
  };
  function thumbPresetLabel(w, h) {
    return w === h && thumbPresets.includes(String(w)) ? `${w}p` : t('自定义 %d×%d', w, h);
  }
  function syncFitVisibility() {
    const fitPicker = $('fit-picker');
    if (!fitPicker || !configZone) return;
    const on = configZone.dataset.cfgThumbEnabled === 'true';
    fitPicker.hidden = !on;
    if (!on) {
      const menu = $('fit-menu');
      if (menu) menu.hidden = true;
      const trigger = $('fit-select');
      if (trigger) trigger.setAttribute('aria-expanded', 'false');
    }
  }
  function saveTransform(patch) {
    if (!configZone) return;
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(patch)) {
      configZone.dataset[transformDataKeys[k] || k] = String(v);
      params.set(transformFormKeys[k] || k, String(v));
    }
    const convertLabel = $('convert-label');
    if (convertLabel) {
      const f = configZone.dataset.cfgConvertFormat;
      convertLabel.textContent = f === 'webp' ? 'WebP' : (f === 'jpg' ? 'JPG' : t('不转换'));
    }
    const w = Number(configZone.dataset.cfgThumbWidth);
    const h = Number(configZone.dataset.cfgThumbHeight);
    const on = configZone.dataset.cfgThumbEnabled === 'true';
    const thumbLabel = $('thumb-label');
    if (thumbLabel) thumbLabel.textContent = on ? thumbPresetLabel(w, h) : t('不生成');
    const fit = configZone.dataset.cfgThumbFit;
    const fitLabel = $('fit-label');
    if (fitLabel) fitLabel.textContent = fit === 'cover' ? t('裁剪') : t('等比');
    const sizeInput = $('thumb-size');
    if (sizeInput && w === h) sizeInput.value = String(w);
    syncFitVisibility();
    document.querySelectorAll('#convert-menu [data-convert-format]').forEach((b) => {
      const active = b.dataset.convertFormat === configZone.dataset.cfgConvertFormat;
      b.classList.toggle('active', active);
      b.setAttribute('aria-selected', String(active));
    });
    document.querySelectorAll('#thumb-menu [data-thumb-preset]').forEach((b) => {
      const val = b.dataset.thumbPreset;
      const active = val === 'off'
        ? !on
        : (on && val === String(w) && w === h);
      b.classList.toggle('active', active);
    });
    document.querySelectorAll('#fit-menu [data-thumb-fit]').forEach((b) => {
      b.classList.toggle('active', b.dataset.thumbFit === fit);
    });
    fetch('/app/settings/transform', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: params.toString(),
      credentials: 'same-origin'
    }).then((res) => {
      if (!res.ok) toast(t('保存转换配置失败'), 'error');
    }).catch(() => toast(t('保存转换配置失败'), 'error'));
  }
  syncFitVisibility();
  document.addEventListener('click', (e) => {
    const cdnItem = e.target.closest?.('#cdn-menu [data-cdn-url]');
    if (cdnItem) {
      closePickers();
      applyQuickCDN(cdnItem.dataset.cdnUrl);
      return;
    }
    const convertItem = e.target.closest?.('#convert-menu [data-convert-format]');
    if (convertItem) {
      closePickers();
      saveTransform({ convertFormat: convertItem.dataset.convertFormat });
      return;
    }
    const preset = e.target.closest?.('#thumb-menu [data-thumb-preset]');
    if (preset) {
      const val = preset.dataset.thumbPreset;
      if (val === 'off') {
        saveTransform({ thumbEnabled: false });
      } else {
        const size = Number(val);
        const input = $('thumb-size');
        if (input) input.value = String(size);
        saveTransform({ thumbEnabled: true, thumbWidth: size, thumbHeight: size });
      }
      closePickers();
      return;
    }
    const fitItem = e.target.closest?.('#fit-menu [data-thumb-fit]');
    if (fitItem) {
      saveTransform({ thumbFit: fitItem.dataset.thumbFit });
      closePickers();
      return;
    }
    if (e.target.closest?.('#thumb-apply')) {
      const size = Math.min(4096, Math.max(16, Number($('thumb-size')?.value) || 640));
      const input = $('thumb-size');
      if (input) input.value = String(size);
      saveTransform({ thumbEnabled: true, thumbWidth: size, thumbHeight: size });
      closePickers();
      return;
    }
    const openPicker = e.target.closest?.('[aria-haspopup="listbox"]');
    if (openPicker) return;
    if (!pickers.some(({ root, menu }) => menu && !menu.hidden && root?.contains(e.target))) closePickers();
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') closePickers();
  });

  // 复制指定输入框/代码块内容
  document.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-copy-target]');
    if (!btn) return;
    const src = $(btn.dataset.copyTarget);
    if (!src) return;
    const text = src.value ?? src.textContent ?? '';
    const isMcpCopy = !!btn.closest('#mcp-doc-modal') || /mcp-(endpoint|config-example|token)/.test(btn.dataset.copyTarget || '');
    if (navigator.clipboard?.writeText) {
      navigator.clipboard.writeText(text).then(
        () => { toast(t('已复制到剪贴板'), 'success'); if (isMcpCopy) track('mcp_copy'); },
        () => toast(t('复制失败，请手动选中'), 'error')
      );
    } else {
      src.select?.();
      document.execCommand('copy');
      toast(t('已复制到剪贴板'), 'success');
      if (isMcpCopy) track('mcp_copy');
    }
  });


  // 上传 / 转换记录弹窗
  let activityKind = 'upload';
  let activityPage = 1;
  function loadActivity(kind, page) {
    if (kind) activityKind = kind;
    activityPage = page || 1;
    const box = $('activity-list');
    if (!box) return;
    if (!window.htmx) return;
    window.htmx.ajax('GET', '/app/activity?kind=' + encodeURIComponent(activityKind) + '&page=' + activityPage, {
      target: box, swap: 'innerHTML'
    }).catch(() => toast(t('加载记录失败'), 'error'));
  }
  document.addEventListener('click', (e) => {
    const tab = e.target.closest?.('[data-activity-kind]');
    if (tab) { loadActivity(tab.dataset.activityKind, 1); return; }
    const pg = e.target.closest?.('[data-activity-page]');
    if (pg && !pg.disabled) { loadActivity(activityKind, Number(pg.dataset.activityPage)); }
  });

  // 代理应用
  $('proxy-apply')?.addEventListener('click', () => {
    const raw = ($('proxy-input')?.value || '').trim();
    if (raw && !/^(http|https|socks5|socks5h):\/\//i.test(raw)) {
      toast(t('代理需以 http:// / https:// / socks5:// / socks5h:// 开头'), 'error');
      return;
    }
    setContext({ proxy: raw });
    refreshAll();
    toast(raw ? t('已切换为按次代理 %s', raw.replace(/:\/\/[^@]*@/, '://***@')) : t('已恢复默认代理配置'), 'success');
  });

  // 删除按钮原地确认气泡：点击删除按钮时在按钮附近弹出确认，确认后才派发 confirm-ok 触发 htmx
  let confirmTarget = null;
  function closeConfirm() {
    const pop = $('confirm-popover');
    if (pop) pop.hidden = true;
    confirmTarget = null;
  }
  function openConfirm(btn) {
    const pop = $('confirm-popover');
    if (!pop) return;
    confirmTarget = btn;
    const text = $('confirm-popover-text');
    if (text) text.textContent = btn.dataset.confirm || t('确定执行此操作？');
    pop.hidden = false;
    const rect = btn.getBoundingClientRect();
    const pw = pop.offsetWidth, ph = pop.offsetHeight;
    const vw = window.innerWidth, vh = window.innerHeight;
    let left = Math.min(Math.max(8, rect.right - pw), Math.max(8, vw - pw - 8));
    let top = rect.bottom + 8;
    let flip = false;
    if (top + ph > vh - 8) { top = rect.top - ph - 8; flip = true; }
    top = Math.max(8, top);
    pop.style.left = left + 'px';
    pop.style.top = top + 'px';
    pop.classList.toggle('flip', flip);
    const arrowX = Math.min(Math.max(14, rect.left + rect.width / 2 - left), pw - 14);
    pop.style.setProperty('--arrow-x', arrowX + 'px');
    pop.querySelector('[data-confirm-ok]')?.focus();
  }
  document.addEventListener('click', (e) => {
    const pop = $('confirm-popover');
    if (pop && !pop.hidden) {
      if (e.target.closest('[data-confirm-cancel]')) { e.preventDefault(); closeConfirm(); return; }
      const ok = e.target.closest('[data-confirm-ok]');
      if (ok) {
        e.preventDefault();
        const target = confirmTarget;
        closeConfirm();
        if (target) window.htmx?.trigger(target, 'confirm-ok');
        return;
      }
      const trigger = e.target.closest('[data-confirm]');
      if (trigger) { e.preventDefault(); openConfirm(trigger); return; }
      if (!pop.contains(e.target)) closeConfirm();
      return;
    }
    const trigger = e.target.closest('[data-confirm]');
    if (trigger) { e.preventDefault(); openConfirm(trigger); }
  }, true);
  window.addEventListener('scroll', closeConfirm, true);
  window.addEventListener('resize', closeConfirm);

  // 弹窗（账号/仓库/设置编辑）、树节点折叠、分支切换
  document.addEventListener('click', (e) => {
    const close = e.target.closest('[data-modal-close]');
    if (close) {
      const overlay = close.closest('.modal-overlay');
      if (overlay) {
        overlay.setAttribute('hidden', '');
        overlay.querySelectorAll('.form-error-slot').forEach((s) => { s.innerHTML = ''; });
      }
      return;
    }
    const toastClose = e.target.closest('[data-toast-close]');
    if (toastClose) {
      const slot = toastClose.closest('.toast-slot');
      if (slot) slot.innerHTML = '';
      clearTimeout(toast._timer);
      return;
    }
    const alertClose = e.target.closest('[data-alert-close]');
    if (alertClose) {
      const box = alertClose.closest('.alert');
      if (box) box.remove();
      return;
    }
    const edit = e.target.closest('[data-edit-modal]');
    if (edit) {
      const modal = $(edit.dataset.editModal);
      if (modal) {
        const form = modal.querySelector('form');
        const set = (name, value) => {
          const el = form?.querySelector(`[name="${name}"]`);
          if (el) el.value = value || '';
        };
        set('id', edit.dataset.editId);
        set('name', edit.dataset.editName); // 只读展示，提交时用于校验未改名
        set('token', '');
        modal.removeAttribute('hidden');
        form?.querySelector('[name="name"]')?.focus();
      }
      return;
    }
    const editUser = e.target.closest('[data-edit-user-modal]');
    if (editUser) {
      const modal = $(editUser.dataset.editUserModal);
      if (modal) {
        const form = modal.querySelector('form');
        const set = (name, value) => {
          const el = form?.querySelector(`[name="${name}"]`);
          if (!el) return;
          if (el.type === 'checkbox') el.checked = value === 'true';
          else el.value = value || '';
        };
        set('id', editUser.dataset.editId);
        set('username', editUser.dataset.editUsername);
        set('email', editUser.dataset.editEmail);
        set('is_admin', editUser.dataset.editAdmin);
        set('disabled', editUser.dataset.editDisabled);
        set('view_mode', editUser.dataset.editView);
        set('cdn_base', editUser.dataset.editCdn);
        modal.querySelectorAll('.form-error-slot').forEach((s) => { s.innerHTML = ''; });
        modal.removeAttribute('hidden');
        form?.querySelector('[name="username"]')?.focus();
      }
      return;
    }
    const pwdUser = e.target.closest('[data-password-modal]');
    if (pwdUser) {
      const modal = $(pwdUser.dataset.passwordModal);
      if (modal) {
        const form = modal.querySelector('form');
        const idEl = form?.querySelector('[name="id"]');
        if (idEl) idEl.value = pwdUser.dataset.passwordId || '';
        const label = $('password-user-label');
        if (label) label.textContent = t('正在修改账号「%s」的密码', pwdUser.dataset.passwordUsername || '');
        if (form) form.reset();
        if (idEl) idEl.value = pwdUser.dataset.passwordId || '';
        modal.querySelectorAll('.form-error-slot').forEach((s) => { s.innerHTML = ''; });
        modal.removeAttribute('hidden');
        form?.querySelector('[name="password"]')?.focus();
      }
      return;
    }
    const open = e.target.closest('[data-modal-open]');
    if (open && !open.disabled) {
      const modal = $(open.dataset.modalOpen);
      if (modal) {
        if (modal.id === 'activity-modal') loadActivity(activityKind, 1);
      if (modal.id === 'modal-mkdir') {
          const label = $('mkdir-current-path');
          if (label) label.textContent = ctxField('path')?.value || t('(根目录)');
        }
        if (modal.id === 'mcp-doc-modal') {
          track('mcp_doc_open');
          const ep = $('mcp-endpoint');
          const url = ep?.value || (location.origin + '/mcp');
          const example = $('mcp-config-example');
          const token = $('mcp-token')?.value || '';
          if (example) example.textContent = JSON.stringify({
            mcpServers: { 'img-hub': { url, headers: { Authorization: 'Bearer ' + token } } }
          }, null, 2);
        }
        modal.querySelectorAll('.form-error-slot').forEach((s) => { s.innerHTML = ''; });
        modal.removeAttribute('hidden');
        modal.querySelector('textarea, input:not([type=hidden]):not([readonly])')?.focus();
      }
      return;
    }
    const branch = e.target.closest('[data-branch]');
    if (branch) {
      setContext({ ref: branch.dataset.branch, path: '' });
      refreshAll();
      return;
    }
    const groupHead = e.target.closest('[data-toggle-group]');
    if (groupHead && !e.target.closest('.mini-btn')) {
      groupHead.closest('.nav-group')?.classList.toggle('collapsed');
    }
  });
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    const head = e.target.closest?.('[data-toggle-group]');
    if (head && head === e.target) {
      e.preventDefault();
      head.closest('.nav-group')?.classList.toggle('collapsed');
    }
  });

  // 服务端提交成功后显式关闭对应弹窗（失败时不下发该事件，弹窗保留错误提示）
  // htmx 2.x 的 HX-Trigger 字符串值会被封装为 {value: "..."}，需兼容该格式
  document.body.addEventListener('modal-close', (e) => {
    const id = typeof e.detail === 'string' ? e.detail : (e.detail?.id || e.detail?.value);
    if (id) {
      const overlay = $(id);
      overlay?.setAttribute('hidden', '');
      overlay?.querySelectorAll('.form-error-slot').forEach((s) => { s.innerHTML = ''; });
    }
  });

  // 登记仓库成功后只把目标写入地址栏，由 URL 驱动左侧导航与文件面板
  document.body.addEventListener('select-repo', (e) => {
    const raw = typeof e.detail === 'string' ? e.detail : (e.detail?.repo || e.detail?.value);
    if (!raw) return;
    const at = raw.indexOf('@');
    const full = at >= 0 ? raw.slice(0, at) : raw;
    const idx = full.indexOf('/');
    if (idx > 0) {
      setContext({ owner: full.slice(0, idx), repo: full.slice(idx + 1), ref: '', path: '' });
      refreshAll();
    }
  });

  // 账号模式切换后刷新页面，同步顶栏登录态与入口
  document.body.addEventListener('account-mode-changed', () => {
    setTimeout(() => location.reload(), 900);
  });

  // 代理总开关切换后联动覆盖输入区的可用状态
  document.body.addEventListener('proxy-changed', () => {
    const on = !!$('proxy-enabled-switch')?.checked;
    $('proxy-override')?.classList.toggle('disabled', !on);
    if ($('proxy-input')) $('proxy-input').disabled = !on;
    if ($('proxy-apply')) $('proxy-apply').disabled = !on;
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      closeConfirm();
      document.querySelectorAll('.modal-overlay:not([hidden])').forEach((m) => m.setAttribute('hidden', ''));
    }
  });

  // 仓库列表本地筛选（htmx 替换面板后仍有效）
  document.addEventListener('input', (e) => {
    if (e.target.id !== 'repo-search') return;
    const q = e.target.value.trim().toLowerCase();
    document.querySelectorAll('#repo-list .repo-item').forEach((item) => {
      item.style.display = !q || (item.dataset.filter || '').includes(q) ? '' : 'none';
    });
  });

  // 上传结果分页：固定高度容器内滚动，每页 20 条
  function renderUploadResultsPager(root) {
    if (!root) return;
    const cards = Array.from(root.querySelectorAll('.result-card'));
    const pager = root.querySelector('.results-pager');
    if (!pager) return;
    const total = cards.length;
    const totalPages = Math.max(1, Math.ceil(total / uploadPageSize));
    if (uploadPage > totalPages) uploadPage = totalPages;
    if (uploadPage < 1) uploadPage = 1;
    const start = (uploadPage - 1) * uploadPageSize;
    cards.forEach((card, i) => { card.hidden = i < start || i >= start + uploadPageSize; });
    pager.hidden = total === 0;
    const info = pager.querySelector('.pager-info');
    if (info) info.textContent = t('第 %d / %d 页 · 共 %d 条', uploadPage, totalPages, total);
    const prev = pager.querySelector('[data-upload-page="prev"]');
    const next = pager.querySelector('[data-upload-page="next"]');
    if (prev) prev.disabled = uploadPage <= 1;
    if (next) next.disabled = uploadPage >= totalPages;
  }
  document.addEventListener('click', (e) => {
    const btn = e.target.closest?.('[data-upload-page]');
    if (!btn || btn.disabled) return;
    const root = $('upload-results');
    if (!root) return;
    const totalPages = Math.max(1, Math.ceil(root.querySelectorAll('.result-card').length / uploadPageSize));
    if (btn.dataset.uploadPage === 'prev') uploadPage = Math.max(1, uploadPage - 1);
    else uploadPage = Math.min(totalPages, uploadPage + 1);
    renderUploadResultsPager(root);
    const scroller = root.querySelector('.results-scroll');
    if (scroller) scroller.scrollTop = 0;
  });

  // 上传结果区域隐藏 / 恢复：隐藏后下次上传自动展开
  function showResults() {
    document.body.classList.remove('results-hidden');
    const restore = $('results-restore');
    if (restore) restore.hidden = true;
  }
  document.addEventListener('click', (e) => {
    if (e.target.closest?.('[data-results-close]')) {
      document.body.classList.add('results-hidden');
      const restore = $('results-restore');
      if (restore) restore.hidden = false;
      return;
    }
    if (e.target.closest?.('#results-restore')) showResults();
  });
  document.addEventListener('htmx:beforeRequest', (e) => {
    const path = e.detail.requestConfig?.path || '';
    if (path === '/app/upload') {
      showResults();
      uploadRequestScope = currentUploadScope();
    }
  });
  // 上传请求在途时若切换了仓库/分支/目录，旧响应返回后不得回填到新上下文
  document.addEventListener('htmx:afterSwap', () => {
    if (!uploadRequestScope) return;
    const scope = uploadRequestScope;
    uploadRequestScope = '';
    if (scope !== currentUploadScope()) clearUploadResults();
  });

  // ---------- 前端格式处理（可选，后台「开启前端格式处理」后启用） ----------
  // 常规 WebP/JPG 与缩略图使用浏览器原生 Canvas；仅 HEIC 等特殊编码按需从免费 CDN 加载解码库。
  const CDN_LIBRARIES = {
    heic: [
      'https://cdn.jsdelivr.net/npm/heic2any@0.0.4/dist/heic2any.min.js',
      'https://unpkg.com/heic2any@0.0.4/dist/heic2any.min.js'
    ]
  };
  const loadedCDN = {};

  function loadCDNLibrary(key) {
    if (loadedCDN[key]) return loadedCDN[key];
    const urls = CDN_LIBRARIES[key] || [];
    const tryNext = (i) => {
      if (i >= urls.length) return Promise.resolve(false);
      return new Promise((resolve) => {
        const s = document.createElement('script');
        s.src = urls[i];
        s.async = true;
        s.onload = () => resolve(true);
        s.onerror = () => { s.remove(); resolve(tryNext(i + 1)); };
        document.head.appendChild(s);
      });
    };
    loadedCDN[key] = tryNext(0);
    return loadedCDN[key];
  }

  const isImageFile = (file) => file.type.startsWith('image/') || /\.(png|jpe?g|webp|gif|bmp|avif|heic|heif)$/i.test(file.name);
  const isVideoFile = (file) => file.type.startsWith('video/') || /\.(mp4|webm|mov|m4v|ogv)$/i.test(file.name);
  const replaceExt = (name, ext) => name.replace(/\.[^.]+$/, '') + '.' + ext;

  function canvasToBlob(canvas, mime, quality) {
    return new Promise((resolve) => {
      try {
        canvas.toBlob((b) => resolve(b && b.type === mime && b.size > 0 ? b : null), mime, quality);
      } catch (e) { resolve(null); }
    });
  }

  async function decodeBrowserImage(file) {
    if (typeof createImageBitmap === 'function') {
      try { return await createImageBitmap(file, { imageOrientation: 'from-image' }); } catch (e) {}
    }
    if (/\.(heic|heif)$/i.test(file.name) || /heic|heif/i.test(file.type)) {
      const ok = await loadCDNLibrary('heic');
      if (ok && typeof window.heic2any === 'function') {
        try {
          const out = await window.heic2any({ blob: file, toType: 'image/png' });
          const blob = Array.isArray(out) ? out[0] : out;
          if (blob && typeof createImageBitmap === 'function') {
            return await createImageBitmap(blob, { imageOrientation: 'from-image' });
          }
        } catch (e) {}
      }
    }
    return null;
  }

  async function videoFirstFrameCanvas(file) {
    const url = URL.createObjectURL(file);
    try {
      const v = document.createElement('video');
      v.muted = true;
      v.playsInline = true;
      v.preload = 'auto';
      v.src = url;
      await new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(new Error('timeout')), 8000);
        v.onloadeddata = () => { clearTimeout(timer); resolve(); };
        v.onerror = () => { clearTimeout(timer); reject(new Error('decode')); };
      });
      await new Promise((resolve) => {
        if (v.readyState >= 2) return resolve();
        let done = false;
        const finish = () => { if (!done) { done = true; resolve(); } };
        v.onseeked = finish;
        setTimeout(finish, 1200);
        try { v.currentTime = Math.min(0.1, (v.duration || 1) / 2); } catch (e) { finish(); }
      });
      if (!v.videoWidth || !v.videoHeight) return null;
      const canvas = document.createElement('canvas');
      canvas.width = v.videoWidth;
      canvas.height = v.videoHeight;
      canvas.getContext('2d').drawImage(v, 0, 0);
      return canvas;
    } catch (e) { return null; }
    finally { URL.revokeObjectURL(url); }
  }

  // 与服务端 resizeThumbnail 保持同一语义：contain 不放大不裁剪，cover 居中裁剪，fill 拉伸
  function resizeThumbnailCanvas(src, cfg) {
    const sw = src.width, sh = src.height;
    const maxW = cfg.thumbWidth, maxH = cfg.thumbHeight;
    if (sw <= 0 || sh <= 0) return null;
    const canvas = document.createElement('canvas');
    canvas.width = maxW; canvas.height = maxH;
    const ctx = canvas.getContext('2d');
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    if (cfg.thumbFit === 'fill') {
      ctx.drawImage(src, 0, 0, maxW, maxH);
      return canvas;
    }
    if (cfg.thumbFit === 'cover') {
      // 先按目标比例居中裁剪再缩放，避免极端宽高比生成超出上限的超大画布
      const targetAspect = maxW / maxH;
      const srcAspect = sw / sh;
      let sx = 0, sy = 0, cropW = sw, cropH = sh;
      if (srcAspect > targetAspect) {
        cropW = Math.max(1, Math.round(sh * targetAspect));
        sx = Math.round((sw - cropW) / 2);
      } else {
        cropH = Math.max(1, Math.round(sw / targetAspect));
        sy = Math.round((sh - cropH) / 2);
      }
      ctx.drawImage(src, sx, sy, cropW, cropH, 0, 0, maxW, maxH);
      return canvas;
    }
    let scale = Math.min(maxW / sw, maxH / sh);
    if (scale > 1) scale = 1;
    const rw = Math.max(1, Math.round(sw * scale));
    const rh = Math.max(1, Math.round(sh * scale));
    canvas.width = rw; canvas.height = rh;
    canvas.getContext('2d').drawImage(src, 0, 0, rw, rh);
    return canvas;
  }

  // 缩略图体积必须小于原图：按质量阶梯编码并逐步缩小画布，避免浏览器 WebP 编码后反而比原图大
  async function encodeThumbnailWebP(canvas, originalSize) {
    const budget = Math.max(512, Math.min(96 * 1024, Math.floor(originalSize * 0.7)));
    const qualities = [0.78, 0.68, 0.56, 0.45, 0.35];
    let current = canvas;
    let best = null;
    for (let i = 0; i < qualities.length; i++) {
      const blob = await canvasToBlob(current, 'image/webp', qualities[i]);
      if (blob && (!best || blob.size < best.size)) best = blob;
      if (blob && blob.size <= budget) return blob;
      const nw = Math.max(48, Math.round(current.width * 0.78));
      const nh = Math.max(48, Math.round(current.height * 0.78));
      if (nw === current.width && nh === current.height) break;
      const smaller = document.createElement('canvas');
      smaller.width = nw; smaller.height = nh;
      const sctx = smaller.getContext('2d');
      sctx.imageSmoothingEnabled = true;
      sctx.imageSmoothingQuality = 'high';
      sctx.drawImage(current, 0, 0, nw, nh);
      current = smaller;
    }
    return best;
  }

  async function processFileInBrowser(file, cfg) {
    const image = isImageFile(file);
    const video = isVideoFile(file);
    const needsConvert = Boolean(cfg.convertFormat) && image;
    const needsThumb = cfg.thumbEnabled && (image || video);
    if (!needsConvert && !needsThumb) return { file, thumb: null, ok: true };

    let canvas = null;
    if (image) {
      const bitmap = await decodeBrowserImage(file);
      if (!bitmap) return { file, thumb: null, ok: false };
      canvas = document.createElement('canvas');
      canvas.width = bitmap.width; canvas.height = bitmap.height;
      canvas.getContext('2d').drawImage(bitmap, 0, 0);
      bitmap.close?.();
    } else if (video) {
      canvas = await videoFirstFrameCanvas(file);
      if (!canvas) return { file, thumb: null, ok: false };
    }

    let mainFile = file;
    if (needsConvert && canvas) {
      const mime = cfg.convertFormat === 'jpg' ? 'image/jpeg' : 'image/webp';
      let outCanvas = canvas;
      if (cfg.convertFormat === 'jpg') {
        const flat = document.createElement('canvas');
        flat.width = canvas.width; flat.height = canvas.height;
        const fctx = flat.getContext('2d');
        fctx.fillStyle = '#ffffff';
        fctx.fillRect(0, 0, flat.width, flat.height);
        fctx.drawImage(canvas, 0, 0);
        outCanvas = flat;
      }
      const blob = await canvasToBlob(outCanvas, mime, 0.86);
      if (!blob) return { file, thumb: null, ok: false };
      mainFile = new File([blob], replaceExt(file.name, cfg.convertFormat), { type: mime, lastModified: file.lastModified });
    }

    let thumbFile = null;
    if (needsThumb && canvas) {
      const thumbCanvas = resizeThumbnailCanvas(canvas, cfg);
      const blob = thumbCanvas && await encodeThumbnailWebP(thumbCanvas, file.size);
      if (thumbCanvas && !blob) return { file, thumb: null, ok: false };
      // 原图已经足够小时不生成更大的缩略图
      if (blob && blob.size < file.size) thumbFile = new File([blob], 'thumb.webp', { type: 'image/webp' });
    }
    return { file: mainFile, thumb: thumbFile, ok: true };
  }

  // 在 htmx 提交前接管表单：浏览器处理成功则替换文件列表并附上缩略图，失败则整批回退服务端
  // 使用 document 捕获阶段，避免依赖 htmx 与 app.js 的监听绑定顺序
  const fileInput = $('file-input');
  const uploadForm = $('upload-form');
  if (uploadForm && fileInput && typeof DataTransfer === 'function') {
    document.addEventListener('submit', async (e) => {
      const form = e.target;
      if (form?.id !== 'upload-form') return;
      if (form.dataset.clientReady === '1') {
        delete form.dataset.clientReady;
        return;
      }
      const zone = $('config-zone');
      if (!zone || zone.dataset.cfgClientTransform !== 'true') return;
      const cfg = {
        convertFormat: zone.dataset.cfgConvertFormat || '',
        thumbEnabled: zone.dataset.cfgThumbEnabled === 'true',
        thumbWidth: parseInt(zone.dataset.cfgThumbWidth || '640', 10) || 640,
        thumbHeight: parseInt(zone.dataset.cfgThumbHeight || '640', 10) || 640,
        thumbFit: zone.dataset.cfgThumbFit || 'contain'
      };
      if (!cfg.convertFormat && !cfg.thumbEnabled) return;
      const files = Array.from(fileInput.files || []);
      if (!files.length) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      const indicator = $('upload-indicator');
      if (indicator) indicator.classList.add('htmx-request');
      try {
        const results = [];
        for (const f of files) results.push(await processFileInBrowser(f, cfg));
        if (results.every((r) => r.ok)) {
          const dt = new DataTransfer();
          results.forEach((r) => dt.items.add(r.file));
          fileInput.files = dt.files;
          form.querySelectorAll('[data-client-thumb], #client-transform-flag').forEach((el) => el.remove());
          const flag = document.createElement('input');
          flag.type = 'hidden'; flag.id = 'client-transform-flag';
          flag.name = 'client_transform'; flag.value = '1';
          form.appendChild(flag);
          results.forEach((r, i) => {
            if (!r.thumb) return;
            const td = new DataTransfer();
            td.items.add(r.thumb);
            const inp = document.createElement('input');
            inp.type = 'file'; inp.hidden = true;
            inp.name = 'client_thumb_' + i;
            inp.dataset.clientThumb = '1';
            inp.files = td.files;
            form.appendChild(inp);
          });
        }
      } catch (err) {
        // 浏览器处理异常时原样提交，由服务端兜底
      } finally {
        if (indicator) indicator.classList.remove('htmx-request');
      }
      form.dataset.clientReady = '1';
      form.requestSubmit();
    }, true);
  }

  // 拖拽上传
  const dropzone = $('dropzone');
  const selected = $('selected-files');
  const uploadBtn = $('upload-btn');
  if (dropzone && fileInput) {
    const showSelected = () => {
      const files = Array.from(fileInput.files || []);
      syncTargetLabel();
      if (!files.length) {
        selected.hidden = true;
        selected.innerHTML = '';
        return;
      }
      selected.hidden = false;
      selected.innerHTML = '';
      const count = document.createElement('span');
      count.className = 'file-pill file-pill-count';
      count.textContent = t('共 %d 个文件', files.length);
      selected.appendChild(count);
      files.slice(0, 3).forEach((f) => {
        const pill = document.createElement('span');
        pill.className = 'file-pill';
        pill.title = f.name;
        pill.textContent = f.name;
        selected.appendChild(pill);
      });
    };
    dropzone.addEventListener('click', (e) => {
      if (e.target.closest('button')) return;
      fileInput.click();
    });
    fileInput.addEventListener('change', showSelected);
    ['dragenter', 'dragover'].forEach((evt) => {
      dropzone.addEventListener(evt, (e) => {
        e.preventDefault();
        dropzone.classList.add('dragover');
      });
    });
    ['dragleave', 'drop'].forEach((evt) => {
      dropzone.addEventListener(evt, (e) => {
        e.preventDefault();
        dropzone.classList.remove('dragover');
      });
    });
    dropzone.addEventListener('drop', (e) => {
      if (e.dataTransfer?.files?.length) {
        fileInput.files = e.dataTransfer.files;
        showSelected();
      }
    });
  }

  document.addEventListener('htmx:afterRequest', (e) => {
    const elt = e.detail.elt;
    if (elt?.id === 'upload-form' && e.detail.successful) {
      uploadPage = 1;
      if (fileInput) fileInput.value = '';
      uploadForm.querySelectorAll?.('[data-client-thumb], #client-transform-flag').forEach((el) => el.remove());
      if (selected) { selected.hidden = true; selected.innerHTML = ''; }
      if (uploadBtn) uploadBtn.disabled = true;
    }
    if (elt?.dataset?.delDir && e.detail.successful) {
      const p = elt.dataset.delDir.replace(/\/+$/, '');
      const parent = p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '';
      setContext({ path: parent }); // 与服务端删除目录后返回的父目录列表保持一致
    }
  });

  document.addEventListener('htmx:afterSettle', () => {
    applyViewMode();
    renderUploadResultsPager($('upload-results'));
    clearPanelLoading();
  });

  if ($('ctx-form')) {
    syncTargetLabel();
    applyViewMode();
    syncUrl('replace');
  }
})();
