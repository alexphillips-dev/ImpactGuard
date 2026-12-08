const numbers = new Intl.NumberFormat(document.documentElement.lang || undefined);
for (const tile of document.querySelectorAll('[data-impactguard-dashboard]')) {
  const summary = tile.querySelector('[data-ig-summary]');
  try {
    const response = await fetch(tile.dataset.statusUrl, {
      credentials: 'same-origin',
      cache: 'no-store',
      signal: AbortSignal.timeout(4000),
    });
    if (!response.ok) throw new Error('Inventory status unavailable');
    const status = await response.json();
    if (!['fresh', 'stale'].includes(status.capture_freshness) ||
        ![status.node_count, status.edge_count].every(n => Number.isSafeInteger(n) && n >= 0) ||
        !Array.isArray(status.coverage)) {
      throw new Error('Inventory status unavailable');
    }
    summary.textContent = status.freshness === 'stale' || status.capture_freshness === 'stale'
      ? tile.dataset.stale : tile.dataset.fresh;
    tile.querySelector('[data-ig-components]').textContent = numbers.format(status.node_count);
    tile.querySelector('[data-ig-dependencies]').textContent = numbers.format(status.edge_count);
    tile.querySelector('[data-ig-review]').textContent = numbers.format(status.coverage.filter(row =>
      row?.status !== 'complete' || row.stale === true).length);
    tile.querySelector('[data-ig-coverage]').hidden = false;
  } catch {
    summary.textContent = tile.dataset.unavailable;
  }
}
