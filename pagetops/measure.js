// Reads the top of the page in the browser that drew it: where the thing the
// page is for starts, and what sits above it. Answers null while the page
// shows nothing there yet. at is the selector the member's list gives.
(at) => {
  const LETTERS = 40;
  // Words set in a font of the machine's wrap where that machine wraps them,
  // so they are set in the check's font. A font the page brings stays.
  const named = (list) => list.split(',').map((n) => n.trim().replace(/^["']|["']$/g, '').toLowerCase());
  const brought = new Set([...document.fonts].flatMap((f) => named(f.family)));
  for (const el of document.querySelectorAll('body, body *')) {
    const names = named(getComputedStyle(el).fontFamily);
    if (el.style && !brought.has(names[0])) el.style.setProperty('font-family', names.some((n) => /mono|menlo|consolas|courier/.test(n)) ? 'pagetops-mono' : 'pagetops-sans', 'important');
  }
  const loose = (el) => getComputedStyle(el).display === 'contents';
  const shown = (el) => {
    // An element with no box of its own shows when what holds it does.
    if (loose(el)) return !el.parentElement || shown(el.parentElement);
    if (!el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return false;
    const r = el.getBoundingClientRect();
    // A name kept for a screen reader is drawn a pixel square, clipped away.
    return r.width > 1 || r.height > 1;
  };
  let start = [...document.querySelectorAll(at)].find(shown);
  while (start && loose(start)) start = [...start.children].find(shown);
  if (!start) return null;
  // An open drawer is the page while it is open: what it lies over is behind it.
  const drawer = start.closest('dialog,[role=dialog]');
  const main = drawer ?? start.closest('main') ?? document.body;
  // A page may open scrolled to a part of it: its top is where it starts unscrolled.
  let scrolled = 0;
  for (let el = start.parentElement; el; el = el.parentElement) scrolled += el.scrollTop;
  const box = start.getBoundingClientRect();
  const top = box.top;

  const boxes = [];
  const put = (el, r, text) => {
    if (r.width < 2 || r.height < 2) return;
    // The page starts below the middle of whatever counts as above it.
    if (r.top + r.height / 2 >= top) return;
    boxes.push({ el, top: r.top, bottom: r.bottom, left: r.left, text });
  };
  const CONTROL = 'button,input,select,textarea,canvas,video,meter,progress,[role=button]';
  const PICTURE = 'img,svg,[role=img]';
  // One control however it is set: a name over its field, a count over its tab.
  const SET = 'a,label,summary';
  const SHORT = 72;
  const inline = (el) => /^(inline|contents)/.test(getComputedStyle(el).display);
  // Words that run on as one text are one line however often they wrap, so
  // a font a little wider on another machine changes no count.
  const prose = (el) => !inline(el) && !el.querySelector(CONTROL) && [...el.querySelectorAll('*')].every((k) => k.closest('svg') || inline(k)) && el.innerText?.trim();
  const walk = (el) => {
    if (el === start || !shown(el)) return;
    // A column that runs down beside the part takes no room above it.
    const at = el.getBoundingClientRect();
    if (!loose(el) && !el.contains(start) && at.bottom > top + 1 && (at.right <= box.left + 1 || at.left >= box.right - 1)) return;
    if (el.matches('h1') || prose(el)) {
      const words = document.createRange();
      words.selectNodeContents(el);
      return put(el, words.getBoundingClientRect(), el.innerText);
    }
    if (el.matches(CONTROL) || el.matches(PICTURE) || (el.matches(SET) && !loose(el) && at.height <= SHORT)) return put(el, el.getBoundingClientRect(), el.selectedOptions?.[0]?.text || el.innerText || el.getAttribute('aria-label') || el.getAttribute('placeholder') || '');
    for (const n of el.childNodes) {
      if (n.nodeType === Node.ELEMENT_NODE) walk(n);
      else if (n.nodeType === Node.TEXT_NODE && n.data.trim()) {
        const range = document.createRange();
        range.selectNodeContents(n);
        for (const r of range.getClientRects()) put(el, r, n.data);
      }
    }
  };
  walk(main);

  // The fewest lines that pass through the middle half of every box.
  const lines = (list) => {
    const inner = list.map((b) => ({ b, from: b.top + (b.bottom - b.top) / 4, to: b.bottom - (b.bottom - b.top) / 4 })).sort((x, y) => x.to - y.to);
    const out = [];
    let at = -Infinity;
    for (const i of inner) {
      if (i.from > at) {
        at = i.to;
        out.push([]);
      }
      out[out.length - 1].push(i.b);
    }
    return out;
  };
  // An alert of one line is let through; a taller one counts, each line of it.
  const ALERT = '[role=alert],[role=status],[role=note]';
  const counted = [];
  const alerts = new Map();
  for (const b of boxes) {
    const a = b.el.closest(ALERT);
    if (a && !a.contains(start)) alerts.set(a, [...(alerts.get(a) ?? []), b]);
    else counted.push(b);
  }
  let free = 1;
  for (const list of alerts.values()) {
    if (free > 0 && lines(list).length === 1) free -= 1;
    else counted.push(...list);
  }
  const said = (list) => [...new Set(list.sort((x, y) => x.left - y.left).map((b) => b.text.replace(/\s+/g, ' ').trim()).filter(Boolean))].join(' | ').slice(0, 120) || '(a picture or a control)';

  // The first words of what the page is for, so a part put inside its top is seen too.
  let first = '';
  const read = (el) => {
    if (first.length >= LETTERS || !shown(el)) return;
    for (const n of el.childNodes) {
      if (first.length >= LETTERS) return;
      if (n.nodeType === Node.ELEMENT_NODE) read(n);
      else if (n.nodeType === Node.TEXT_NODE && n.data.trim()) first += ` ${n.data}`;
    }
  };
  read(start);
  return {
    top: Math.round(top + scrolled - (drawer?.getBoundingClientRect().top ?? 0)),
    above: lines(counted).map(said),
    first,
    title: !!start.querySelector('h1'),
    busy: document.readyState !== 'complete' || document.fonts.status === 'loading' || !!main.querySelector('[aria-busy=true]'),
  };
}
