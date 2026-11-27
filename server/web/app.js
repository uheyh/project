/* NovaRemote 2 — client téléphone */
(() => {
'use strict';

const $ = s => document.querySelector(s);
const $$ = s => [...document.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const native = !!(window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.nova);
const toNative = m => { if (native) try { window.webkit.messageHandlers.nova.postMessage(m); } catch (e) {} };
const haptic = (s = 'light') => toNative({ a: 'haptic', s });

// ---------------- Réglages ----------------
const DEF = { q: 70, w: 1600, fps: 30, mon: -1, sens: 1.4, op: 0.55, natural: true, autokbd: true, stats: false,
  mode: 'tablet', fill: true, ui: 1, favs: [], v: 5 };
let S = Object.assign({}, DEF);
try { Object.assign(S, JSON.parse(localStorage.getItem('nova.settings') || '{}')); } catch (e) {}
if (!S.v || S.v < 5) { S = Object.assign({}, DEF, { favs: S.favs || [] }); }
let CODE = '', DEVICE = native ? 'iPhone' : 'Navigateur';
try { CODE = localStorage.getItem('nova.code') || ''; } catch (e) {}
const save = () => {
  try { localStorage.setItem('nova.settings', JSON.stringify(S)); } catch (e) {}
  toNative({ a: 'save', s: JSON.stringify(S) });
};

// ---------------- Éléments ----------------
const canvas = $('#screen'), ctx = canvas.getContext('2d', { alpha: false });
const stage = $('#stage'), home = $('#home'), homebar = $('#homebar'), padEl = $('#pad');
const keybar = $('#keybar'), kbi = $('#kbi'), statsEl = $('#stats');
document.body.classList.add('wall');

function toast(msg, ms = 2200) {
  const t = $('#toast'); t.textContent = msg; t.classList.add('show');
  clearTimeout(toast._t); toast._t = setTimeout(() => t.classList.remove('show'), ms);
}
function overlay(msg) {
  if (msg) { $('#overlayMsg').textContent = msg; $('#overlay').classList.remove('hidden'); }
  else $('#overlay').classList.add('hidden');
}

// ---------------- Vues ----------------
let view = 'home';
function setView(v) {
  view = v;
  document.body.classList.toggle('v-home', v === 'home');
  document.body.classList.toggle('v-screen', v === 'screen');
  home.classList.toggle('hidden', v !== 'home');
  padEl.classList.toggle('hidden', !(v === 'screen' && S.mode === 'pad'));
  if (v === 'home') { closeKeyboard(); renderHome(); }
  else send({ t: 'refresh' });
}

// ---------------- Connexion ----------------
let ws = null, connected = false, wantConnected = false, retryTimer = null, isRemote = false;
let frameW = 0, frameH = 0, monitors = [], sys = {}, apps = [], phoneScreen = false;
const st = { frames: 0, bytes: 0, fps: 0, kbps: 0, ping: 0 };

const wsURL = () => (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/ws';
const send = o => { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); };
const fmtCode = c => { c = c.toUpperCase().replace(/[^A-Z0-9]/g, ''); return c.length === 12 ? c.replace(/(.{4})(.{4})(.{4})/, '$1-$2-$3') : c; };

function connect() {
  if (!CODE) { showLogin(''); return; }
  wantConnected = true;
  overlay('Connexion à ton PC…');
  try { ws = new WebSocket(wsURL()); } catch (e) { fail('Connexion impossible'); return; }
  ws.binaryType = 'arraybuffer';
  ws.onopen = () => send({ t: 'auth', code: CODE, dev: DEVICE });
  ws.onmessage = ev => { if (typeof ev.data === 'string') onJSON(JSON.parse(ev.data)); else onFrame(ev.data); };
  ws.onclose = () => {
    const was = connected; connected = false; ws = null;
    if (!wantConnected) return;
    overlay(was ? 'Connexion perdue… reconnexion' : 'Recherche du PC…');
    clearTimeout(retryTimer);
    retryTimer = setTimeout(connect, was ? 1000 : 2500);
  };
}
function fail(msg) {
  wantConnected = false; overlay(null);
  if (ws) try { ws.close(); } catch (e) {}
  showLogin(msg);
}
function disconnect() {
  wantConnected = false; clearTimeout(retryTimer);
  if (ws) try { ws.close(); } catch (e) {}
  closeKeyboard(); closeCC();
  if (native) toNative({ a: 'exit' }); else showLogin('');
}
function showLogin(err) {
  if (native && !err) { toNative({ a: 'exit' }); return; }
  $('#login').classList.remove('hidden');
  [stage, home, homebar, padEl, keybar, statsEl, $('#cc'), $('#switcher'), $('#settings')].forEach(e => e.classList.add('hidden'));
  $('#code').value = fmtCode(CODE);
  $('#loginErr').textContent = err || '';
}

function onJSON(m) {
  switch (m.t) {
    case 'hello':
      connected = true; overlay(null); isRemote = !!m.remote;
      try { localStorage.setItem('nova.code', CODE); } catch (e) {}
      monitors = m.mons || [];
      $('#login').classList.add('hidden');
      stage.classList.remove('hidden'); homebar.classList.remove('hidden');
      $('#pcname').textContent = $('#wName').textContent = m.name || 'PC';
      $('#netBadge').textContent = isRemote ? 'Internet' : 'Wi-Fi';
      fillMonitors(); sendCfg(); setMode(S.mode, true); applyStats();
      sendPhone(); send({ t: 'apps' });
      if (!onJSON.seen) { onJSON.seen = true; setView('home'); }
      else setView(view);
      break;
    case 'err':
      if (m.code === 'auth') { CODE = ''; try { localStorage.removeItem('nova.code'); } catch (e) {} toNative({ a: 'badcode' }); fail(m.m || 'Code incorrect'); }
      else toast(m.m || 'Erreur');
      break;
    case 'pong': st.ping = Math.round(performance.now() - m.ts); break;
    case 'sys': sys = m; phoneScreen = !!m.phoneScreen; renderStatus(); break;
    case 'apps': apps = m.list || []; renderHome(); break;
    case 'wins': renderSwitcher(m.list || []); break;
    case 'mons': monitors = m.mons || []; fillMonitors(); break;
    case 'vdisp':
      if (m.ok) { phoneScreen = true; renderStatus(); if (S.mon >= 0) sendCfg(); }
      else if (m.m) toast('Écran téléphone : ' + m.m);
      break;
    case 'clip':
      if (native) { toNative({ a: 'clip', s: m.s || '' }); toast(m.s ? 'Copié dans l’iPhone' : 'Le presse-papiers du PC est vide'); }
      else if (navigator.clipboard) navigator.clipboard.writeText(m.s || '').then(() => toast('Copié'), () => toast('Texte du PC : ' + (m.s || '').slice(0, 80), 5000));
      break;
    case 'toast': toast(m.m); break;
    case 'kbd':
      if (view !== 'screen') break;
      if (m.show && S.autokbd && !kbdOpen) { if (native) openKeyboard(true); else showKbHint(); }
      if (!m.show) { hideKbHint(); if (kbdAuto) closeKeyboard(); }
      break;
  }
}

// ---------------- Images ----------------
let decoding = false; const queue = [];
function onFrame(buf) {
  st.bytes += buf.byteLength; queue.push(buf);
  if (queue.length > 2) { queue.shift(); send({ t: 'ack' }); }
  if (!decoding) drain();
}
function sizeFrame(w, h) {
  if (w === frameW && h === frameH) return;
  frameW = canvas.width = w; frameH = canvas.height = h;
  canvas.style.width = w + 'px'; canvas.style.height = h + 'px';
  autoZoom();
}
async function drain() {
  decoding = true;
  while (queue.length) {
    const buf = queue.shift();
    try {
      const bmp = await createImageBitmap(new Blob([buf], { type: 'image/jpeg' }));
      sizeFrame(bmp.width, bmp.height); ctx.drawImage(bmp, 0, 0); bmp.close && bmp.close(); st.frames++;
    } catch (e) {
      await new Promise(res => {
        const img = new Image(), url = URL.createObjectURL(new Blob([buf], { type: 'image/jpeg' }));
        img.onload = () => { sizeFrame(img.width, img.height); ctx.drawImage(img, 0, 0); URL.revokeObjectURL(url); st.frames++; res(); };
        img.onerror = () => { URL.revokeObjectURL(url); res(); };
        img.src = url;
      });
    }
    send({ t: 'ack' });
  }
  decoding = false;
}
setInterval(() => {
  st.fps = st.frames; st.kbps = Math.round(st.bytes / 1024); st.frames = 0; st.bytes = 0;
  if (connected) send({ t: 'ping', ts: performance.now() });
  if (S.stats) statsEl.textContent = `${st.fps} img/s · ${st.ping} ms · ${st.kbps} Ko/s`;
  const d = new Date(); $('#clock').textContent = d.toLocaleTimeString('fr-FR', { hour: '2-digit', minute: '2-digit' });
}, 1000);
function applyStats() { statsEl.classList.toggle('hidden', !S.stats || !connected); }

// ---------------- Zoom de l'image ----------------
const vw = { z: 1, tx: 0, ty: 0, k: 1, X: 0, Y: 0, base: 1, ox: 0, oy: 0 };
function layout() {
  if (!frameW) return;
  const sw = innerWidth, sh = innerHeight;
  vw.base = Math.min(sw / frameW, sh / frameH);
  vw.ox = (sw - frameW * vw.base) / 2; vw.oy = (sh - frameH * vw.base) / 2;
  vw.k = vw.base * vw.z;
  let X = vw.ox + vw.tx, Y = vw.oy + vw.ty;
  const w = frameW * vw.k, h = frameH * vw.k;
  X = w <= sw ? (sw - w) / 2 : Math.min(0, Math.max(sw - w, X));
  Y = h <= sh ? (sh - h) / 2 : Math.min(0, Math.max(sh - h, Y));
  vw.X = X; vw.Y = Y; vw.tx = X - vw.ox; vw.ty = Y - vw.oy;
  canvas.style.transform = `translate(${X}px,${Y}px) scale(${vw.k})`;
}
function zoomAt(cx, cy, z) {
  z = Math.max(1, Math.min(6, z));
  const k2 = vw.base * z;
  const X = cx - (cx - vw.X) * (k2 / vw.k), Y = cy - (cy - vw.Y) * (k2 / vw.k);
  vw.z = z; vw.tx = X - vw.ox; vw.ty = Y - vw.oy; layout();
}
function panBy(dx, dy) { vw.tx += dx; vw.ty += dy; layout(); }
function autoZoom() {
  if (!frameW) return;
  vw.base = Math.min(innerWidth / frameW, innerHeight / frameH);
  vw.z = S.fill ? Math.max(innerWidth / frameW, innerHeight / frameH) / vw.base : 1;
  vw.tx = vw.ty = 0; layout();
}
const toNorm = (px, py) => ({ x: (px - vw.X) / (vw.k * frameW), y: (py - vw.Y) / (vw.k * frameH) });
let rzT = null;
addEventListener('resize', () => { clearTimeout(rzT); rzT = setTimeout(() => { autoZoom(); sendPhone(); }, 250); });

// Le PC adapte son écran téléphone à la forme du téléphone
let lastPhone = '';
function sendPhone(force) {
  if (!connected) return;
  const key = `${innerWidth}x${innerHeight}:${S.ui}`;
  if (key === lastPhone && !force) return;
  lastPhone = key;
  send({ t: 'phone', x: innerWidth, y: innerHeight, lvl: +S.ui });
}

// ---------------- Souris (trackpad) ----------------
let pendAbs = null, pendRel = [0, 0], pendWheel = [0, 0], rafQ = false;
function flushSoon() { if (!rafQ) { rafQ = true; requestAnimationFrame(flush); } }
function flush() {
  rafQ = false;
  if (pendAbs) { send({ t: 'mm', x: pendAbs.x, y: pendAbs.y }); pendAbs = null; }
  const rx = Math.trunc(pendRel[0]), ry = Math.trunc(pendRel[1]);
  if (rx || ry) { send({ t: 'mr', dx: rx, dy: ry }); pendRel[0] -= rx; pendRel[1] -= ry; }
  const wy = Math.trunc(pendWheel[1]), wx = Math.trunc(pendWheel[0]);
  if (wy || wx) { send({ t: 'wh', dy: wy, dx: wx }); pendWheel[0] -= wx; pendWheel[1] -= wy; }
}

// ---------------- Mode Tablette : vrai tactile ----------------
const TB = { slots: new Map(), free: [0, 1, 2, 3, 4, 5, 6, 7, 8, 9], edge: null, three: null, two: null, lock: false, pend: new Map(), raf: false };
const EDGE = 20;
const tbNorm = (x, y) => { const n = toNorm(x, y); return { x: Math.min(1, Math.max(0, n.x)), y: Math.min(1, Math.max(0, n.y)) }; };
function tbDown(sl, x, y) { const n = tbNorm(x, y); sl.sent = true; send({ t: 'td', i: sl.id, x: n.x, y: n.y }); }
function tbFlush() { TB.raf = false; if (TB.pend.size) { send({ t: 'tm', p: [...TB.pend.values()] }); TB.pend.clear(); } }
function tbMove(sl) {
  const n = tbNorm(sl.x, sl.y);
  TB.pend.set(sl.id, [sl.id, +n.x.toFixed(5), +n.y.toFixed(5)]);
  if (!TB.raf) { TB.raf = true; requestAnimationFrame(tbFlush); }
}
function tbUp(sl) { tbFlush(); if (sl.sent) send({ t: 'tu', i: sl.id }); sl.sent = false; }
function centroid() { let x = 0, y = 0; for (const s of TB.slots.values()) { x += s.x; y += s.y; } const n = TB.slots.size || 1; return { x: x / n, y: y / n }; }
function edgeOf(x, y) {
  if (y < EDGE + 4) return 'top';
  if (x < EDGE) return 'left';
  if (x > innerWidth - EDGE) return 'right';
  return null;
}
function tbCancelPC() {
  if ([...TB.slots.values()].some(s => s.sent)) { send({ t: 'tc' }); TB.pend.clear(); }
  for (const s of TB.slots.values()) s.sent = false;
  TB.edge = null;
}
function tbStart(e) {
  for (const t of e.changedTouches) {
    const sl = { id: TB.free.shift() ?? 9, x: t.clientX, y: t.clientY, sx: t.clientX, sy: t.clientY, sent: false };
    const first = TB.slots.size === 0;
    TB.slots.set(t.identifier, sl);
    if (TB.three || TB.two || TB.slots.size >= 2 || TB.lock) continue;
    const ed = first && edgeOf(sl.x, sl.y);
    if (ed) { TB.edge = { tid: t.identifier, side: ed, done: false }; continue; }
    tbDown(sl, sl.x, sl.y);
  }
  const n = TB.slots.size;
  if (n >= 3 && !TB.three) { tbCancelPC(); TB.two = null; TB.three = { c0: centroid(), c: centroid() }; }
  else if (n === 2 && !TB.two && !TB.three) {
    tbCancelPC(); TB.lock = false;
    const [a, b] = [...TB.slots.values()];
    TB.two = { d0: Math.hypot(a.x - b.x, a.y - b.y) || 1, c: centroid() };
  }
}
function tbMoveEv(e) {
  for (const t of e.changedTouches) {
    const sl = TB.slots.get(t.identifier); if (!sl) continue;
    sl.x = t.clientX; sl.y = t.clientY;
    if (TB.three || TB.two || TB.lock) continue;
    if (TB.edge && TB.edge.tid === t.identifier) {
      if (TB.edge.done) continue;
      const dx = sl.x - sl.sx, dy = sl.y - sl.sy, side = TB.edge.side;
      const inward = side === 'left' ? dx : side === 'right' ? -dx : dy;
      const along = side === 'top' ? Math.abs(dx) : Math.abs(dy);
      if (inward > 45) {
        TB.edge.done = true; haptic('medium');
        if (side === 'top') openCC(); else send({ t: 'gesture', g: 'edge_' + side });
      } else if (along > 30) { tbDown(sl, sl.sx, sl.sy); tbMove(sl); TB.edge = null; }
      continue;
    }
    if (sl.sent) tbMove(sl);
  }
  if (TB.three) TB.three.c = centroid();
  else if (TB.two && TB.slots.size === 2) {
    const [a, b] = [...TB.slots.values()], c = centroid(), d = Math.hypot(a.x - b.x, a.y - b.y) || 1;
    zoomAt(c.x, c.y, vw.z * d / TB.two.d0); panBy(c.x - TB.two.c.x, c.y - TB.two.c.y);
    TB.two.d0 = d; TB.two.c = c;
  }
}
function tbEnd(e) {
  for (const t of e.changedTouches) {
    const sl = TB.slots.get(t.identifier); if (!sl) continue;
    TB.slots.delete(t.identifier); TB.free.push(sl.id); TB.free.sort((a, b) => a - b);
    if (TB.three || TB.two || TB.lock) continue;
    if (TB.edge && TB.edge.tid === t.identifier) {
      if (!TB.edge.done) { tbDown(sl, sl.sx, sl.sy); tbUp(sl); }
      TB.edge = null; continue;
    }
    if (e.type === 'touchcancel') { send({ t: 'tc' }); sl.sent = false; continue; }
    tbUp(sl);
  }
  if (TB.two && TB.slots.size < 2) { TB.two = null; TB.lock = TB.slots.size > 0; }
  if (TB.slots.size === 0) TB.lock = false;
  if (TB.three && TB.slots.size === 0) {
    const dx = TB.three.c.x - TB.three.c0.x, dy = TB.three.c.y - TB.three.c0.y;
    if (Math.max(Math.abs(dx), Math.abs(dy)) > 60) {
      const g = Math.abs(dx) > Math.abs(dy) ? (dx < 0 ? 'three_left' : 'three_right') : (dy < 0 ? 'three_up' : 'three_down');
      send({ t: 'gesture', g }); haptic('medium');
    }
    TB.three = null;
  }
}

// ---------------- Mode Trackpad ----------------
const T = { touches: new Map(), start: 0, sx: 0, sy: 0, moved: false, dragging: false, two: null, max: 0, clickTimer: null, tapArm: false };
function tpStart(e) {
  for (const t of e.changedTouches) T.touches.set(t.identifier, { x: t.clientX, y: t.clientY });
  const n = T.touches.size; T.max = Math.max(T.max, n);
  if (n === 1) {
    const p = [...T.touches.values()][0];
    if (p.y < EDGE + 4) { T.edgeTop = true; }
    T.start = performance.now(); T.sx = p.x; T.sy = p.y; T.moved = false; T.dragging = false; T.two = null; T.max = 1;
    if (T.clickTimer) { clearTimeout(T.clickTimer); T.clickTimer = null; T.tapArm = true; } else T.tapArm = false;
  } else if (n === 2) {
    if (T.dragging) { send({ t: 'mu', b: 0 }); T.dragging = false; }
    const [a, b] = [...T.touches.values()];
    T.two = { d0: Math.hypot(a.x - b.x, a.y - b.y), c: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }, kind: null };
  }
}
function tpMove(e) {
  const prev = new Map([...T.touches].map(([k, v]) => [k, { ...v }]));
  for (const t of e.changedTouches) { const p = T.touches.get(t.identifier); if (p) { p.x = t.clientX; p.y = t.clientY; } }
  const n = T.touches.size;
  if (n === 1) {
    if (T.max > 1) return;
    const [id, p] = [...T.touches][0], q = prev.get(id) || p;
    if (T.edgeTop && p.y - T.sy > 45) { T.edgeTop = false; T.moved = true; openCC(); return; }
    if (!T.moved && Math.hypot(p.x - T.sx, p.y - T.sy) > 8) {
      T.moved = true;
      if (T.tapArm) { send({ t: 'md', b: 0 }); T.dragging = true; T.tapArm = false; }
    }
    if (!T.moved) return;
    const dx = p.x - q.x, dy = p.y - q.y, v = Math.hypot(dx, dy);
    const f = S.sens * (1 + Math.min(v, 30) / 9) * Math.max(1, (monitors[S.mon]?.w || 1920) / 1600);
    pendRel[0] += dx * f; pendRel[1] += dy * f; flushSoon();
  } else if (n === 2 && T.two) {
    const [a, b] = [...T.touches.values()], c = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }, d = Math.hypot(a.x - b.x, a.y - b.y), tw = T.two;
    if (!tw.kind) { if (Math.abs(d / tw.d0 - 1) > 0.14) tw.kind = 'zoom'; else if (Math.hypot(c.x - tw.c.x, c.y - tw.c.y) > 10) tw.kind = 'scroll'; }
    if (tw.kind === 'zoom') { zoomAt(c.x, c.y, vw.z * d / tw.d0); tw.d0 = d; panBy(c.x - tw.c.x, c.y - tw.c.y); }
    else if (tw.kind === 'scroll') { const s = S.natural ? 1 : -1; pendWheel[1] += (c.y - tw.c.y) * 2.2 * s; pendWheel[0] += -(c.x - tw.c.x) * 2.2 * s; flushSoon(); }
    tw.c = c;
  }
}
function tpEnd(e) {
  for (const t of e.changedTouches) T.touches.delete(t.identifier);
  if (T.touches.size > 0) return;
  T.edgeTop = false;
  const dt = performance.now() - T.start;
  if (T.dragging) { flush(); send({ t: 'mu', b: 0 }); T.dragging = false; }
  else if (T.max >= 2) { if (dt < 300 && (!T.two || !T.two.kind)) send({ t: 'click', b: T.max >= 3 ? 2 : 1 }); }
  else if (!T.moved && dt < 450) {
    if (T.tapArm) { T.tapArm = false; send({ t: 'click', b: 0, n: 2 }); }
    else T.clickTimer = setTimeout(() => { T.clickTimer = null; send({ t: 'click', b: 0 }); }, 210);
  }
  T.max = 0; T.two = null;
}

stage.addEventListener('touchstart', e => { e.preventDefault(); if (!connected) return; if (S.mode === 'tablet') tbStart(e); else if (S.mode === 'trackpad') tpStart(e); }, { passive: false });
stage.addEventListener('touchmove', e => { e.preventDefault(); if (!connected) return; if (S.mode === 'tablet') tbMoveEv(e); else if (S.mode === 'trackpad') tpMove(e); }, { passive: false });
const stEnd = e => { e.preventDefault(); if (S.mode === 'tablet') tbEnd(e); else if (S.mode === 'trackpad') tpEnd(e); };
stage.addEventListener('touchend', stEnd, { passive: false });
stage.addEventListener('touchcancel', stEnd, { passive: false });
// Souris réelle (iPad, ordinateur)
stage.addEventListener('mousemove', e => { if (connected && S.mode !== 'pad') { pendAbs = toNorm(e.clientX, e.clientY); flushSoon(); } });
stage.addEventListener('mousedown', e => { if (connected) { pendAbs = toNorm(e.clientX, e.clientY); flush(); send({ t: 'md', b: [0, 2, 1][e.button] ?? 0 }); } });
stage.addEventListener('mouseup', e => { if (connected) send({ t: 'mu', b: [0, 2, 1][e.button] ?? 0 }); });
stage.addEventListener('contextmenu', e => e.preventDefault());
stage.addEventListener('wheel', e => { e.preventDefault(); pendWheel[1] += -e.deltaY; pendWheel[0] += e.deltaX; flushSoon(); }, { passive: false });

function setMode(m, silent) {
  S.mode = m; save();
  $$('#modes [data-mode]').forEach(b => b.classList.toggle('on', b.dataset.mode === m));
  padEl.classList.toggle('hidden', !(view === 'screen' && m === 'pad'));
  if (m !== 'pad') resetVirtualPad();
  send({ t: 'mode', s: m });
  if (!silent) toast({ tablet: 'Tablette : tes doigts touchent le PC', trackpad: 'Trackpad : glisse pour bouger la souris', pad: 'Manette' }[m]);
}

// ---------------- Barre d'accueil ----------------
const HB = { y0: 0, t0: 0, held: null, moved: false };
homebar.addEventListener('touchstart', e => {
  e.preventDefault(); e.stopPropagation();
  const t = e.changedTouches[0]; HB.y0 = t.clientY; HB.t0 = performance.now(); HB.moved = false;
  clearTimeout(HB.held); HB.held = null;
}, { passive: false });
homebar.addEventListener('touchmove', e => {
  e.preventDefault();
  const dy = HB.y0 - e.changedTouches[0].clientY;
  if (dy > 30 && !HB.moved) {
    HB.moved = true;
    HB.held = setTimeout(() => { HB.held = 'switch'; haptic('medium'); openSwitcher(); }, 380);
  }
}, { passive: false });
homebar.addEventListener('touchend', e => {
  e.preventDefault();
  if (HB.held === 'switch') { HB.held = null; return; }
  clearTimeout(HB.held); HB.held = null;
  const dy = HB.y0 - e.changedTouches[0].clientY;
  if (dy > 30 || performance.now() - HB.t0 < 250) {
    haptic();
    if (!$('#switcher').classList.contains('hidden')) closeSwitcher();
    else setView(view === 'home' ? (frameW ? 'screen' : 'home') : 'home');
  }
}, { passive: false });
homebar.addEventListener('click', () => setView(view === 'home' ? 'screen' : 'home'));

// ---------------- Accueil ----------------
const BROWSERS = /chrome|edge|firefox|brave|opera|vivaldi|arc/i;
function iconURL(id) { return id ? `/icon/${id}?k=${encodeURIComponent(CODE)}` : ''; }
function appHTML(a, extra = '') {
  const letter = (a.n || '?').trim().charAt(0).toUpperCase();
  const img = a.ic ? `<img src="${iconURL(a.ic)}" alt="" loading="lazy" onerror="this.parentNode.classList.add('letter');this.parentNode.textContent='${esc(letter)}'">` : esc(letter);
  return `<button class="app ${extra}" data-i="${a.i}"><span class="ic${a.ic ? '' : ' letter'}">${img}</span><span>${esc(a.n)}</span></button>`;
}
function defaultFavs() {
  const f = [];
  const by = re => apps.find(a => re.test(a.n));
  const ex = apps.find(a => a.k === 'files'); if (ex) f.push(ex.n);
  const br = by(BROWSERS); if (br) f.push(br.n);
  const se = apps.find(a => a.k === 'settings'); if (se) f.push(se.n);
  return f;
}
function renderHome() {
  if (view !== 'home') return;
  const q = $('#q').value.trim().toLowerCase();
  const list = q ? apps.filter(a => a.n.toLowerCase().includes(q)) : apps;
  const favs = S.favs.length ? S.favs : defaultFavs();
  $('#grid').innerHTML = !apps.length ? '<div class="loading">Chargement des applis…</div>'
    : list.length ? list.map(a => appHTML(a, favs.includes(a.n) ? 'fav' : '')).join('') : '<div class="empty">Aucune appli trouvée</div>';
  const dockApps = favs.map(n => apps.find(a => a.n === n)).filter(Boolean).slice(0, 4);
  $('#dockbar').innerHTML = `<button class="app" data-screen="1"><span class="ic screen"><svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg></span><span>Écran</span></button>` + dockApps.map(a => appHTML(a)).join('');
  renderStatus();
}
function renderStatus() {
  const b = sys.hasBatt ? `${sys.batt}%${sys.ac ? ' ⚡' : ''}` : '';
  $('#batt').textContent = b;
  $('#wSub').textContent = (isRemote ? 'Par Internet' : 'Wi-Fi local') + (phoneScreen ? ' · écran téléphone' : '') + (b ? ' · ' + b : '');
}
$('#q').addEventListener('input', renderHome);
$('#q').addEventListener('keydown', e => { if (e.key === 'Enter') { const a = apps.find(x => x.n.toLowerCase().includes(e.target.value.trim().toLowerCase())); if (a) launch(a); } });
function launch(a) {
  haptic(); send({ t: 'launch', i: a.i }); toast('Ouverture de ' + a.n + '…');
  $('#q').value = ''; $('#q').blur();
  setTimeout(() => setView('screen'), 350);
}
// toucher = ouvrir ; appui long = ajouter/retirer du dock
let lpTimer = null, lpDone = false;
function bindApps(root) {
  root.addEventListener('touchstart', e => {
    const b = e.target.closest('.app'); if (!b) return;
    lpDone = false; clearTimeout(lpTimer);
    lpTimer = setTimeout(() => {
      lpDone = true; if (b.dataset.screen) return;
      const a = apps[+b.dataset.i]; if (!a) return;
      let favs = S.favs.length ? [...S.favs] : defaultFavs();
      if (favs.includes(a.n)) { favs = favs.filter(x => x !== a.n); toast(a.n + ' retiré du dock'); }
      else { favs.push(a.n); if (favs.length > 4) favs.shift(); toast(a.n + ' ajouté au dock'); }
      S.favs = favs; save(); haptic('medium'); renderHome();
    }, 550);
  }, { passive: true });
  root.addEventListener('touchmove', () => clearTimeout(lpTimer), { passive: true });
  root.addEventListener('touchend', () => clearTimeout(lpTimer), { passive: true });
  root.addEventListener('click', e => {
    const b = e.target.closest('.app'); if (!b || lpDone) return;
    if (b.dataset.screen) { setView('screen'); return; }
    const a = apps[+b.dataset.i]; if (a) launch(a);
  });
}
bindApps($('#grid')); bindApps($('#dockbar'));
$('#wScreen').addEventListener('click', () => setView('screen'));
// tirer vers le bas sur l'accueil = centre de contrôle
let hy = null;
$('#hscroll').addEventListener('touchstart', e => { hy = $('#hscroll').scrollTop <= 0 && e.touches[0].clientY < 160 ? e.touches[0].clientY : null; }, { passive: true });
$('#hscroll').addEventListener('touchmove', e => { if (hy !== null && e.touches[0].clientY - hy > 70) { hy = null; openCC(); } }, { passive: true });

// ---------------- Actions ----------------
function doAct(a) {
  haptic();
  switch (a) {
    case 'kbd': closeCC(); if (view !== 'screen') setView('screen'); kbdOpen ? closeKeyboard() : openKeyboard(false); break;
    case 'keys': closeCC(); if (view !== 'screen') setView('screen'); keybar.classList.toggle('hidden'); break;
    case 'wins': closeCC(); openSwitcher(); break;
    case 'upload': closeCC(); $('#file').click(); break;
    case 'paste': closeCC(); pasteToPC(); break;
    case 'copy': closeCC(); send({ t: 'clip_get' }); break;
    case 'lock': closeCC(); send({ t: 'lock' }); toast('PC verrouillé'); break;
    case 'desktop': case 'search': case 'snip': closeCC(); send({ t: 'gesture', g: a }); if (view !== 'screen') setView('screen'); break;
    case 'settings': closeCC(); openSettings(); break;
    case 'quit': closeCC(); disconnect(); break;
  }
}
$$('[data-act]').forEach(b => b.addEventListener('click', () => doAct(b.dataset.act)));
$$('[data-key]').forEach(b => b.addEventListener('click', () => { haptic(); send({ t: 'key', k: b.dataset.key }); }));

function pasteToPC() {
  if (native) { toNative({ a: 'clipget' }); return; }
  if (navigator.clipboard && navigator.clipboard.readText) navigator.clipboard.readText().then(s => { if (s) { send({ t: 'clip_set', s, a: 'paste' }); toast('Collé sur le PC'); } else toast('Presse-papiers vide'); }, () => toast('Autorise l’accès au presse-papiers'));
  else toast('Indisponible dans ce navigateur');
}
window.__novaClip = s => { if (s) { send({ t: 'clip_set', s, a: 'paste' }); toast('Collé sur le PC'); } else toast('Presse-papiers de l’iPhone vide'); };

// ---------------- Envoi de fichiers ----------------
$('#file').addEventListener('change', e => { [...e.target.files].forEach(uploadFile); e.target.value = ''; });
function uploadFile(f) {
  const box = $('#uploads'); box.classList.remove('hidden');
  const el = document.createElement('div'); el.className = 'up';
  el.innerHTML = `<div>${esc(f.name)} <span style="opacity:.6">${(f.size / 1e6).toFixed(1)} Mo</span></div><div class="bar"><i></i></div>`;
  box.appendChild(el);
  const x = new XMLHttpRequest();
  x.open('POST', '/upload?name=' + encodeURIComponent(f.name));
  x.setRequestHeader('X-Nova-Code', CODE);
  x.upload.onprogress = ev => { if (ev.lengthComputable) el.querySelector('i').style.width = (ev.loaded / ev.total * 100) + '%'; };
  const end = ok => { el.classList.add(ok ? 'done' : 'fail'); el.querySelector('i').style.width = '100%'; if (ok) haptic(); setTimeout(() => { el.remove(); if (!box.children.length) box.classList.add('hidden'); }, ok ? 2500 : 5000); };
  x.onload = () => end(x.status === 200);
  x.onerror = () => end(false);
  x.send(f);
}

// ---------------- Centre de contrôle ----------------
function openCC() {
  const cc = $('#cc'); if (!cc.classList.contains('hidden')) return;
  $('#sQ').value = S.q; $('#qv').textContent = S.q + '%';
  $$('#uiSize button').forEach(b => b.classList.toggle('on', +b.dataset.v === +S.ui));
  $$('#modes [data-mode]').forEach(b => b.classList.toggle('on', b.dataset.mode === S.mode));
  cc.classList.remove('hidden'); haptic();
}
function closeCC() { $('#cc').classList.add('hidden'); }
$('#cc').addEventListener('click', e => { if (e.target.id === 'cc') closeCC(); });
let ccy = null;
$('#ccpanel').addEventListener('touchstart', e => { ccy = e.touches[0].clientY; }, { passive: true });
$('#ccpanel').addEventListener('touchmove', e => { if (ccy !== null && $('#ccpanel').scrollTop <= 0 && ccy - e.touches[0].clientY > 60 && e.touches[0].clientY > innerHeight * .5) { ccy = null; closeCC(); } }, { passive: true });
$('.ccgrab').addEventListener('click', closeCC);
$$('#modes [data-mode]').forEach(b => b.addEventListener('click', () => { haptic(); setMode(b.dataset.mode); closeCC(); if (view !== 'screen') setView('screen'); }));
$$('#uiSize button').forEach(b => b.addEventListener('click', () => {
  S.ui = +b.dataset.v; save(); haptic();
  $$('#uiSize button').forEach(x => x.classList.toggle('on', x === b));
  if (!phoneScreen) toast('Installe l’écran téléphone depuis la fenêtre NovaRemote du PC');
  sendPhone(true);
}));
$('#sQ').addEventListener('input', e => { S.q = +e.target.value; $('#qv').textContent = S.q + '%'; save(); sendCfg(); });

// ---------------- Sélecteur de fenêtres ----------------
function openSwitcher() { $('#switcher').classList.remove('hidden'); $('#swrow').innerHTML = '<div class="card"><div class="ct">Chargement…</div></div>'; send({ t: 'wins' }); }
function closeSwitcher() { $('#switcher').classList.add('hidden'); }
function renderSwitcher(list) {
  if ($('#switcher').classList.contains('hidden')) return;
  $('#swrow').innerHTML = list.length ? list.map(w => `<div class="card" data-h="${esc(w.h)}">
    <div class="ch">${w.ic ? `<img src="${iconURL(w.ic)}" alt="">` : `<span class="letter">${esc((w.app || '?')[0].toUpperCase())}</span>`}<b>${esc(w.app || 'Fenêtre')}</b></div>
    <div class="ct">${esc(w.title)}</div><button class="cx">Fermer</button></div>`).join('')
    : '<div class="card"><div class="ct">Aucune fenêtre ouverte.</div></div>';
}
const swrow = $('#swrow'); let swT = null;
swrow.addEventListener('touchstart', e => { const c = e.target.closest('.card'); if (c) swT = { c, y: e.touches[0].clientY, x: e.touches[0].clientX }; }, { passive: true });
swrow.addEventListener('touchmove', e => {
  if (!swT) return; const dy = e.touches[0].clientY - swT.y, dx = e.touches[0].clientX - swT.x;
  if (Math.abs(dy) > Math.abs(dx) && dy < 0) { swT.c.style.transform = `translateY(${dy}px)`; swT.c.style.opacity = 1 + dy / 300; swT.up = dy; }
}, { passive: true });
swrow.addEventListener('touchend', () => {
  if (!swT) return; const { c, up } = swT; swT = null;
  if (up < -110) { c.style.transform = 'translateY(-120%)'; c.style.opacity = 0; send({ t: 'win', h: c.dataset.h, a: 'close' }); haptic('medium'); setTimeout(() => c.remove(), 220); }
  else { c.style.transform = ''; c.style.opacity = ''; }
});
swrow.addEventListener('click', e => {
  const c = e.target.closest('.card'); if (!c || !c.dataset.h) return;
  if (e.target.closest('.cx')) { send({ t: 'win', h: c.dataset.h, a: 'close' }); c.remove(); return; }
  send({ t: 'win', h: c.dataset.h, a: 'show' }); closeSwitcher(); setView('screen');
});
$('#switcher').addEventListener('click', e => { if (e.target.id === 'switcher' || e.target.closest('.swhead')) closeSwitcher(); });

// ---------------- Clavier ----------------
let kbdOpen = false, kbdAuto = false, kbHeight = 0;
const mods = { ctrl: false, alt: false, shift: false, win: false };
function openKeyboard(auto) {
  kbdOpen = true; kbdAuto = !!auto; hideKbHint();
  keybar.classList.remove('hidden');
  if (native) toNative({ a: 'kb', show: true }); else { kbi.value = ''; kbi.focus({ preventScroll: true }); }
  positionKeybar();
}
function closeKeyboard() {
  if (!kbdOpen) { keybar.classList.add('hidden'); return; }
  kbdOpen = false; kbdAuto = false; keybar.classList.add('hidden');
  if (native) toNative({ a: 'kb', show: false }); else kbi.blur();
  kbHeight = 0; positionKeybar();
}
function showKbHint() { $('#kbhint').classList.remove('hidden'); clearTimeout(showKbHint._t); showKbHint._t = setTimeout(hideKbHint, 5000); }
function hideKbHint() { $('#kbhint').classList.add('hidden'); }
$('#kbhint').addEventListener('click', () => openKeyboard(true));
function positionKeybar() {
  let off = kbHeight;
  if (!native && window.visualViewport && kbdOpen) { const v = visualViewport; off = Math.max(0, innerHeight - (v.height + v.offsetTop)); }
  keybar.style.bottom = off + 'px'; keybar.style.paddingBottom = off > 0 ? '6px' : '';
}
if (window.visualViewport) { visualViewport.addEventListener('resize', positionKeybar); visualViewport.addEventListener('scroll', positionKeybar); }
kbi.addEventListener('blur', () => { if (!native && kbdOpen) setTimeout(() => { if (document.activeElement !== kbi) closeKeyboard(); }, 150); });
const activeMods = () => Object.keys(mods).filter(k => mods[k]);
function clearMods() { for (const k in mods) mods[k] = false; $$('.k.mod').forEach(e => e.classList.remove('on')); }
function sendText(s) { const m = activeMods(); if (m.length && s.length === 1) { send({ t: 'combo', keys: [...m, s.toLowerCase()] }); clearMods(); } else send({ t: 'txt', s }); }
function sendKey(k) { const m = activeMods(); if (m.length) { send({ t: 'combo', keys: [...m, k] }); clearMods(); } else send({ t: 'key', k }); }
kbi.addEventListener('beforeinput', e => {
  switch (e.inputType) {
    case 'insertText': case 'insertReplacementText': case 'insertFromPaste': if (e.data) sendText(e.data); break;
    case 'insertLineBreak': case 'insertParagraph': sendKey('enter'); break;
    case 'deleteContentBackward': case 'deleteWordBackward': sendKey('backspace'); break;
    case 'deleteContentForward': sendKey('delete'); break;
    default: return;
  }
  e.preventDefault();
});
kbi.addEventListener('input', () => { if (kbi.value) { sendText(kbi.value); kbi.value = ''; } });
const hwKeys = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down', Escape: 'escape', Tab: 'tab', Home: 'home', End: 'end', PageUp: 'pageup', PageDown: 'pagedown', Delete: 'delete' };
document.addEventListener('keydown', e => {
  if (!connected || view !== 'screen' || document.activeElement === $('#q')) return;
  const k = hwKeys[e.key] || (/^F\d{1,2}$/.test(e.key) ? e.key.toLowerCase() : null);
  if ((e.ctrlKey || e.metaKey || e.altKey) && e.key.length === 1) {
    const ks = []; if (e.ctrlKey || e.metaKey) ks.push('ctrl'); if (e.altKey) ks.push('alt'); if (e.shiftKey) ks.push('shift');
    send({ t: 'combo', keys: [...ks, e.key.toLowerCase()] }); e.preventDefault(); return;
  }
  if (k) { sendKey(k); e.preventDefault(); return; }
  if (document.activeElement !== kbi) {
    if (e.key === 'Enter') { sendKey('enter'); e.preventDefault(); }
    else if (e.key === 'Backspace') { sendKey('backspace'); e.preventDefault(); }
    else if (e.key.length === 1) { sendText(e.key); e.preventDefault(); }
  }
});
window.__novaText = s => sendText(s);
window.__novaKey = k => sendKey(k);
window.__novaKb = (h, visible) => {
  kbHeight = visible ? h : 0;
  if (!visible && kbdOpen) { kbdOpen = false; kbdAuto = false; keybar.classList.add('hidden'); }
  positionKeybar();
};
const KEYS = [
  ['mod', 'Ctrl', 'ctrl'], ['mod', 'Alt', 'alt'], ['mod', '⇧', 'shift'], ['mod', '⊞', 'win'], ['gap'],
  ['k', 'Échap', 'escape'], ['k', 'Tab', 'tab'], ['k', '⌫', 'backspace'], ['k', 'Suppr', 'delete'], ['k', '↵', 'enter'], ['gap'],
  ['k', '←', 'left'], ['k', '↑', 'up'], ['k', '↓', 'down'], ['k', '→', 'right'], ['gap'],
  ['c', 'Copier', ['ctrl', 'c']], ['c', 'Coller', ['ctrl', 'v']], ['c', 'Couper', ['ctrl', 'x']], ['c', 'Annuler', ['ctrl', 'z']], ['c', 'Tout', ['ctrl', 'a']], ['gap'],
  ['c', 'Alt+Tab', ['alt', 'tab']], ['c', 'Fermer', ['alt', 'f4']], ['c', 'Gest. tâches', ['ctrl', 'shift', 'escape']], ['gap'],
  ['k', 'Début', 'home'], ['k', 'Fin', 'end'], ['k', 'Pg↑', 'pageup'], ['k', 'Pg↓', 'pagedown'], ['gap'],
  ...Array.from({ length: 12 }, (_, i) => ['k', 'F' + (i + 1), 'f' + (i + 1)]),
];
const row = $('#keyrow');
for (const [type, label, val] of KEYS) {
  if (type === 'gap') { const g = document.createElement('span'); g.className = 'kgap'; row.appendChild(g); continue; }
  const b = document.createElement('button');
  b.className = 'k' + (type === 'mod' ? ' mod' : ''); b.textContent = label;
  let sx = 0;
  b.addEventListener('touchstart', e => { sx = e.touches[0].clientX; }, { passive: true });
  const fire = () => {
    haptic();
    if (type === 'mod') { mods[val] = !mods[val]; b.classList.toggle('on', mods[val]); }
    else if (type === 'c') { send({ t: 'combo', keys: val }); clearMods(); }
    else sendKey(val);
    b.classList.add('flash'); setTimeout(() => b.classList.remove('flash'), 120);
    if (kbdOpen && !native) kbi.focus({ preventScroll: true });
  };
  b.addEventListener('touchend', e => { if (Math.abs(e.changedTouches[0].clientX - sx) < 10) { e.preventDefault(); fire(); } });
  b.addEventListener('click', fire);
  b.addEventListener('mousedown', e => e.preventDefault());
  row.appendChild(b);
}

// ---------------- Réglages ----------------
function fillMonitors() {
  const sel = $('#sM'); sel.innerHTML = '';
  monitors.forEach((m, i) => { const o = document.createElement('option'); o.value = i; o.textContent = `Écran ${i + 1} — ${m.w}×${m.h}${m.virtual ? ' (téléphone)' : m.primary ? ' (principal)' : ''}`; sel.appendChild(o); });
  const cur = monitors.findIndex(m => m.virtual);
  sel.value = S.mon >= 0 && S.mon < monitors.length ? S.mon : Math.max(0, cur);
}
function sendCfg() { const o = { t: 'cfg', q: +S.q, w: +S.w, fps: +S.fps }; if (S.mon >= 0) o.mon = +S.mon; else o.mon = -1; send(o); }
function openSettings() {
  $('#sW').value = S.w; $('#sF').value = S.fps; $('#sT').value = S.sens; $('#sO').value = S.op;
  $('#sFill').checked = S.fill; $('#sN').checked = S.natural; $('#sK').checked = S.autokbd; $('#sS').checked = S.stats;
  updLabels(); $('#settings').classList.remove('hidden');
}
function updLabels() { $('#tv').textContent = (+S.sens).toFixed(1) + '×'; $('#ov').textContent = Math.round(S.op * 100) + '%'; }
const applyOp = () => document.documentElement.style.setProperty('--padop', S.op);
const bind = (id, key, ev, conv, after) => $(id).addEventListener(ev, e => { S[key] = conv(e.target.type === 'checkbox' ? e.target.checked : e.target.value); save(); updLabels(); after && after(); });
bind('#sW', 'w', 'change', Number, sendCfg); bind('#sF', 'fps', 'change', Number, sendCfg);
bind('#sM', 'mon', 'change', Number, () => { sendCfg(); autoZoom(); });
bind('#sT', 'sens', 'input', Number); bind('#sO', 'op', 'input', Number, applyOp);
bind('#sFill', 'fill', 'change', Boolean, autoZoom); bind('#sN', 'natural', 'change', Boolean);
bind('#sK', 'autokbd', 'change', Boolean); bind('#sS', 'stats', 'change', Boolean, applyStats);
$('#setClose').addEventListener('click', () => $('#settings').classList.add('hidden'));
$('#settings').addEventListener('click', e => { if (e.target.id === 'settings') $('#settings').classList.add('hidden'); });
applyOp();

// ---------------- Manette ----------------
const BIT = { UP: 1, DOWN: 2, LEFT: 4, RIGHT: 8, START: 16, BACK: 32, LS: 64, RS: 128, LB: 256, RB: 512, GUIDE: 1024, A: 4096, B: 8192, X: 16384, Y: 32768 };
const vpad = { b: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 };
let hwpad = { b: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 }, lastPad = '', padQ = false;
function padChanged() { if (!padQ) { padQ = true; requestAnimationFrame(sendPad); } }
function sendPad() {
  padQ = false;
  const big = (a, b) => Math.abs(a) >= Math.abs(b) ? a : b;
  const o = { t: 'pad', pb: vpad.b | hwpad.b, lt: Math.max(vpad.lt, hwpad.lt), rt: Math.max(vpad.rt, hwpad.rt),
    lx: big(vpad.lx, hwpad.lx), ly: big(vpad.ly, hwpad.ly), rx: big(vpad.rx, hwpad.rx), ry: big(vpad.ry, hwpad.ry) };
  for (const k of ['lt', 'rt', 'lx', 'ly', 'rx', 'ry']) o[k] = Math.round(o[k] * 1000) / 1000;
  const key = JSON.stringify(o); if (key !== lastPad) { lastPad = key; send(o); }
}
function setBit(name, on) {
  if (name === 'LT') vpad.lt = on ? 1 : 0; else if (name === 'RT') vpad.rt = on ? 1 : 0;
  else if (BIT[name]) vpad.b = on ? (vpad.b | BIT[name]) : (vpad.b & ~BIT[name]);
  padChanged();
}
function resetVirtualPad() {
  Object.assign(vpad, { b: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 });
  padEl.querySelectorAll('.on').forEach(e => e.classList.remove('on'));
  padEl.querySelectorAll('.knob').forEach(k => k.style.transform = '');
  padChanged();
}
padEl.querySelectorAll('.pbtn').forEach(el => {
  const name = el.dataset.b;
  el.addEventListener('pointerdown', e => { e.preventDefault(); el.setPointerCapture(e.pointerId); el.classList.add('on'); setBit(name, true); haptic(); });
  const up = () => { el.classList.remove('on'); setBit(name, false); };
  el.addEventListener('pointerup', up); el.addEventListener('pointercancel', up);
});
function cluster(el, pick) {
  const active = new Map();
  const update = () => {
    const on = new Set(); for (const v of active.values()) for (const k of v) on.add(k);
    el.querySelectorAll('[data-k]').forEach(n => { const v = on.has(n.dataset.k); if (v !== n.classList.contains('on')) { n.classList.toggle('on', v); setBit(n.dataset.k, v); if (v) haptic(); } });
  };
  el.addEventListener('pointerdown', e => { e.preventDefault(); el.setPointerCapture(e.pointerId); active.set(e.pointerId, pick(e)); update(); });
  el.addEventListener('pointermove', e => { if (active.has(e.pointerId)) { active.set(e.pointerId, pick(e)); update(); } });
  const end = e => { active.delete(e.pointerId); update(); };
  el.addEventListener('pointerup', end); el.addEventListener('pointercancel', end);
}
const abxy = $('#abxy'); abxy.querySelectorAll('.fb').forEach(n => n.dataset.k = n.dataset.b);
cluster(abxy, e => { let best = null, bd = 1e9; abxy.querySelectorAll('.fb').forEach(n => { const r = n.getBoundingClientRect(), d = Math.hypot(e.clientX - (r.left + r.width / 2), e.clientY - (r.top + r.height / 2)); if (d < bd) { bd = d; best = n.dataset.k; } }); return bd < 70 ? [best] : []; });
const dpad = $('#dpad');
[['up', 'UP'], ['down', 'DOWN'], ['left', 'LEFT'], ['right', 'RIGHT']].forEach(([c, k]) => dpad.querySelector('.' + c).dataset.k = k);
cluster(dpad, e => {
  const r = dpad.getBoundingClientRect(), dx = e.clientX - (r.left + r.width / 2), dy = e.clientY - (r.top + r.height / 2);
  if (Math.hypot(dx, dy) < 12) return [];
  const ax = Math.abs(dx), ay = Math.abs(dy), out = [];
  if (ax > ay * 0.45) out.push(dx > 0 ? 'RIGHT' : 'LEFT'); if (ay > ax * 0.45) out.push(dy > 0 ? 'DOWN' : 'UP');
  return out;
});
function stick(el, side) {
  const knob = el.querySelector('.knob'); let pid = null, t0 = 0, maxd = 0;
  const set = e => {
    const r = el.getBoundingClientRect(), R = r.width / 2;
    let dx = (e.clientX - (r.left + R)) / (R * 0.75), dy = (e.clientY - (r.top + R)) / (R * 0.75);
    const m = Math.hypot(dx, dy); if (m > 1) { dx /= m; dy /= m; }
    maxd = Math.max(maxd, Math.min(m, 1));
    knob.style.transform = `translate(${dx * R * 0.6}px,${dy * R * 0.6}px)`;
    const dz = v => Math.abs(v) < 0.08 ? 0 : v;
    vpad[side + 'x'] = dz(dx); vpad[side + 'y'] = dz(-dy); padChanged();
  };
  el.addEventListener('pointerdown', e => { e.preventDefault(); if (pid !== null) return; pid = e.pointerId; el.setPointerCapture(pid); el.classList.add('on'); t0 = performance.now(); maxd = 0; set(e); });
  el.addEventListener('pointermove', e => { if (e.pointerId === pid) set(e); });
  const end = e => {
    if (e.pointerId !== pid) return; pid = null; el.classList.remove('on');
    knob.style.transform = ''; vpad[side + 'x'] = 0; vpad[side + 'y'] = 0; padChanged();
    if (performance.now() - t0 < 220 && maxd < 0.3) { const b = side === 'l' ? 'LS' : 'RS'; setBit(b, true); haptic('medium'); setTimeout(() => setBit(b, false), 90); }
  };
  el.addEventListener('pointerup', end); el.addEventListener('pointercancel', end);
}
stick($('#stickL'), 'l'); stick($('#stickR'), 'r');
let hwPolling = false;
function pollHW() {
  const pads = navigator.getGamepads ? [...navigator.getGamepads()].filter(Boolean) : [];
  if (!pads.length) { hwPolling = false; hwpad = { b: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 }; padChanged(); return; }
  const g = pads[0], btn = i => g.buttons[i] && (g.buttons[i].pressed || g.buttons[i].value > 0.5);
  const map = [[0, 'A'], [1, 'B'], [2, 'X'], [3, 'Y'], [4, 'LB'], [5, 'RB'], [8, 'BACK'], [9, 'START'], [10, 'LS'], [11, 'RS'], [12, 'UP'], [13, 'DOWN'], [14, 'LEFT'], [15, 'RIGHT'], [16, 'GUIDE']];
  let b = 0; for (const [i, n] of map) if (btn(i)) b |= BIT[n];
  const dz = v => Math.abs(v) < 0.1 ? 0 : v, ax = i => dz(g.axes[i] || 0);
  hwpad = { b, lt: g.buttons[6] ? g.buttons[6].value : 0, rt: g.buttons[7] ? g.buttons[7].value : 0, lx: ax(0), ly: -ax(1), rx: ax(2), ry: -ax(3) };
  padChanged(); requestAnimationFrame(pollHW);
}
addEventListener('gamepadconnected', e => { toast('Manette connectée : ' + (e.gamepad.id || '').slice(0, 40)); if (!hwPolling) { hwPolling = true; requestAnimationFrame(pollHW); } });

// ---------------- Démarrage ----------------
$('#btnConnect').addEventListener('click', () => { CODE = $('#code').value.toUpperCase().replace(/[^A-Z0-9]/g, ''); if (CODE.length < 12) { $('#loginErr').textContent = 'Le code fait 12 caractères'; return; } $('#loginErr').textContent = ''; connect(); });
$('#code').addEventListener('keydown', e => { if (e.key === 'Enter') $('#btnConnect').click(); });
$('#code').addEventListener('input', e => { const p = e.target.selectionStart, v = fmtCode(e.target.value); if (v !== e.target.value) { e.target.value = v; } });
if (native) { $('#btnBackApp').classList.remove('hidden'); $('#btnBackApp').addEventListener('click', () => toNative({ a: 'exit' })); }
document.addEventListener('visibilitychange', () => {
  if (document.hidden) resetVirtualPad();
  else if (wantConnected && !ws) connect();
  else send({ t: 'refresh' });
});
document.addEventListener('gesturestart', e => e.preventDefault());

// L'app iPhone fournit le code, le nom de l'appareil et les réglages enregistrés
window.__novaInit = o => {
  if (o.settings) try { const s = JSON.parse(o.settings); if (s && s.v >= 5) Object.assign(S, s); } catch (e) {}
  if (o.device) DEVICE = o.device;
  if (o.code) CODE = o.code;
  applyOp();
  if (!wantConnected) connect();
};
if (native) { toNative({ a: 'ready' }); setTimeout(() => { if (!wantConnected) connect(); }, 1500); }
else if (CODE) connect(); else showLogin('');
})();
