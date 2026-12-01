/*
 * Pigeon Hato Online - content script (isolated world)
 *
 * Responsibilities:
 *  - inject the page-world game hook
 *  - WebSocket connection to the Go server (matchmaking, signaling, anti-cheat)
 *  - WebRTC DataChannel mesh (authoritative state travels peer-to-peer)
 *  - floating UI
 */
(() => {
  'use strict';

  const CHANNEL = 'pigeon-hato-net-v1';
  const BRIDGE_TOKEN = (globalThis.crypto && crypto.randomUUID)
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2);
  const PROTOCOL_VERSION = 1;
  const RTC_CONFIG = { iceServers: [{ urls: 'stun:stun.l.google.com:19302' }] };
  const MAX_SNAPSHOT_BYTES = 96 * 1024;

  let pageReady = false;
  let settings = { server: 'ws://localhost:5000', name: '鳩' + Math.floor(Math.random() * 1000) };
  let ui = null;
  const net = new GameNet();

  /* ------------------------------------------------------------------ */
  /* Page bridge                                                         */
  /* ------------------------------------------------------------------ */

  function toPage(type, payload = {}) {
    window.postMessage({ channel: CHANNEL, token: BRIDGE_TOKEN, direction: 'cs->page', type, payload }, '*');
  }

  window.addEventListener('message', (event) => {
    if (event.source !== window) return;
    const data = event.data;
    if (!data || data.channel !== CHANNEL || data.token !== BRIDGE_TOKEN) return;
    if (data.direction !== 'page->cs') return;
    onPageMessage(data.type, data.payload || {});
  });

  function onPageMessage(type, payload) {
    switch (type) {
      case 'ready':
        pageReady = true;
        toPage('set_mode', { host: net.isHost(), snapshot: net.lastSnapshot });
        log('ゲームに接続しました');
        break;
      case 'input':
        net.sendInput(payload);
        break;
      case 'snapshot':
        net.onHostSnapshot(payload);
        break;
      case 'log':
        log(String(payload.message || ''));
        break;
      default:
        break;
    }
  }

  function sendToPage(type, payload) {
    if (!pageReady) {
      setTimeout(() => sendToPage(type, payload), 50);
      return;
    }
    toPage(type, payload);
  }

  function injectGameHook() {
    const script = document.createElement('script');
    script.src = chrome.runtime.getURL('inject.js') + '?t=' + encodeURIComponent(BRIDGE_TOKEN);
    script.async = false;
    (document.head || document.documentElement).appendChild(script);
    script.addEventListener('load', () => script.remove());
  }

  /* ------------------------------------------------------------------ */
  /* Networking                                                          */
  /* ------------------------------------------------------------------ */

  function GameNet() {
    this.ws = null;
    this.playerId = 0;
    this.room = null;
    this.hostId = 0;
    this.peers = new Map(); // playerId -> { pc, channel, name }
    this.seenInputs = new Set();
    this.lastSnapshot = null;
    this.lastReceivedTick = 0;
    this.lastAttest = { tick: 0, hash: '' };
    this.lastDC_send = 0;
    this.lastReport = 0;
    this.connecting = false;
    this.heartbeat = null;
  }

  GameNet.prototype.isHost = function () {
    return this.playerId !== 0 && this.hostId === this.playerId;
  };

  GameNet.prototype.normalizeBase = function (base) {
    base = String(base || '').trim().replace(/\/+$/, '');
    if (!/^wss?:\/\//i.test(base)) base = 'ws://' + base;
    return base.replace(/\/ws$/, '');
  };

  GameNet.prototype.connect = async function () {
    if (this.connecting || (this.ws && this.ws.readyState <= 1)) return;
    const base = this.normalizeBase(settings.server);
    this.connecting = true;
    setStatus('接続中...');
    try {
      const httpBase = base.replace(/^ws/i, 'http');
      const res = await fetch(httpBase + '/api/session', { method: 'POST', cache: 'no-store' });
      if (!res.ok) throw new Error('セッション取得失敗 (HTTP ' + res.status + ')');
      const session = await res.json();
      if (!session || typeof session.token !== 'string') throw new Error('不正なセッション応答');

      const ws = new WebSocket(base + '/ws');
      this.ws = ws;
      ws.onopen = () => {
        this.connecting = false;
        this.send({ type: 'hello', token: session.token, version: PROTOCOL_VERSION, name: settings.name });
        setStatus('サーバー接続済み');
      };
      ws.onmessage = (e) => {
        let msg;
        try { msg = JSON.parse(e.data); } catch (_) { return; }
        this.onServer(msg);
      };
      ws.onclose = () => {
        this.connecting = false;
        this.resetRoom();
        setStatus('未接続');
        ui && ui.update();
      };
      ws.onerror = () => log('WebSocket エラー');
    } catch (err) {
      this.connecting = false;
      setStatus('接続失敗');
      log(err.message || String(err));
    }
  };

  GameNet.prototype.disconnect = function () {
    if (this.heartbeat) clearInterval(this.heartbeat);
    this.heartbeat = null;
    this.peers.forEach((p) => { try { p.pc.close(); } catch (_) {} });
    this.peers.clear();
    if (this.ws) this.ws.close();
    this.ws = null;
    this.playerId = 0;
  };

  GameNet.prototype.send = function (msg) {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(msg));
    return true;
  };

  GameNet.prototype.sendInput = function (input) {
    if (!this.room) return;
    const nonce = input.nonce || makeNonce();
    const payload = {
      type: 'input',
      nonce,
      kind: input.kind === 'move' ? 'move' : 'click',
      x: Number(input.x),
      y: Number(input.y),
      ct: Date.now()
    };
    if (!Number.isFinite(payload.x) || !Number.isFinite(payload.y)) return;
    if (this.isHost()) this.seenInputs.add(nonce); // host already applied optimistically
    this.send(payload);
  };

  GameNet.prototype.onHostSnapshot = function (snap) {
    if (!this.isHost() || !snap) return;
    if (this.lastSnapshot && snap.tick < this.lastSnapshot.tick) return;
    this.lastSnapshot = snap;
    const now = performance.now();
    if (now - this.lastDC_send >= 30) {
      const wire = JSON.stringify({ type: 'state', from: this.playerId, snapshot: snap });
      this.peers.forEach((peer) => {
        if (peer.channel && peer.channel.readyState === 'open' && peer.channel.bufferedAmount < 256 * 1024) {
          try { peer.channel.send(wire); } catch (_) {}
        }
      });
      this.lastDC_send = now;
    }
    if (now - this.lastReport >= 160) {
      this.send({
        type: 'state_report',
        snapshot: { tick: snap.tick, p: snap.p, f: snap.f, lookie: snap.lookie, hash: snap.hash }
      });
      this.lastReport = now;
    }
  };

  GameNet.prototype.onServer = function (msg) {
    switch (msg.type) {
      case 'welcome':
        this.playerId = msg.player_id >>> 0;
        setStatus('プレイヤー #' + this.playerId);
        break;
      case 'room_state': {
        this.room = msg.room || null;
        this.hostId = this.room ? this.room.host_id >>> 0 : 0;
        const peers = msg.peers || [];
        peers.forEach((p) => this.ensurePeer(p.id >>> 0));
        this.maybeOffer();
        const host = this.isHost();
        // Keep the last rendered snapshot when promoted so that the new host
        // continues the same authoritative timeline (server checks tick order).
        sendToPage('set_mode', { host: host, snapshot: host ? this.lastSnapshot : null });
        ui && ui.update();
        break;
      }
      case 'peer_joined': {
        if (this.room) this.room.players = msg.peers || this.room.players;
        this.hostId = msg.host_id >>> 0;
        const id = msg.peer && (msg.peer.id >>> 0);
        if (id) this.ensurePeer(id);
        this.maybeOffer();
        ui && ui.update();
        break;
      }
      case 'peer_left': {
        if (this.room) this.room.players = msg.peers || this.room.players;
        this.hostId = msg.host_id >>> 0;
        const id = msg.peer && (msg.peer.id >>> 0);
        const peer = this.peers.get(id);
        if (peer) { try { peer.pc.close(); } catch (_) {} this.peers.delete(id); }
        ui && ui.update();
        break;
      }
      case 'host_change': {
        this.hostId = msg.host_id >>> 0;
        if (msg.snapshot) this.lastSnapshot = msg.snapshot;
        sendToPage('set_mode', {
          host: this.isHost(),
          snapshot: msg.snapshot || (this.isHost() ? this.lastSnapshot : null)
        });
        log(this.isHost() ? 'あなたがホストになりました' : 'ホストが変更されました');
        ui && ui.update();
        break;
      }
      case 'signal':
        this.handleSignal(msg.from >>> 0, msg.data);
        break;
      case 'input': {
        const input = msg;
        if (!this.isHost()) break;
        if (input.nonce && this.seenInputs.has(input.nonce)) break;
        if (input.nonce) {
          this.seenInputs.add(input.nonce);
          if (this.seenInputs.size > 4096) this.seenInputs.clear();
        }
        sendToPage('apply_input', { kind: input.kind, x: input.x, y: input.y });
        break;
      }
      case 'state_ack':
        break;
      case 'warning':
        if (msg.reason === 'created room') break;
        log('警告: ' + msg.reason + ' (' + msg.strikes + ')');
        break;
      case 'notice':
        log(msg.reason || '');
        break;
      case 'kick':
        log('退出させられました: ' + msg.reason);
        this.disconnect();
        setStatus('キックされました');
        break;
      case 'ping':
        this.send({ type: 'pong', tms: msg.tms });
        break;
      case 'error':
        log('エラー: ' + (msg.message || msg.code));
        break;
      case 'left':
        this.resetRoom();
        ui && ui.update();
        break;
      default:
        break;
    }
  };

  GameNet.prototype.resetRoom = function () {
    this.room = null;
    this.hostId = 0;
    this.lastSnapshot = null;
    this.lastReceivedTick = 0;
    this.seenInputs.clear();
    this.peers.forEach((p) => { try { p.pc.close(); } catch (_) {} });
    this.peers.clear();
    sendToPage('set_mode', { host: false, snapshot: null });
  };

  GameNet.prototype.getPC = function (peerId) {
    let peer = this.peers.get(peerId);
    if (peer) return peer;
    const pc = new RTCPeerConnection(RTC_CONFIG);
    peer = { pc, channel: null, pendingCandidates: [] };
    this.peers.set(peerId, peer);
    pc.onicecandidate = (e) => {
      if (e.candidate) {
        this.send({
          type: 'signal',
          to: peerId,
          data: { type: 'candidate', candidate: e.candidate.candidate, mid: e.candidate.sdpMid || '' }
        });
      }
    };
    pc.ondatachannel = (e) => this.bindChannel(peerId, e.channel);
    pc.onconnectionstatechange = () => {
      if (pc.connectionState === 'failed' || pc.connectionState === 'closed') {
        try { pc.close(); } catch (_) {}
        this.peers.delete(peerId);
      }
    };
    return peer;
  };

  GameNet.prototype.bindChannel = function (peerId, channel) {
    const peer = this.peers.get(peerId);
    if (!peer) return;
    peer.channel = channel;
    channel.onopen = () => log('P2P接続: #' + peerId);
    channel.onmessage = (e) => {
      let msg;
      try { msg = JSON.parse(e.data); } catch (_) { return; }
      if (msg.type === 'state') this.onPeerState(peerId, msg);
      else if (msg.type === 'ping') {
        try { channel.send(JSON.stringify({ type: 'pong', from: this.playerId })); } catch (_) {}
      }
    };
  };

  GameNet.prototype.maybeOffer = function () {
    if (!this.room || !this.playerId) return;
    const peers = this.room.players || [];
    // The older (smaller) player id always creates the offer => no glare.
    peers.forEach((p) => {
      const id = p.id >>> 0;
      if (id === this.playerId || id > this.playerId) return;
      const peer = this.peers.get(id);
      if (!peer || peer.channel || peer.offering) return;
      peer.offering = true;
      try {
        const pc = this.getPC(id);
        const channel = pc.pc.createDataChannel('pigeon', { ordered: true });
        this.bindChannel(id, channel);
        pc.pc.createOffer().then((offer) => {
          return pc.pc.setLocalDescription(offer).then(() => {
            this.send({ type: 'signal', to: id, data: { type: 'offer', sdp: offer.sdp } });
          });
        }).catch((err) => log('offer 失敗: ' + err.message));
      } catch (err) {
        log('offer 失敗: ' + err.message);
      }
    });
  };

  GameNet.prototype.handleSignal = async function (from, data) {
    if (!data || !data.type) return;
    const peer = this.getPC(from);
    try {
      if (data.type === 'offer') {
        await peer.pc.setRemoteDescription({ type: 'offer', sdp: data.sdp });
        await this.flushCandidates(peer);
        const answer = await peer.pc.createAnswer();
        await peer.pc.setLocalDescription(answer);
        this.send({ type: 'signal', to: from, data: { type: 'answer', sdp: answer.sdp } });
      } else if (data.type === 'answer') {
        if (peer.pc.signalingState === 'have-local-offer') {
          await peer.pc.setRemoteDescription({ type: 'answer', sdp: data.sdp });
          await this.flushCandidates(peer);
        }
      } else if (data.type === 'candidate') {
        if (!data.candidate) return;
        if (peer.pc.remoteDescription) {
          await peer.pc.addIceCandidate({ candidate: data.candidate, sdpMid: data.mid || undefined });
        } else {
          peer.pendingCandidates.push({ candidate: data.candidate, sdpMid: data.mid || undefined });
        }
      }
    } catch (err) {
      log('signal 処理失敗: ' + err.message);
    }
  };

  GameNet.prototype.flushCandidates = async function (peer) {
    const pending = peer.pendingCandidates || [];
    peer.pendingCandidates = [];
    for (const c of pending) {
      try { await peer.pc.addIceCandidate(c); } catch (_) {}
    }
  };

  GameNet.prototype.onPeerState = function (from, msg) {
    if (from !== this.hostId) return; // only the host may drive the simulation
    const snap = msg.snapshot;
    if (!snap || typeof snap.tick !== 'number') return;
    if (JSON.stringify(snap).length > MAX_SNAPSHOT_BYTES) return;
    if (snap.tick <= this.lastReceivedTick) return;
    this.lastReceivedTick = snap.tick;
    this.lastSnapshot = snap;
    sendToPage('set_state', { snapshot: snap });

    // Attest every snapshot so that the server can compare the exact tick it
    // receives from the host in its periodic state_report.
    if (snap.hash) {
      this.lastAttest = { tick: snap.tick, hash: snap.hash };
      this.send({ type: 'state_attest', tick: snap.tick, hash: snap.hash });
    }
  };

  /* ------------------------------------------------------------------ */
  /* UI                                                                  */
  /* ------------------------------------------------------------------ */

  function setStatus(text) {
    const el = ui && ui.status;
    if (el) el.textContent = text;
    log(text);
  }

  function log(text) {
    if (!ui || !ui.logBox) return;
    const line = document.createElement('div');
    const d = new Date();
    line.textContent = '[' + d.toTimeString().slice(0, 8) + '] ' + text;
    ui.logBox.appendChild(line);
    while (ui.logBox.childElementCount > 80) ui.logBox.removeChild(ui.logBox.firstChild);
    ui.logBox.scrollTop = ui.logBox.scrollHeight;
  }

  function makeNonce() {
    if (crypto && crypto.randomUUID) return crypto.randomUUID().replace(/-/g, '');
    return Math.random().toString(36).slice(2) + Date.now().toString(36);
  }

  function createUI() {
    const root = document.createElement('div');
    root.id = 'pigeon-hato-online-root';
    Object.assign(root.style, {
      position: 'fixed', top: '8px', right: '8px', zIndex: '2147483647',
      font: '12px/1.4 sans-serif'
    });
    const shadow = root.attachShadow({ mode: 'open' });
    shadow.innerHTML = `
      <style>
        .panel{width:250px;background:rgba(18,22,28,.94);color:#eef2f7;border:1px solid #48545f;
          border-radius:8px;box-shadow:0 6px 24px rgba(0,0,0,.35);overflow:hidden}
        .head{padding:7px 10px;background:#2b6cb0;font-weight:bold;display:flex;justify-content:space-between;align-items:center;cursor:pointer}
        .head small{font-weight:normal;opacity:.8}
        .body{padding:9px;display:none}
        .panel.open .body{display:block}
        input{width:100%;box-sizing:border-box;margin:3px 0 6px;padding:5px;border-radius:4px;border:1px solid #667;
          background:#141922;color:#eef2f7;font-size:12px}
        .row{display:flex;gap:5px;margin-bottom:5px}
        button{flex:1;padding:5px;border:0;border-radius:4px;background:#3182ce;color:#fff;cursor:pointer;font-size:12px}
        button.secondary{background:#4a5568}
        button:hover{filter:brightness(1.15)}
        button:disabled{opacity:.45;cursor:not-allowed}
        .status{padding:4px 6px;background:#1a202c;border-radius:4px;margin-bottom:6px;color:#9ae6b4;word-break:break-all}
        .players{list-style:none;margin:4px 0 6px;padding:0;max-height:90px;overflow:auto}
        .players li{padding:2px 4px;border-bottom:1px solid #333}
        .log{height:90px;overflow:auto;background:#0d1117;padding:4px;border-radius:4px;color:#cbd5e0;font-size:11px}
        .tag{color:#f6ad55}
      </style>
      <div class="panel open">
        <div class="head"><span>鳩 協力プレイ</span><small id="fold">▾</small></div>
        <div class="body">
          <div class="status" id="status">未接続</div>
          <input id="server" placeholder="wss://example.com:5000" />
          <input id="name" placeholder="名前" maxlength="24" />
          <div class="row"><button id="connect">サーバー接続</button><button id="disconnect" class="secondary">切断</button></div>
          <div class="row"><button id="quick">クイック参加</button><button id="create">部屋作成</button></div>
          <div class="row"><input id="code" placeholder="部屋コード (6桁)" maxlength="6" style="margin:0"/><button id="join" style="flex:0 0 60px">参加</button></div>
          <ul class="players" id="players"></ul>
          <div class="log" id="logbox"></div>
        </div>
      </div>`;
    (document.body || document.documentElement).appendChild(root);

    const q = (id) => shadow.getElementById(id);
    ui = {
      root, shadow,
      status: q('status'), logBox: q('logbox'), players: q('players'),
      server: q('server'), name: q('name'), code: q('code'),
      update: () => {
        const room = net.room;
        ui.players.innerHTML = '';
        if (!room || !room.players) return;
        room.players.forEach((p) => {
          const li = document.createElement('li');
          const host = p.id === net.hostId ? ' <span class="tag">HOST</span>' : '';
          const me = p.id === net.playerId ? ' (あなた)' : '';
          li.textContent = '#' + p.id + ' ' + p.name + me + host;
          ui.players.appendChild(li);
        });
      }
    };

    q('server').value = settings.server;
    q('name').value = settings.name;
    q('server').addEventListener('change', () => {
      settings.server = q('server').value.trim();
      chrome.storage.sync.set({ server: settings.server });
    });
    q('name').addEventListener('change', () => {
      settings.name = q('name').value.trim() || settings.name;
      chrome.storage.sync.set({ name: settings.name });
    });
    q('connect').addEventListener('click', () => net.connect());
    q('disconnect').addEventListener('click', () => { net.disconnect(); setStatus('未接続'); });
    q('quick').addEventListener('click', () => net.send({ type: 'quick_match', name: settings.name }));
    q('create').addEventListener('click', () => net.send({ type: 'create_room', name: settings.name }));
    q('join').addEventListener('click', () => net.send({ type: 'join_room', code: q('code').value.trim(), name: settings.name }));
    q('fold').addEventListener('click', () => {
      const panel = shadow.querySelector('.panel');
      panel.classList.toggle('open');
      q('fold').textContent = panel.classList.contains('open') ? '▾' : '▸';
    });
  }

  chrome.storage.sync.get(['server', 'name'], (items) => {
    if (items.server) settings.server = items.server;
    if (items.name) settings.name = items.name;
    createUI();
    injectGameHook();
  });
})();
