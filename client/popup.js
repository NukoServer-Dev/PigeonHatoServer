(function () {
  'use strict';
  const server = document.getElementById('server');
  const name = document.getElementById('name');
  chrome.storage.sync.get(['server', 'name'], (items) => {
    server.value = items.server || 'ws://localhost:5000';
    name.value = items.name || '';
  });
  document.getElementById('save').addEventListener('click', () => {
    const value = server.value.trim().replace(/\/+$/, '').replace(/\/ws$/, '');
    chrome.storage.sync.set({ server: value, name: name.value.trim() }, () => {
      chrome.runtime.openOptionsPage();
    });
  });
})();
