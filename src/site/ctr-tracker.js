// Счётчик реальных показов и кликов тумб (этап 1).
//
// Показ — это тумба, которая реально попала в видимую область страницы и
// провисела там достаточно времени, пока вкладка видна. Клик — переход по
// ссылке тумбы. Всё уходит пачками на адрес из конфига: при клике, таймером и
// маячком при скрытии страницы. Отправка начинается только после первого
// ввода человека (мышь, касание, колесо, клавиатура): страница, которую никто
// не тронул, не учитывается.
//
// Токен страницы лежит в HTML рядом с этим скриптом (id="_ct"): его подписал
// сервер. Токен не обновляется: незадолго до конца его срока скрипт отправляет
// накопленное в последний раз и замолкает до новой загрузки страницы. Тумбы
// скрипт находит по атрибуту data-ct, который проставил шаблон через
// ctr(item): там подписанный id, сам скрипт о содержании не знает.
(function () {
  'use strict';
  // Тег с явной раскладкой ({% ctr_tracker category=... %}) кладёт токен под
  // своим id и перебивает общий тег из layout, где бы он ни стоял.
  var cfgEl = document.getElementById('_ctl') || document.getElementById('_ct');
  if (!cfgEl) {
    return;
  }
  var cfg;
  try {
    cfg = JSON.parse(cfgEl.textContent || '{}');
  } catch (e) {
    return;
  }
  if (!cfg.token || !cfg.api) {
    return;
  }
  // Уже подключён (несколько вставок тега на странице). Просто window._ct
  // проверять нельзя: браузер сам кладёт туда элемент <script id="_ct">.
  if (window._ct && typeof window._ct.observe === 'function') {
    return;
  }

  // Клик и уход со страницы отправляются сразу, таймера ждут только показы,
  // поэтому 15 с хватает: запросов втрое меньше, а данные не теряются.
  var FLUSH_INTERVAL = 15000;    // мс между отправками накопленного
  var SHOW_MIN_RATIO = 0.5;      // показ считается от половины тумбы
  var SHOW_MIN_MS = 700;         // и если она провисела столько в видимой области
  var MAX_EVENTS = 400;          // предел событий в одном запросе (как на сервере)
  var MAX_BYTES = 60000;         // и примерный предел размера JSON
  var MAX_FAILURES = 3;          // столько неудач подряд — и трекер замолкает
  var TTL = (cfg.ttl > 0 ? cfg.ttl : 1800) * 1000;
  // Токен живёт TTL и не обновляется: за две минуты до конца срока (но не
  // раньше половины) отправляем накопленное в последний раз и замолкаем,
  // чтобы сервер не получал пачки с просроченным токеном.
  var STOP_AFTER = Math.max(TTL - 120000, TTL / 2);

  var state = {
    token: cfg.token,
    api: cfg.api,
    startedAt: Date.now(), // возраст токена считаем от старта скрипта
    pos: 0,         // сколько тумб уже пронумеровано: позиция = порядок в документе
    pending: {},    // "ct:pos" -> {ct, pos, v, c}: накопленное к отправке
    shown: {},      // "ct:pos" -> показ уже засчитан в этом просмотре
    clicked: {},    // "ct" -> клик уже засчитан: один клик на тумбу за просмотр
    inflight: false,
    again: false,   // за время запроса был клик — отправить сразу после ответа
    failures: 0,
    interval: FLUSH_INTERVAL,
    timer: null,
    showTimer: null,
    stopped: false,
    // Был ли на странице ввод человека (см. HUMAN_EVENTS). До него события
    // только копятся и не отправляются.
    human: false
  };

  // Ввод, который браузер помечает isTrusted: скрипт страницы его подделать
  // не может. Событие scroll сюда не входит: прокрутка из скрипта тоже
  // приходит с isTrusted. Безголовые обходчики грузят страницу и уходят без
  // ввода, их показы иначе забивали бы статистику первых позиций. Цена:
  // посетитель, ни разу не тронувший страницу, не учитывается вовсе.
  // ponytail: автоматизация через CDP (Playwright mouse/wheel) даёт
  // isTrusted-ввод и эту проверку проходит.
  var HUMAN_EVENTS = ['pointerdown', 'pointermove', 'mousemove', 'touchstart', 'wheel', 'keydown'];

  function onHumanInput(ev) {
    if (!ev || !ev.isTrusted || state.human) {
      return;
    }
    state.human = true;
    for (var i = 0; i < HUMAN_EVENTS.length; i++) {
      window.removeEventListener(HUMAN_EVENTS[i], onHumanInput, true);
    }
  }

  // Слить событие в накопитель: флаги складываются через OR, поэтому
  // возврат неотправленной пачки не затирает новые события.
  function merge(ct, pos, v, c) {
    var k = ct + ':' + pos;
    var e = state.pending[k];
    if (!e) {
      e = { ct: ct, pos: pos, v: 0, c: 0 };
      state.pending[k] = e;
    }
    if (v) {
      e.v = 1;
    }
    if (c) {
      e.c = 1;
    }
  }

  function putBack(batch) {
    for (var i = 0; i < batch.length; i++) {
      merge(batch[i].ct, batch[i].pos, batch[i].v, batch[i].c);
    }
  }

  function hasPending() {
    for (var k in state.pending) {
      if (state.pending.hasOwnProperty(k)) {
        return true;
      }
    }
    return false;
  }

  // Забрать из накопителя одну пачку: неизменяемые копии событий. Взятое
  // сразу удаляется из накопителя, события во время запроса попадут в новые
  // записи и ответ на эту пачку их не тронет.
  function takeBatch(clicksFirst) {
    var all = [];
    for (var k in state.pending) {
      if (state.pending.hasOwnProperty(k)) {
        all.push(k);
      }
    }
    if (clicksFirst) {
      all.sort(function (a, b) {
        return state.pending[b].c - state.pending[a].c;
      });
    }
    var batch = [];
    var bytes = state.token.length + 40;
    for (var i = 0; i < all.length && batch.length < MAX_EVENTS; i++) {
      var e = state.pending[all[i]];
      var copy = { ct: e.ct, pos: e.pos, v: e.v, c: e.c };
      var size = JSON.stringify(copy).length + 1;
      if (batch.length && bytes + size > MAX_BYTES) {
        break;
      }
      bytes += size;
      batch.push(copy);
      delete state.pending[all[i]];
    }
    return batch;
  }

  function b64urlDecode(s) {
    s = String(s).replace(/-/g, '+').replace(/_/g, '/');
    while (s.length % 4) {
      s += '=';
    }
    try {
      return atob(s);
    } catch (e) {
      return '';
    }
  }

  // Метка — base64url("i<id>") + "." + подпись. Открытую часть читаем здесь
  // только для проверки формата; подпись целиком проверяет сервер.
  function labelOf(el) {
    var raw = el.getAttribute('data-ct');
    if (!raw) {
      return '';
    }
    var decoded = b64urlDecode(raw.split('.')[0]);
    if (!decoded || decoded.charAt(0) !== 'i') {
      return '';
    }
    var id = parseInt(decoded.slice(1), 10);
    if (!isFinite(id) || id <= 0) {
      return '';
    }
    return raw;
  }

  function posOf(el) {
    var p = parseInt(el.getAttribute('data-ct-pos') || '', 10);
    if (isFinite(p) && p >= 0) {
      return p;
    }
    return el.__ctPos;
  }

  function pageHidden() {
    return document.visibilityState === 'hidden';
  }

  // Показ засчитывается, когда тумба провисела в видимой области достаточно
  // времени при видимой вкладке; проверяет это один общий таймер по видимым
  // тумбам, а не по всему документу.
  var visible = [];

  function markShown(el) {
    var ct = labelOf(el);
    var pos = posOf(el);
    if (!ct || pos === undefined) {
      return true;
    }
    var k = ct + ':' + pos;
    if (state.shown[k]) {
      return true;
    }
    if (typeof el.__ctVisibleSince !== 'number' || pageHidden() ||
      Date.now() - el.__ctVisibleSince < SHOW_MIN_MS) {
      return false;
    }
    state.shown[k] = 1;
    merge(ct, pos, 1, 0);
    return true;
  }

  // Время видимости копится только при видимой вкладке: при скрытии
  // сбрасываем, при возврате запускаем заново для тумб в видимой области.
  function resetClocks(running) {
    var now = Date.now();
    for (var i = 0; i < visible.length; i++) {
      visible[i].__ctVisibleSince = running ? now : null;
    }
  }

  var observer = null;
  if (typeof IntersectionObserver === 'function') {
    observer = new IntersectionObserver(function (entries) {
      for (var i = 0; i < entries.length; i++) {
        var entry = entries[i];
        var el = entry.target;
        var idx = visible.indexOf(el);
        if (entry.isIntersecting && entry.intersectionRatio >= SHOW_MIN_RATIO) {
          if (idx < 0) {
            el.__ctVisibleSince = pageHidden() ? null : Date.now();
            visible.push(el);
          }
        } else if (idx >= 0) {
          el.__ctVisibleSince = null;
          visible.splice(idx, 1);
        }
      }
    }, { threshold: [SHOW_MIN_RATIO] });
  }

  // Пронумеровать тумбу и отдать её наблюдателю. Повторный вызов ничего не
  // делает, поэтому одна и та же тумба из разных корней учитывается один раз.
  function track(el) {
    if (el.__ctObserved) {
      return;
    }
    el.__ctObserved = true;
    if (el.__ctPos === undefined) {
      el.__ctPos = state.pos++;
    }
    // Без IntersectionObserver показ не засчитываем вовсе: клик и так
    // уходит как показ плюс клик.
    if (observer) {
      observer.observe(el);
    }
  }

  // Ещё не учтённые тумбы корня в порядке документа: сам корень
  // (querySelectorAll его не возвращает) и всё, что внутри.
  function collect(root, out) {
    if (isThumb(root) && !root.__ctObserved) {
      out.push(root);
    }
    var list = root.querySelectorAll('[data-ct]');
    for (var i = 0; i < list.length; i++) {
      if (!list[i].__ctObserved) {
        out.push(list[i]);
      }
    }
  }

  function observe(root) {
    if (state.stopped) {
      return;
    }
    var found = [];
    collect(root || document, found);
    for (var i = 0; i < found.length; i++) {
      track(found[i]);
    }
  }

  function byDocumentOrder(a, b) {
    if (a === b) {
      return 0;
    }
    return a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1;
  }

  // Добавленные в документ узлы с тумбами, ждущие разбора.
  var added = [];

  // Разбор добавленного: фрагменты могли прийти в любом порядке, а позиция —
  // это порядок в документе, поэтому новые тумбы сначала сортируем. Повторы
  // из вложенных корней отсекает track.
  function observeAdded() {
    var roots = added;
    added = [];
    if (state.stopped) {
      return;
    }
    var found = [];
    var i;
    for (i = 0; i < roots.length; i++) {
      // Узел успели убрать из документа — его тумбы не нумеруем.
      if (document.documentElement.contains(roots[i])) {
        collect(roots[i], found);
      }
    }
    found.sort(byDocumentOrder);
    for (i = 0; i < found.length; i++) {
      track(found[i]);
    }
  }

  // Изменение DOM: запоминаем только добавленные узлы с тумбами. Полный
  // обход документа на каждое изменение слишком дорог там, где DOM меняется
  // постоянно, а тумб при этом не прибавляется.
  function onMutations(records) {
    if (state.stopped) {
      return;
    }
    var was = added.length;
    for (var i = 0; i < records.length; i++) {
      var nodes = records[i].addedNodes;
      for (var j = 0; j < nodes.length; j++) {
        var node = nodes[j];
        if (node.nodeType === 1 && (isThumb(node) || node.querySelector('[data-ct]'))) {
          added.push(node);
        }
      }
    }
    // Один таймер на окно: заводим его вместе с первым узлом в очереди.
    if (!was && added.length) {
      setTimeout(observeAdded, 250);
    }
  }

  function clickOf(el) {
    if (state.stopped) {
      return;
    }
    var ct = labelOf(el);
    if (!ct || state.clicked[ct]) {
      return;
    }
    var pos = posOf(el);
    if (pos === undefined) {
      return;
    }
    state.clicked[ct] = 1;
    state.shown[ct + ':' + pos] = 1;
    // Клик всегда идёт с показом: он должен засчитаться, даже если пачка с
    // самим показом дойдёт позже или не дойдёт вовсе.
    merge(ct, pos, 1, 1);
    if (state.inflight) {
      state.again = true;
    } else if (!state.failures) {
      flush();
    }
  }

  function closest(el, test) {
    while (el && el.nodeType === 1) {
      if (test(el)) {
        return el;
      }
      el = el.parentNode;
    }
    return null;
  }

  function isLink(el) {
    return el.tagName && el.tagName.toLowerCase() === 'a' && el.hasAttribute('href');
  }

  function isThumb(el) {
    return el.hasAttribute && el.hasAttribute('data-ct');
  }

  // Клик засчитываем, только если он открывает ссылку тумбы: ссылка внутри
  // элемента data-ct, сама им является или содержит его.
  function onClick(ev) {
    if (ev.type === 'auxclick' && ev.button !== 1) {
      return;
    }
    // Клик с клавиатуры (Enter по ссылке) приходит без pointerdown.
    onHumanInput(ev);
    var link = closest(ev.target, isLink);
    if (!link) {
      return;
    }
    // Элемент с data-ct-skip внутри ссылки (жалоба, меню и т.п.) тумбу не
    // открывает: клик по нему не считаем.
    for (var el = ev.target; el && el.nodeType === 1; el = el.parentNode) {
      if (el.hasAttribute('data-ct-skip')) {
        return;
      }
      if (el === link) {
        break;
      }
    }
    var thumb = closest(link, isThumb);
    if (!thumb && link.querySelector) {
      thumb = link.querySelector('[data-ct]');
    }
    if (thumb) {
      clickOf(thumb);
    }
  }

  function stop() {
    state.stopped = true;
    state.pending = {};
    if (state.timer) {
      clearTimeout(state.timer);
      state.timer = null;
    }
    if (state.showTimer) {
      clearInterval(state.showTimer);
      state.showTimer = null;
    }
    if (observer) {
      observer.disconnect();
    }
    visible = [];
  }

  function schedule() {
    if (state.stopped) {
      return;
    }
    if (state.timer) {
      clearTimeout(state.timer);
    }
    // Не позже конца срока токена: тогда последняя отправка уходит вовремя,
    // даже если интервал вырос после неудач.
    var left = STOP_AFTER - (Date.now() - state.startedAt);
    state.timer = setTimeout(tick, Math.max(0, Math.min(state.interval, left)));
  }

  function tick() {
    state.timer = null;
    if (Date.now() - state.startedAt >= STOP_AFTER) {
      expire();
      return;
    }
    flush();
    schedule();
  }

  // Срок токена подходит к концу: накопленное уходит в последний раз (ответ
  // уже не нужен, идущий запрос не ждём), дальше трекер молчит.
  function expire() {
    while (state.human && hasPending()) {
      send(JSON.stringify({ token: state.token, events: takeBatch(false) }), function () {});
    }
    stop();
  }

  // Обычная отправка: fetch с keepalive (переживает переход по ссылке), без
  // него — XHR. cb(status); сетевая ошибка — статус 0.
  function send(body, cb) {
    var finished = false;
    var finish = function (status) {
      if (!finished) {
        finished = true;
        cb(status);
      }
    };
    try {
      if (typeof window.fetch === 'function') {
        window.fetch(state.api, {
          method: 'POST',
          body: body,
          headers: { 'Content-Type': 'application/json' },
          credentials: 'same-origin',
          keepalive: true
        }).then(function (res) {
          finish(res.status);
        })['catch'](function () {
          finish(0);
        });
        return;
      }
      var xhr = new XMLHttpRequest();
      xhr.open('POST', state.api, true);
      xhr.setRequestHeader('Content-Type', 'application/json');
      xhr.onloadend = function () {
        finish(xhr.status);
      };
      xhr.send(body);
    } catch (e) {
      finish(0);
    }
  }

  function onResponse(status, batch) {
    if (state.stopped) {
      return;
    }
    if (status === 200) {
      state.failures = 0;
      state.interval = FLUSH_INTERVAL;
      if (state.again) {
        state.again = false;
        flush();
      }
      return;
    }
    if (status === 400 || status === 401 || status === 403 || status === 404 || status === 413) {
      // Сервер отверг пачку окончательно: повтор ничего не даст.
      stop();
      return;
    }
    // Сеть, 503 и прочие 5xx — вернуть пачку и повторить позже реже.
    putBack(batch);
    state.again = false;
    state.failures++;
    if (state.failures >= MAX_FAILURES) {
      stop();
      return;
    }
    state.interval *= 2;
    schedule();
  }

  function flush() {
    if (state.stopped || state.inflight || !state.human || !hasPending()) {
      return;
    }
    var batch = takeBatch(false);
    state.inflight = true;
    send(JSON.stringify({ token: state.token, events: batch }), function (status) {
      state.inflight = false;
      onResponse(status, batch);
    });
  }

  // Уход со страницы: маячком, кликами вперёд, пачками в пределах лимитов.
  // Ответ маячка прочитать нельзя, да он и не нужен.
  function beacon() {
    if (state.stopped || !state.human || !navigator.sendBeacon) {
      return;
    }
    while (hasPending()) {
      var batch = takeBatch(true);
      var body = JSON.stringify({ token: state.token, events: batch });
      var ok = false;
      try {
        ok = navigator.sendBeacon(state.api, new Blob([body], { type: 'application/json' }));
      } catch (e) {
        ok = false;
      }
      if (!ok) {
        putBack(batch);
        return;
      }
    }
  }

  function onHide() {
    resetClocks(false);
    beacon();
  }

  function onShow() {
    if (state.stopped) {
      return;
    }
    resetClocks(true);
    schedule();
  }

  function start() {
    for (var i = 0; i < HUMAN_EVENTS.length; i++) {
      window.addEventListener(HUMAN_EVENTS[i], onHumanInput, { capture: true, passive: true });
    }
    observe(document);
    document.addEventListener('click', onClick, true);
    document.addEventListener('auxclick', onClick, true);
    // Подгрузка тумб (бесконечный скролл, аякс) — нумеруем и следим.
    if (typeof MutationObserver === 'function') {
      new MutationObserver(onMutations)
        .observe(document.documentElement, { childList: true, subtree: true });
    }
    state.showTimer = setInterval(function () {
      for (var i = visible.length - 1; i >= 0; i--) {
        // Засчитанную тумбу из списка видимых убираем: показ один раз.
        if (markShown(visible[i])) {
          visible.splice(i, 1);
        }
      }
    }, 1000);
    schedule();
    window.addEventListener('pagehide', onHide);
    // Восстановление из bfcache — тот же просмотр: shown/clicked сохраняются.
    window.addEventListener('pageshow', function (ev) {
      if (ev && ev.persisted) {
        onShow();
      }
    });
    document.addEventListener('visibilitychange', function () {
      if (pageHidden()) {
        onHide();
      } else {
        onShow();
      }
    });
  }

  // API для SPA и ручной разметки.
  window._ct = {
    observe: observe,
    flush: flush,
    click: function (el) {
      if (el && el.nodeType === 1) {
        clickOf(el);
      }
    }
  };

  start();
})();
