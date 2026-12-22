// Sparkkeep Web Clipper - Popup Controller

document.addEventListener('DOMContentLoaded', async () => {
  const elements = {
    captureView: document.getElementById('capture-view'),
    settingsView: document.getElementById('settings-view'),
    toggleSettingsBtn: document.getElementById('toggle-settings-btn'),
    connectionStatus: document.getElementById('connection-status'),

    // Capture Form
    pageTitle: document.getElementById('page-title'),
    pageUrl: document.getElementById('page-url'),
    coverPreview: document.getElementById('cover-preview'),
    coverThumb: document.getElementById('cover-thumb'),
    removeCoverBtn: document.getElementById('remove-cover-btn'),
    duplicateBanner: document.getElementById('duplicate-banner'),
    duplicateDetail: document.getElementById('duplicate-detail'),
    reanalyzeRow: document.getElementById('reanalyze-row'),
    reanalyzeCheckbox: document.getElementById('reanalyze-checkbox'),
    qualityWarning: document.getElementById('quality-warning'),
    fallbackSelectionBtn: document.getElementById('fallback-selection-btn'),
    fallbackUrlBtn: document.getElementById('fallback-url-btn'),
    articlePreview: document.getElementById('article-preview'),
    articleWordcount: document.getElementById('article-wordcount'),
    articleTruncatedNote: document.getElementById('article-truncated-note'),
    articleExcerpt: document.getElementById('article-excerpt'),
    includeArticle: document.getElementById('include-article'),
    selectionBox: document.getElementById('selection-box'),
    selectionText: document.getElementById('selection-text'),
    captureForm: document.getElementById('capture-form'),
    cardHorizon: document.getElementById('card-horizon'),
    cardTags: document.getElementById('card-tags'),
    cardNote: document.getElementById('card-note'),
    submitBtn: document.getElementById('submit-capture-btn'),
    submitBtnLabel: document.getElementById('submit-btn-label'),

    // Settings Form
    serverUrlInput: document.getElementById('server-url'),
    serverTokenInput: document.getElementById('server-token'),
    testConnBtn: document.getElementById('test-connection-btn'),
    saveSettingsBtn: document.getElementById('save-settings-btn'),

    // Toast
    toastBanner: document.getElementById('toast-banner'),
  };

  let activeTab = null;
  let currentSelection = '';
  let articleClip = null;
  let coverImageUrl = '';
  let duplicateInfo = null;
  // 'idle' (no lookup needed) | 'pending' | 'done' | 'failed'
  let lookupState = 'idle';
  let lookupTarget = null; // { serverUrl, token, pageUrl }

  function refreshSubmitAvailability() {
    elements.submitBtn.disabled = lookupState === 'pending';
  }

  function applyDuplicateInfo(body) {
    duplicateInfo = body;
    const statusText = body.has_article ? '已有正文快照' : '当前仅存链接（无正文）';
    elements.duplicateDetail.textContent = '《' + (body.title || (activeTab && activeTab.url) || '') + '》 · ' + statusText;
    elements.reanalyzeCheckbox.checked = !body.has_article;
    const updateRadio = document.querySelector('input[name="duplicate-mode"][value="update"]');
    if (updateRadio) updateRadio.checked = true;
    elements.duplicateBanner.classList.remove('hidden');
    updateSubmitLabel();
  }

  function showToast(msg, type = 'success') {
    elements.toastBanner.textContent = msg;
    elements.toastBanner.className = `toast-banner ${type}`;
    elements.toastBanner.classList.remove('hidden');
    setTimeout(() => {
      elements.toastBanner.classList.add('hidden');
    }, 3600);
  }

  function getSelectedDuplicateMode() {
    if (!duplicateInfo || !duplicateInfo.found) return 'auto';
    const checked = document.querySelector('input[name="duplicate-mode"]:checked');
    return checked ? checked.value : 'update';
  }

  function updateSubmitLabel() {
    if (duplicateInfo && duplicateInfo.found && getSelectedDuplicateMode() === 'update') {
      elements.submitBtnLabel.textContent = '更新已有正文 · Update Article';
      elements.reanalyzeRow.classList.remove('hidden');
    } else if (duplicateInfo && duplicateInfo.found && getSelectedDuplicateMode() === 'new') {
      elements.submitBtnLabel.textContent = '另存为新条目 · Save as New';
      elements.reanalyzeRow.classList.add('hidden');
    } else {
      elements.submitBtnLabel.textContent = 'Capture Spark';
    }
  }

  async function getConfig() {
    return new Promise((resolve) => {
      chrome.storage.local.get(['sparkkeep_url', 'sparkkeep_token'], (items) => {
        resolve({
          serverUrl: (items.sparkkeep_url || '').replace(/\/+$/, ''),
          token: items.sparkkeep_token || '',
        });
      });
    });
  }

  async function saveConfig(serverUrl, token) {
    return new Promise((resolve) => {
      chrome.storage.local.set({
        sparkkeep_url: serverUrl.trim().replace(/\/+$/, ''),
        sparkkeep_token: token.trim(),
      }, resolve);
    });
  }

  function buildHeaders(token, json = false) {
    const headers = {};
    if (json) headers['Content-Type'] = 'application/json';
    if (token) headers['Authorization'] = `Bearer ${token}`;
    return headers;
  }

  async function parseJsonSafe(res) {
    try {
      return await res.json();
    } catch {
      return null;
    }
  }

  function classifyApiError(res, body) {
    if (res.status === 401) {
      if (body && body.error === 'gate_password_required') {
        return {
          kind: 'gate',
          pill: 'Gate Locked',
          message: '站点门禁未解锁：请先在当前浏览器访问并解锁 SparkKeep 站点。',
        };
      }
      return {
        kind: 'token',
        pill: 'Invalid Token',
        message: 'Token 无效：请在设置中检查或重新配对 Master Token。',
      };
    }
    return {
      kind: 'http',
      pill: `HTTP ${res.status}`,
      message: (body && body.error) || `Server returned HTTP ${res.status}`,
    };
  }

  function setStatusPill(text, connected) {
    elements.connectionStatus.textContent = text;
    elements.connectionStatus.className = `status-pill ${connected ? 'connected' : 'disconnected'}`;
  }

  async function checkConnection(serverUrl, token) {
    if (!serverUrl) {
      setStatusPill('Unconfigured', false);
      return { ok: false, kind: 'unconfigured', message: 'Please enter a server URL' };
    }
    try {
      const res = await fetch(`${serverUrl}/api/v1/auth/check`, {
        method: 'GET',
        headers: buildHeaders(token, false),
        credentials: 'include',
      });
      if (res.ok) {
        setStatusPill('Connected', true);
        return { ok: true, kind: 'ok', message: 'Successfully connected to Sparkkeep!' };
      }
      const body = await parseJsonSafe(res);
      const err = classifyApiError(res, body);
      setStatusPill(err.pill, false);
      return { ok: false, ...err };
    } catch {
      setStatusPill('Offline', false);
      return {
        ok: false,
        kind: 'network',
        message: '无法连接服务器：请检查 Server URL 与服务是否已启动。',
      };
    }
  }

  async function lookupDuplicate(serverUrl, token, pageUrl) {
    if (!serverUrl || !pageUrl || !/^https?:\/\//i.test(pageUrl)) {
      lookupState = 'idle';
      refreshSubmitAvailability();
      return;
    }
    lookupTarget = { serverUrl, token, pageUrl };
    lookupState = 'pending';
    refreshSubmitAvailability();
    try {
      const res = await fetch(serverUrl + '/api/v1/captures/lookup?url=' + encodeURIComponent(pageUrl), {
        method: 'GET',
        headers: buildHeaders(token, false),
        credentials: 'include',
      });
      const body = await parseJsonSafe(res);
      if (!res.ok || !body || !body.ok) {
        lookupState = 'failed';
        return;
      }
      lookupState = 'done';
      if (body.found) applyDuplicateInfo(body);
    } catch {
      lookupState = 'failed';
    } finally {
      refreshSubmitAvailability();
    }
  }

  document.querySelectorAll('input[name="duplicate-mode"]').forEach((radio) => {
    radio.addEventListener('change', updateSubmitLabel);
  });

  // Load config & active tab
  const config = await getConfig();
  elements.serverUrlInput.value = config.serverUrl;
  elements.serverTokenInput.value = config.token;

  let connResult = { ok: false };
  if (!config.serverUrl) {
    elements.captureView.classList.add('hidden');
    elements.settingsView.classList.remove('hidden');
    setStatusPill('Setup Needed', false);
  } else {
    connResult = await checkConnection(config.serverUrl, config.token);
  }

  let lookupPromise = Promise.resolve();
  try {
    const tabs = await chrome.tabs.query({ active: true, currentWindow: true });
    if (tabs && tabs.length > 0) {
      activeTab = tabs[0];
      elements.pageTitle.textContent = activeTab.title || 'Untitled Page';
      elements.pageUrl.textContent = activeTab.url || '';

      if (connResult.ok && activeTab.url) {
        lookupPromise = lookupDuplicate(config.serverUrl, config.token, activeTab.url);
      }

      if (activeTab.id && activeTab.url && /^https?:\/\//i.test(activeTab.url)) {
        try {
          await chrome.scripting.executeScript({
            target: { tabId: activeTab.id },
            files: ['extractor.js'],
          });
          const res = await chrome.scripting.executeScript({
            target: { tabId: activeTab.id },
            func: () => (typeof window.__sparkkeepExtractArticle === 'function'
              ? window.__sparkkeepExtractArticle()
              : null),
          });
          if (res && res[0] && res[0].result) {
            articleClip = res[0].result;
            if (articleClip.title) {
              elements.pageTitle.textContent = articleClip.title;
            }
            if (articleClip.coverImage) {
              coverImageUrl = articleClip.coverImage;
              elements.coverThumb.src = coverImageUrl;
              elements.coverPreview.classList.remove('hidden');
            }
            if (articleClip.selectedText) {
              currentSelection = articleClip.selectedText;
              elements.selectionText.textContent = currentSelection;
              elements.selectionBox.classList.remove('hidden');
            }
            if (articleClip.qualityWarning) {
              elements.qualityWarning.classList.remove('hidden');
              if (currentSelection) {
                elements.fallbackSelectionBtn.classList.remove('hidden');
              }
            }
            if (articleClip.html && articleClip.charCount > 0) {
              elements.articleWordcount.textContent =
                `${articleClip.charCount.toLocaleString()} 字 · ${articleClip.imageCount || 0} 张图`;
              elements.articleExcerpt.textContent = (articleClip.text || '').slice(0, 180);
              if (articleClip.truncated) {
                elements.articleTruncatedNote.classList.remove('hidden');
              }
              elements.articlePreview.classList.remove('hidden');
            } else {
              elements.includeArticle.checked = false;
            }
          }
        } catch {
          elements.qualityWarning.classList.remove('hidden');
          elements.includeArticle.checked = false;
        }
      }
    }
  } catch (err) {
    console.error('Failed to query active tab:', err);
    elements.pageTitle.textContent = 'Unable to read active tab';
  }
  await lookupPromise;

  elements.coverThumb.addEventListener('error', () => {
    elements.coverPreview.classList.add('hidden');
    coverImageUrl = '';
  });

  elements.removeCoverBtn.addEventListener('click', () => {
    coverImageUrl = '';
    elements.coverThumb.removeAttribute('src');
    elements.coverPreview.classList.add('hidden');
  });

  // Fallback action buttons when qualityWarning triggers
  elements.fallbackSelectionBtn.addEventListener('click', () => {
    if (currentSelection) {
      elements.includeArticle.checked = false;
      if (!elements.cardNote.value.includes(currentSelection)) {
        elements.cardNote.value = elements.cardNote.value
          ? `${elements.cardNote.value}

"${currentSelection}"`
          : `"${currentSelection}"`;
      }
      elements.qualityWarning.classList.add('hidden');
      showToast('已切换为保存选中文本', 'success');
    }
  });

  elements.fallbackUrlBtn.addEventListener('click', () => {
    elements.includeArticle.checked = false;
    elements.qualityWarning.classList.add('hidden');
    showToast('已切换为仅存链接与摘要', 'success');
  });

  elements.toggleSettingsBtn.addEventListener('click', () => {
    const isSettingsHidden = elements.settingsView.classList.contains('hidden');
    if (isSettingsHidden) {
      elements.captureView.classList.add('hidden');
      elements.settingsView.classList.remove('hidden');
    } else {
      elements.settingsView.classList.add('hidden');
      elements.captureView.classList.remove('hidden');
    }
  });

  elements.testConnBtn.addEventListener('click', async () => {
    const url = elements.serverUrlInput.value.trim().replace(/\/+$/, '');
    const token = elements.serverTokenInput.value.trim();

    if (!url) {
      showToast('Please enter a server URL', 'error');
      return;
    }

    elements.testConnBtn.textContent = 'Testing...';
    const result = await checkConnection(url, token);
    elements.testConnBtn.textContent = 'Test Connection';
    showToast(result.message, result.ok ? 'success' : 'error');
  });

  elements.saveSettingsBtn.addEventListener('click', async () => {
    const url = elements.serverUrlInput.value.trim();
    const token = elements.serverTokenInput.value.trim();

    await saveConfig(url, token);
    const result = await checkConnection(url, token);
    showToast(result.ok ? 'Settings saved & connected!' : `Saved, but: ${result.message}`, result.ok ? 'success' : 'error');

    if (result.ok) {
      if (activeTab && activeTab.url) {
        await lookupDuplicate(url.replace(/\/+$/, ''), token, activeTab.url);
      }
      setTimeout(() => {
        elements.settingsView.classList.add('hidden');
        elements.captureView.classList.remove('hidden');
      }, 600);
    }
  });

  elements.captureForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (lookupState === 'pending') {
      showToast('正在检查是否已收藏，请稍候…', 'error');
      return;
    }

    const cfg = await getConfig();
    if (!cfg.serverUrl) {
      showToast('Please configure your Sparkkeep Server URL first', 'error');
      elements.captureView.classList.add('hidden');
      elements.settingsView.classList.remove('hidden');
      return;
    }

    const title = (articleClip && articleClip.title) || (activeTab ? activeTab.title : elements.pageTitle.textContent);
    const url = activeTab ? activeTab.url : elements.pageUrl.textContent;
    const horizon = elements.cardHorizon.value;
    const tags = elements.cardTags.value
      .split(',')
      .map((t) => t.trim().replace(/^#/, ''))
      .filter(Boolean);
    const note = elements.cardNote.value.trim();
    const includeArticle = elements.includeArticle ? elements.includeArticle.checked : true;
    let duplicateMode = getSelectedDuplicateMode();
    if (lookupState === 'failed' && (!duplicateInfo || !duplicateInfo.found)) {
      // Lookup failed earlier: retry once instead of silently falling through to auto.
      if (lookupTarget) {
        await lookupDuplicate(lookupTarget.serverUrl, lookupTarget.token, lookupTarget.pageUrl);
      }
      if (lookupState === 'failed') {
        showToast('无法确认是否已收藏（查重失败），未保存。请检查连接后重试。', 'error');
        return;
      }
      if (duplicateInfo && duplicateInfo.found) {
        showToast('此页面已收藏过，请选择“覆盖更新正文”或“另存为新条目”。', 'error');
        return;
      }
      duplicateMode = getSelectedDuplicateMode();
    }

    let combinedNote = note;
    if (currentSelection && !combinedNote.includes(currentSelection)) {
      combinedNote = combinedNote
        ? `${combinedNote}

Quote:
"${currentSelection}"`
        : `Quote:
"${currentSelection}"`;
    }

    const payload = {
      url,
      title,
      caption: combinedNote,
      horizon,
      tags,
      duplicate_mode: duplicateMode,
    };

    if (duplicateMode === 'update') {
      payload.reanalyze = Boolean(elements.reanalyzeCheckbox.checked);
    }

    if (coverImageUrl) {
      payload.cover_image = coverImageUrl;
    }

    if (includeArticle && articleClip && articleClip.html) {
      payload.article_html = articleClip.html;
      payload.article_truncated = Boolean(articleClip.truncated);
    }

    let finalPayload = payload;
    if (self.SparkkeepPayload) {
      const fit = self.SparkkeepPayload.fitPayloadToLimit(payload);
      if (!fit.fits) {
        showToast('内容过大，无法发送（超过 900 KB 上限）。', 'error');
        return;
      }
      finalPayload = fit.payload;
      if (fit.truncated) {
        elements.articleTruncatedNote.classList.remove('hidden');
      }
    }

    elements.submitBtn.disabled = true;
    const prevLabel = elements.submitBtnLabel.textContent;
    elements.submitBtnLabel.textContent = 'Saving...';

    try {
      const res = await fetch(`${cfg.serverUrl}/api/v1/capture`, {
        method: 'POST',
        headers: buildHeaders(cfg.token, true),
        credentials: 'include',
        body: JSON.stringify(finalPayload),
      });

      const body = await parseJsonSafe(res);
      if (res.ok && body && body.ok && body.duplicate) {
        // Server found an existing capture under auto mode and did not save.
        applyDuplicateInfo({
          found: true,
          title: body.title,
          has_article: Boolean(body.has_article),
          card_id: Array.isArray(body.card_ids) ? body.card_ids[0] : undefined,
          capture_id: body.capture_id,
        });
        lookupState = 'done';
        showToast('此页面已收藏过，本次未保存。请选择“覆盖更新正文”或“另存为新条目”后再保存。', 'error');
        elements.submitBtn.disabled = false;
        elements.submitBtnLabel.textContent = prevLabel;
        return;
      }
      if (res.ok && body && body.ok) {
        const msg = body.updated
          ? '已更新正文快照！（原备注与标签已保留，本次新备注已追加）'
          : (body.article_truncated ? '已保存（正文过长已安全截断）' : 'Spark captured!');
        showToast(msg, 'success');
        setTimeout(() => window.close(), 1100);
      } else {
        const err = classifyApiError(res, body);
        showToast(err.message, 'error');
        elements.submitBtn.disabled = false;
        elements.submitBtnLabel.textContent = prevLabel;
      }
    } catch {
      showToast('无法连接服务器：请检查网络或 Server URL。', 'error');
      elements.submitBtn.disabled = false;
      elements.submitBtnLabel.textContent = prevLabel;
    }
  });

  // Initial lookup (if any) has settled and the submit handler is attached.
  refreshSubmitAvailability();

  document.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      if (!elements.captureView.classList.contains('hidden')) {
        elements.captureForm.requestSubmit();
      }
    }
  });
});
