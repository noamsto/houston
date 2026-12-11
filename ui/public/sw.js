/* houston service worker: notifications only, no fetch handler, no build step. */
'use strict';

var DEFAULT_URL = '/#/fleet';

self.addEventListener('install', function () {
  self.skipWaiting();
});

self.addEventListener('activate', function (event) {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('push', function (event) {
  var payload = {};
  try {
    payload = event.data ? event.data.json() : {};
    if (!payload || typeof payload !== 'object') payload = {};
  } catch (err) {
    payload = {};
  }
  var title = typeof payload.title === 'string' && payload.title ? payload.title : 'houston';
  var body = typeof payload.body === 'string' ? payload.body : '';
  var tag = typeof payload.tag === 'string' && payload.tag ? payload.tag : undefined;
  var url = typeof payload.url === 'string' && payload.url ? payload.url : DEFAULT_URL;
  event.waitUntil(
    self.registration.showNotification(title, {
      body: body,
      tag: tag,
      data: { url: url }
    })
  );
});

self.addEventListener('notificationclick', function (event) {
  event.notification.close();
  var data = event.notification.data || {};
  var url = typeof data.url === 'string' && data.url ? data.url : DEFAULT_URL;
  event.waitUntil(
    self.clients
      .matchAll({ type: 'window', includeUncontrolled: true })
      .then(function (clients) {
        for (var i = 0; i < clients.length; i++) {
          var client = clients[i];
          if (client.url && client.url.length >= url.length && client.url.slice(-url.length) === url) {
            return client.focus();
          }
        }
        return self.clients.openWindow(url);
      })
  );
});
