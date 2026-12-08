(() => {
  'use strict';

  // The native page loads this script with its workspace. Scope the marker to
  // that display box so Aurora headings elsewhere stay under the theme's control.
  const app = document.getElementById('impactguard-app');
  const displayBox = app?.dataset.apiGateway && app.closest('#displaybox');
  if (!displayBox) return;

  const stylePath = /^\/plugins\/Aurora-Theme\/styles\/enhance(?:-\d+)?\.css$/i;
  const scriptPath = /^\/plugins\/Aurora-Theme\/scripts\/enhance(?:-\d+)?\.js$/i;
  const assetSelector = 'link[rel~="stylesheet"][href], script[src]';

  function isAuroraAsset(address, path) {
    try {
      const url = new URL(address, document.baseURI);
      return url.origin === location.origin && path.test(url.pathname);
    } catch {
      return false;
    }
  }

  function updateHeading() {
    const enhancements = document.documentElement.classList.contains('tp-enhance');
    const active = Array.from(document.querySelectorAll(assetSelector)).some(asset => {
      if (asset.tagName === 'LINK') {
        return isAuroraAsset(asset.href, stylePath) && asset.sheet && !asset.disabled && !asset.sheet.disabled &&
          (!asset.media || matchMedia(asset.media).matches);
      }
      return enhancements && isAuroraAsset(asset.src, scriptPath);
    });
    displayBox.classList.toggle('ig-hide-aurora-heading', active);
  }

  updateHeading();
  const observer = new MutationObserver(updateHeading);
  observer.observe(document.documentElement, {attributes: true, attributeFilter: ['class']});
  observer.observe(document.head, {childList: true, subtree: true, attributes: true,
    attributeFilter: ['href', 'src', 'rel', 'media', 'disabled']});
  document.addEventListener('load', event => {
    if (event.target.matches?.(assetSelector)) updateHeading();
  }, true);
})();
