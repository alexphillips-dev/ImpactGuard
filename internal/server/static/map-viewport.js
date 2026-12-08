export const maxMapScale = 3;

const minMapScale = 0.05;
const maxFitScale = 1.13;
const dragThreshold = 4;
const panStep = 40;
const nudgeStep = 8;
const focusPadding = 8;
const arrowDirections = new Map([
  ['ArrowLeft', [-1, 0]], ['ArrowRight', [1, 0]], ['ArrowUp', [0, -1]], ['ArrowDown', [0, 1]],
]);

function revealOffset(start, end, near, far) {
  if (end - start <= far - near) {
    return Math.max(near - start, 0) + Math.min(far - end, 0);
  }
  return end <= near || start >= far ? (near + far - start - end) / 2 : 0;
}

export function createMapViewport(diagram, svg, plot, {moveNode, onScale}) {
  // A fixed SVG surface uses viewport pixels. Only the inner scene transforms.
  svg.removeAttribute('viewBox');
  let bounds;
  let camera;
  let size;
  let drag;
  let suppressClick = false;

  function applyCamera() {
    plot.setAttribute('transform', `translate(${camera.x} ${camera.y}) scale(${camera.scale})`);
  }

  function fit() {
    if (!bounds || diagram.hidden) return;
    const {width, height} = svg.getBoundingClientRect();
    if (!width || !height) return;
    size = {width, height};
    const padding = Math.min(20, width * 0.05, height * 0.05);
    const scale = Math.min(
      maxFitScale,
      (width - 2 * padding) / Math.max(1, bounds.right - bounds.left),
      (height - 2 * padding) / Math.max(1, bounds.bottom - bounds.top),
    );
    camera = {
      x: (width - (bounds.left + bounds.right) * scale) / 2,
      y: (height - (bounds.top + bounds.bottom) * scale) / 2,
      scale,
      minimumScale: Math.min(scale, minMapScale),
    };
    applyCamera();
    onScale(scale, camera.minimumScale);
  }

  function resize() {
    if (diagram.hidden) return;
    if (!camera) {
      fit();
      return;
    }
    const {width, height} = svg.getBoundingClientRect();
    if (!width || !height || (width === size.width && height === size.height)) return;
    camera.x += (width - size.width) / 2;
    camera.y += (height - size.height) / 2;
    size = {width, height};
    applyCamera();
  }

  function setBounds(nextBounds) {
    bounds = nextBounds;
    resize();
  }

  function zoomAt(factor, x, y) {
    if (!camera || !Number.isFinite(factor) || factor <= 0) return;
    const scale = Math.min(maxMapScale, Math.max(camera.minimumScale, camera.scale * factor));
    if (scale === camera.scale) return;
    const ratio = scale / camera.scale;
    camera.x = x - (x - camera.x) * ratio;
    camera.y = y - (y - camera.y) * ratio;
    camera.scale = scale;
    applyCamera();
    onScale(scale, camera.minimumScale);
  }

  function zoomBy(factor) {
    resize();
    if (camera && !diagram.hidden) zoomAt(factor, size.width / 2, size.height / 2);
  }

  function pan(dx, dy) {
    camera.x += dx;
    camera.y += dy;
    applyCamera();
  }

  function cancelDrag() {
    if (!drag) return;
    const {capture, pointer, moved} = drag;
    drag = undefined;
    if (moved) suppressClick = true;
    window.removeEventListener('blur', cancelDrag);
    delete diagram.dataset.dragging;
    if (capture.hasPointerCapture(pointer)) capture.releasePointerCapture(pointer);
  }

  function reset() {
    cancelDrag();
    bounds = undefined;
    size = undefined;
    camera = undefined;
    plot.removeAttribute('transform');
  }

  svg.addEventListener('wheel', event => {
    if (diagram.hidden || event.ctrlKey || event.metaKey || !event.deltaY) return;
    resize();
    if (!camera) return;
    event.preventDefault();
    if (drag?.moved) return;
    const {left, top} = svg.getBoundingClientRect();
    const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? size.height : 1;
    const delta = Math.max(-600, Math.min(600, event.deltaY * unit));
    zoomAt(Math.exp(-delta * 0.0018), event.clientX - left, event.clientY - top);
  }, {passive: false});

  svg.addEventListener('pointerdown', event => {
    if (!event.isPrimary || event.button !== 0 || drag) return;
    suppressClick = false;
    if (!camera || diagram.hidden || event.target.closest('.map-edge')) return;
    const node = event.target.closest('.map-node');
    // Capture the original hit element so a tap still reaches its node handler.
    const capture = event.target;
    const pointer = event.pointerId;
    capture.setPointerCapture(pointer);
    drag = {capture, pointer, node: node?.dataset.nodeId, x: event.clientX, y: event.clientY, moved: false};
    window.addEventListener('blur', cancelDrag);
  });

  svg.addEventListener('pointermove', event => {
    if (drag?.pointer !== event.pointerId) return;
    const dx = event.clientX - drag.x;
    const dy = event.clientY - drag.y;
    if (!drag.moved) {
      if (Math.hypot(dx, dy) < dragThreshold) return;
      drag.moved = true;
      diagram.dataset.dragging = drag.node ? 'node' : 'pan';
    }
    drag.x = event.clientX;
    drag.y = event.clientY;
    if (drag.node) moveNode(drag.node, dx / camera.scale, dy / camera.scale);
    else pan(dx, dy);
  });

  for (const type of ['pointerup', 'pointercancel', 'lostpointercapture']) {
    svg.addEventListener(type, event => {
      if (drag?.pointer === event.pointerId) cancelDrag();
    });
  }

  svg.addEventListener('click', event => {
    if (!suppressClick || event.detail === 0) return;
    suppressClick = false;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);

  svg.addEventListener('focusin', event => {
    if (!camera || diagram.hidden || !event.target.matches(':is(.map-node, .map-edge):focus-visible')) return;
    const viewport = svg.getBoundingClientRect();
    const target = event.target.getBoundingClientRect();
    const inset = Math.min(focusPadding, viewport.width / 4, viewport.height / 4);
    const dx = revealOffset(target.left, target.right, viewport.left + inset, viewport.right - inset);
    const dy = revealOffset(target.top, target.bottom, viewport.top + inset, viewport.bottom - inset);
    if (dx || dy) pan(dx, dy);
  });

  diagram.addEventListener('keydown', event => {
    const direction = arrowDirections.get(event.key);
    if (!camera || drag || !direction || event.altKey || event.ctrlKey || event.metaKey) return;
    const node = event.target.closest('.map-node');
    if (!node && event.target !== diagram) return;
    event.preventDefault();
    const [x, y] = direction;
    const speed = event.shiftKey ? 3 : 1;
    if (node) moveNode(node.dataset.nodeId, x * nudgeStep * speed / camera.scale, y * nudgeStep * speed / camera.scale);
    else pan(-x * panStep * speed, -y * panStep * speed);
  });

  const observer = new ResizeObserver(resize);
  observer.observe(svg);
  const visibility = new MutationObserver(resize);
  visibility.observe(diagram, {attributes: true, attributeFilter: ['hidden']});
  return {setBounds, reset, fit, zoomBy, cancelDrag};
}
