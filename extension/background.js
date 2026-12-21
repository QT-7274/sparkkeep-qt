// Sparkkeep Web Clipper - Background Service Worker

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

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  const items = await chrome.storage.local.get(['sparkkeep_url', 'sparkkeep_token']);
  const serverUrl = (items.sparkkeep_url || '').replace(/\/+$/, '');
  const token = items.sparkkeep_token;

  if (!serverUrl) {
    chrome.action.openPopup();
    return;
  }

  let payload = {
    url: tab ? tab.url : '',
    title: tab ? tab.title : 'Captured Spark',
  };

  if (info.menuItemId === 'sparkkeep-save-selection' && info.selectionText) {
    payload.text = `Quote:
"${info.selectionText}"`;
  } else if (info.menuItemId === 'sparkkeep-save-link' && info.linkUrl) {
    payload.url = info.linkUrl;
    payload.title = info.selectionText || info.linkUrl;
  } else if (info.menuItemId === 'sparkkeep-save-page' && tab && tab.id) {
    const article = await extractArticle(tab.id);
    if (article && article.html && !article.qualityWarning) {
      payload.article_html = article.html;
      payload.article_truncated = Boolean(article.truncated);
      if (article.title) payload.title = article.title;
    }
  }

  try {
    const headers = { 'Content-Type': 'application/json' };
    if (token) headers['Authorization'] = `Bearer ${token}`;

    const res = await fetch(`${serverUrl}/api/v1/capture`, {
      method: 'POST',
      headers,
      credentials: 'include',
      body: JSON.stringify(payload),
    });

    if (res.ok) {
      chrome.action.setBadgeText({ text: '✓', tabId: tab ? tab.id : undefined });
      chrome.action.setBadgeBackgroundColor({ color: '#10b981' });
      setTimeout(() => {
        chrome.action.setBadgeText({ text: '', tabId: tab ? tab.id : undefined });
      }, 2000);
    } else {
      chrome.action.setBadgeText({ text: '!', tabId: tab ? tab.id : undefined });
      chrome.action.setBadgeBackgroundColor({ color: '#ef4444' });
      setTimeout(() => {
        chrome.action.setBadgeText({ text: '', tabId: tab ? tab.id : undefined });
      }, 2000);
    }
  } catch (err) {
    console.error('Failed to capture context item to Sparkkeep:', err);
  }
});
