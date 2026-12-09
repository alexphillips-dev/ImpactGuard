export function watchNativeActivity({eventURL, request, update, unavailable, detail}) {
  let timer;
  let pending;
  let subscription;
  let active = false;
  let wakeAgain = false;

  function schedule(delay) {
    clearTimeout(timer);
    if (active) timer = setTimeout(poll, delay);
  }

  function wake() {
    if (!active) return;
    if (pending) wakeAgain = true;
    else schedule(150);
  }

  async function poll() {
    const requestToken = new AbortController();
    pending = requestToken;
    const timeout = setTimeout(() => requestToken.abort(new DOMException('Activity check timed out', 'TimeoutError')), 7000);
    try {
      const result = await request(requestToken.signal);
      if (active && pending === requestToken) {
        if (requestToken.signal.aborted) unavailable();
        else update(result);
      }
    } catch {
      if (active && pending === requestToken) unavailable();
    } finally {
      clearTimeout(timeout);
      if (pending === requestToken) {
        pending = undefined;
        schedule(wakeAgain ? 150 : 10000);
        wakeAgain = false;
      }
    }
  }

  function pause() {
    active = false;
    clearTimeout(timer);
    pending?.abort();
    pending = undefined;
    wakeAgain = false;
    subscription?.close();
    subscription = undefined;
    detail?.transport('paused');
  }

  function visibilityChanged() {
    if (document.hidden) {
      pause();
      return;
    }
    if (active) return;
    active = true;
    if (eventURL === '/sub/impactguard-capture' && typeof EventSource === 'function') {
      subscription = new EventSource(eventURL);
      detail?.transport('connecting');
      subscription.addEventListener('open', () => detail?.transport('connected'));
      subscription.addEventListener('error', () => detail?.transport('retrying'));
      subscription.addEventListener('message', event => {
        if (event.data === 'ready') {
          detail?.event('sse_notification');
          wake();
        }
      });
    } else detail?.transport('polling');
    schedule(0);
  }

  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('pagehide', pause);
  window.addEventListener('pageshow', visibilityChanged);
  visibilityChanged();
}
