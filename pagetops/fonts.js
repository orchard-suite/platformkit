// Runs before a page's own scripts and gives it the check's two fonts, which
// measure.js puts in place of the ones each machine brings.
(sans, mono) => {
  for (const [name, data] of [['pagetops-sans', sans], ['pagetops-mono', mono]]) {
    document.fonts.add(new FontFace(name, Uint8Array.from(atob(data), (c) => c.charCodeAt(0)), { weight: '100 900' }));
  }
}
