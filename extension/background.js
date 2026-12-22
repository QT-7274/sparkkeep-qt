// Sparkkeep Web Clipper - Background Service Worker
importScripts('payload.js');

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create({
    id: 'sparkkeep-save-page',
    title: 'Save Page to Sparkkeep',
    contexts: ['page'],
  });

  chrome.contextMenus.create({
    id: 'sparkkeep-save-selection',
    title: 'Save Quote "%s" to Sparkkeep',
    contexts: ['selection'],
  });

  chrome.contextMenus.create({
    id: 'sparkkeep-save-link',
    title: 'Save Link to Sparkkeep',
    contexts: ['link'],
  });
});

async function extractArticle(tabId) {
  try {
    await chrome.scripting.executeScript({
      target: { tabId },
      files: ['extractor.js'],
    });
    const results = await chrome.scripting.executeScript({
      target: { tabId },
      func: () => (typeof window.__sparkkeepExtractArticle === 'function'
        ? window.__sparkkeepExtractArticle()
        : null),
    });
    return results && results[0] ? results[0].result : null;
  } catch (err) {
    console.warn('context menu extract failed', err);
    return null;
  }
}

function flashBadge(tabId, text, color, title) {
  const target = tabId ? { tabId } : {};
  chrome.action.setBadgeText({ text, ...target });
  chrome.action.setBadgeBackgroundColor({ color, ...target });
  chrome.action.setTitle({ title: title || 'Save to Sparkkeep (Alt+Shift+S)', ...target });
  setTimeout(() => {
    chrome.action.setBadgeText({ text: '', ...target });
    chrome.action.setTitle({ title: 'Save to Sparkkeep (Alt+Shift+S)', ...target });
  }, text === 'dup' ? 5000 : 2000);
}

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  const items = await chrome.storage.local.get(['sparkkeep_url', 'sparkkeep_token']);
  const serverUrl = (items.sparkkeep_url || '').replace(/\/+$/, '');
  const token = items.sparkkeep_token;
  const tabId = tab ? tab.id : undefined;

  if (!serverUrl) {
    chrome.action.openPopup();
    return;
  }

  let payload = {
    url: tab ? tab.url : '',
    title: tab ? tab.title : 'Captured Spark',
    // Ask the server to report duplicates explicitly instead of silently
    // treating an already-saved URL as a successful save.
    duplicate_mode: 'auto',
  };

  if (info.menuItemId === 'sparkkeep-save-selection' && info.selectionText) {
    payload.text = 'Quote:\n"' + info.selectionText + '"';
  } else if (info.menuItemId === 'sparkkeep-save-link' && info.linkUrl) {
    payload.url = info.linkUrl;
    payload.title = info.selectionText || info.linkUrl;
  } else if (info.menuItemId === 'sparkkeep-save-page' && tab && tab.id) {
    const article = await extractArticle(tab.id);
    if (article && article.coverImage) {
      payload.cover_image = article.coverImage;
    }
    if (article && article.html && !article.qualityWarning) {
      payload.article_html = article.html;
      payload.article_truncated = Boolean(article.truncated);
      if (article.title) payload.title = article.title;
    }
  }

  if (self.SparkkeepPayload) {
    const fit = self.SparkkeepPayload.fitPayloadToLimit(payload);
    if (!fit.fits) {
      flashBadge(tabId, '!', '#ef4444', 'Sparkkeep: content too large to save');
      return;
    }
    payload = fit.payload;
  }

  try {
    const headers = { 'Content-Type': 'application/json' };
    if (token) headers['Authorization'] = 'Bearer ' + token;

    const res = await fetch(serverUrl + '/api/v1/capture', {
      method: 'POST',
      headers,
      credentials: 'include',
      body: JSON.stringify(payload),
    });
    let body = null;
    try {
      body = await res.json();
    } catch {
      body = null;
    }

    if (res.ok && body && body.duplicate) {
      // Already saved: nothing was written or updated. Tell the user plainly.
      flashBadge(tabId, 'dup', '#f59e0b', 'Sparkkeep: already saved — not updated. Open the clipper popup to update or save as new.');
    } else if (res.ok && body && body.discarded) {
      flashBadge(tabId, '!', '#ef4444', 'Sparkkeep: discarded by noise gate');
    } else if (res.ok) {
      flashBadge(tabId, '✓', '#10b981', 'Sparkkeep: saved');
    } else {
      flashBadge(tabId, '!', '#ef4444', 'Sparkkeep: save failed (HTTP ' + res.status + ')');
    }
  } catch (err) {
    console.error('Failed to capture context item to Sparkkeep:', err);
    flashBadge(tabId, '!', '#ef4444', 'Sparkkeep: server unreachable');
  }
});
