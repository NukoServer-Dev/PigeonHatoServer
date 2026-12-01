/*
 * Pigeon Hato Online - page-world game hook.
 *
 * This script runs in the same JS world as main.js / hato.js, so it can read
 * and write the original globals (hato, food, stage, spr, ...). It never talks
 * to the server directly: every network message goes through the isolated
 * content script via a private postMessage bridge.
 */
(function () {
  'use strict';

  var CHANNEL = 'pigeon-hato-net-v1';
  var script = document.currentScript;
  if (!script) {
    var scripts = document.getElementsByTagName('script');
    for (var si = scripts.length - 1; si >= 0; si--) {
      if (/inject\.js/.test(scripts[si].src)) { script = scripts[si]; break; }
    }
  }
  var TOKEN = '';
  try {
    TOKEN = new URL(script.src).searchParams.get('t') || '';
  } catch (_) {}

  function send(type, payload) {
    window.postMessage({ channel: CHANNEL, token: TOKEN, direction: 'page->cs', type: type, payload: payload || {} }, '*');
  }

  window.addEventListener('message', function (e) {
    if (e.source !== window) return;
    var d = e.data;
    if (!d || d.channel !== CHANNEL || d.token !== TOKEN || d.direction !== 'cs->page') return;
    handleCommand(d.type, d.payload || {});
  });

  var mode = 'solo'; // solo | host | peer
  var tick = 0;
  var origTimer = null, origClick = null, origMove = null, origLogoClick = null;
  var lastMoveAt = 0, lastMoveX = -999, lastMoveY = -999;
  var lastSentTick = -1;
  var hooked = false;

  function log(msg) { send('log', { message: msg }); }

  function handleCommand(type, payload) {
    switch (type) {
      case 'set_mode':
        setMode(payload.host ? 'host' : 'peer', payload.snapshot || null);
        break;
      case 'set_state':
        applySnapshot(payload.snapshot);
        break;
      case 'apply_input':
        if (mode === 'host') applyInput(payload.kind, payload.x, payload.y);
        break;
      default:
        break;
    }
  }

  function setMode(next, snapshot) {
    if (mode === next && !snapshot) return;
    mode = next;
    if (snapshot) applySnapshot(snapshot);
    if (next === 'host') {
      // Start a fresh authoritative timeline only when promoted without state.
      if (!snapshot) tick = 0;
      log('ローカルシミュレーションを開始しました');
    } else {
      log('ホストの状態を表示します');
    }
  }

  window.addEventListener('load', function () {
    // init() is registered by main.js as another load listener; defer one turn
    // so that click_func / timer_func / the arrays are already initialized.
    setTimeout(hookGame, 0);
  });

  function hookGame() {
    if (hooked || typeof window.game_main !== 'function') return;
    hooked = true;
    origTimer = window.timer_func || window.game_main;
    origClick = window.click_func;
    origMove = window.move_func;
    origLogoClick = window.logo_click;

    // Never leave the game page because somebody clicked the logo.
    window.logo_click = function () {
      if (mode === 'solo' && origLogoClick) return origLogoClick();
      return true;
    };

    window.click_func = function (e) {
      if (mode === 'solo') {
        if (origClick) origClick(e);
        return;
      }
      var x = stage.mouseX, y = stage.mouseY;
      if (x < 0 || x > view.w || y < 0 || y > view.h) return;
      sendInput('click', x, y);
    };

    window.move_func = function (e) {
      if (mode === 'solo') {
        if (origMove) origMove(e);
        return;
      }
      var x = stage.mouseX, y = stage.mouseY;
      if (x < 0 || x > view.w || y < 0 || y > view.h) return;
      var now = Date.now();
      if (now - lastMoveAt < 70) return;
      if (Math.abs(x - lastMoveX) + Math.abs(y - lastMoveY) < 12) return;
      lastMoveAt = now; lastMoveX = x; lastMoveY = y;
      sendInput('move', x, y);
    };

    window.timer_func = function () {
      if (mode === 'host') {
        if (origTimer) origTimer();
        tick++;
        if (tick % 2 === 0) captureAndSend();
      } else if (mode === 'peer') {
        renderOnly();
      } else if (origTimer) {
        origTimer();
      }
    };
    send('ready', {});
  }

  function nonce() {
    if (window.crypto && crypto.randomUUID) return crypto.randomUUID().replace(/-/g, '');
    return Math.random().toString(36).slice(2) + Date.now().toString(36);
  }

  function sendInput(kind, x, y) {
    var input = { kind: kind, x: round(x), y: round(y), nonce: nonce() };
    send('input', input);
    if (mode === 'host') applyInput(kind, x, y);
  }

  function round(v) { return Math.round(v * 100) / 100; }

  /* ------------------------- authoritative host actions ---------------- */

  function applyInput(kind, x, y) {
    try {
      scareAt(x, y);
      if (kind === 'click') feedAt(x, y);
    } catch (err) {
      log('入力適用エラー: ' + err.message);
    }
  }

  // Copied from main.js:scare_pigeon(), with explicit coordinates.
  function scareAt(mx, my) {
    if (mx < 0 || mx > view.w || my < 0 || my > view.h) return;
    for (var i = 0; i < pmax; i++) {
      if (!hato[i].exist || hato[i].run > 0) continue;
      var abx = Math.abs(mx - hato[i].x);
      var aby = Math.abs(my - hato[i].y);
      if (abx > 80 || aby > 80) continue;
      hato[i].run = 1;
      var dir = get_dir(hato[i].x - mx, hato[i].y - my);
      var spd = (Math.random() * 3 < 1) ? 3 : 2;
      start_walk(i, dir, spd);
    }
  }

  // Copied from main.js:feed(), with explicit coordinates.
  function feedAt(mx, my) {
    if (mx < 0 || mx > view.w || my < 0 || my > view.h) return;
    var n = food_num;
    food[n].stat = 1;
    food[n].pea = 5;
    var ox = view.w / 2;
    var oy = my;
    food[n].ax = (mx - ox) / aircntmax;
    food[n].ay = (my - oy) / aircntmax;
    food[n].x = ox;
    food[n].g = gstart;
    food[n].cnt = 0;
    var y = 0, g = gstart;
    for (var i = 0; i < aircntmax; i++) { y += g; g += gadd; }
    food[n].y = oy - y;
    food_num++;
    if (food_num >= fmax) food_num = 0;
  }

  /* ------------------------------- snapshot ---------------------------- */

  function captureAndSend() {
    if (!hooked || typeof hato === 'undefined' || typeof food === 'undefined') return;
    var snap = { tick: tick >>> 0, p: [], f: [], lookie: lookie | 0, hash: '' };
    var i;
    for (i = 0; i < pmax; i++) {
      var h = hato[i];
      snap.p.push([
        h.exist ? 1 : 0, round(h.x), round(h.y), h.stat | 0, round(h.cnt), round(h.cnt_max),
        h.run | 0, h.dir | 0, h.frame | 0, round(h.spd), h.eat_stat | 0, h.fn | 0, h.pat | 0
      ]);
    }
    for (i = 0; i < fmax; i++) {
      var f = food[i];
      snap.f.push([
        f.stat | 0, round(f.x), round(f.y), round(f.cnt), f.pea | 0,
        round(f.ax || 0), round(f.ay || 0), round(f.g || 0)
      ]);
    }
    var text = canonical(snap);
    if (window.crypto && crypto.subtle && window.TextEncoder) {
      crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)).then(function (buf) {
        snap.hash = hex(new Uint8Array(buf));
        if (snap.tick >= lastSentTick) { lastSentTick = snap.tick; send('snapshot', snap); }
      }).catch(function () {
        snap.hash = '0'.repeat(64);
        if (snap.tick >= lastSentTick) { lastSentTick = snap.tick; send('snapshot', snap); }
      });
    } else {
      snap.hash = '0'.repeat(64);
      if (snap.tick >= lastSentTick) { lastSentTick = snap.tick; send('snapshot', snap); }
    }
  }

  function canonical(s) {
    var out = String(s.tick) + '|';
    var i, j;
    for (i = 0; i < s.p.length; i++) {
      for (j = 0; j < s.p[i].length; j++) {
        if (j) out += ',';
        out += Number(s.p[i][j]).toFixed(2);
      }
      out += ';';
    }
    out += '|';
    for (i = 0; i < s.f.length; i++) {
      for (j = 0; j < s.f[i].length; j++) {
        if (j) out += ',';
        out += Number(s.f[i][j]).toFixed(2);
      }
      out += ';';
    }
    return out + '|' + String(s.lookie);
  }

  function hex(bytes) {
    var s = '';
    for (var i = 0; i < bytes.length; i++) s += ('0' + bytes[i].toString(16)).slice(-2);
    return s;
  }

  function applySnapshot(snap) {
    if (!snap || !snap.p || !snap.f || typeof hato === 'undefined' || typeof food === 'undefined') return;
    var i, row, h, f;
    for (i = 0; i < pmax; i++) {
      h = hato[i];
      row = snap.p[i];
      if (!row || row.length < 13) { h.exist = false; continue; }
      h.exist = !!row[0];
      h.x = row[1]; h.y = row[2]; h.stat = row[3]; h.cnt = row[4]; h.cnt_max = row[5];
      h.run = row[6]; h.dir = row[7]; h.frame = row[8]; h.spd = row[9];
      h.eat_stat = row[10]; h.fn = row[11]; h.pat = row[12];
      h.near = -1;
      h.prev = i - 1;
      h.next = i + 1;
    }
    for (i = 0; i < fmax; i++) {
      f = food[i];
      row = snap.f[i];
      if (!row || row.length < 8) { f.stat = 0; continue; }
      f.stat = row[0]; f.x = row[1]; f.y = row[2]; f.cnt = row[3]; f.pea = row[4];
      f.ax = row[5]; f.ay = row[6]; f.g = row[7];
    }
    first = 0;
    lookie = snap.lookie | 0;
    tick = snap.tick | 0;
    renderOnly();
  }

  /* ----------------------------- rendering ----------------------------- */

  // Renders the authoritative snapshot without advancing the simulation.
  // Mirrors the drawing half of main.js:game_main().
  function renderOnly() {
    if (!hooked || typeof stage === 'undefined' || typeof spr === 'undefined') return;
    var i, j;
    var yadd = -20;

    for (i = 0; i < pmax; i++) {
      if (!sprshadow || !sprshadow[i]) continue;
      sprshadow[i].visible = !!hato[i].exist;
      sprshadow[i].gotoAndStop(150);
      sprshadow[i].x = hato[i].x;
      sprshadow[i].y = hato[i].y + yadd;
    }

    var order = [];
    for (i = 0; i < pmax; i++) if (hato[i].exist) order.push(i);
    order.sort(function (a, b) { return hato[a].y - hato[b].y || a - b; });
    for (i = 0; i < pmax; i++) {
      if (!spr || !spr[i]) continue;
      if (i < order.length) {
        var idx = order[i];
        spr[i].gotoAndStop(hato[idx].frame | 0);
        spr[i].x = hato[idx].x;
        spr[i].y = hato[idx].y + yadd;
        spr[i].scaleX = dirscale[hato[idx].dir] || 1;
        spr[i].visible = true;
      } else {
        spr[i].visible = false;
      }
    }

    for (i = 0; i < fmax; i++) {
      if (sprair && sprair[i]) {
        sprair[i].visible = food[i].stat === 1;
        sprair[i].x = food[i].x;
        sprair[i].y = food[i].y;
      }
      if (!sprfood || !sprfood[i]) continue;
      sprfood[i].visible = food[i].stat === 2;
      if (food[i].stat !== 2) continue;
      sprfood[i].x = food[i].x;
      sprfood[i].y = food[i].y;
      var rx = 10, ry = rx * 7 / 10;
      for (j = 0; j < 5; j++) {
        var mc = sprfood[i].getChildAt(j);
        if (!mc) continue;
        var k = 360 * j / 5;
        mc.x = rx * Math.cos(Math.PI * k / 180);
        mc.y = ry * Math.sin(Math.PI * k / 180);
        mc.ax = mc.x; mc.ay = mc.y;
        mc.visible = j < food[i].pea;
      }
    }
    stage.update();
  }
})();
