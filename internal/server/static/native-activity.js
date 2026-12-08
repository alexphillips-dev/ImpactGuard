export function watchNativeActivity({eventURL, request, update}) {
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
    const timeout = setTimeout(() => requestToken.abort(), 7000);
    try {
      const result = await request(requestToken.signal);
      if (active && pending === requestToken && !requestToken.signal.aborted) update(result);
    } catch {
      // Inventory and manual refresh are usable when native activity is unavailable.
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
      subscription.addEventListener('message', event => {
        if (event.data === 'ready') wake();
      });
    }
    schedule(0);
  }

  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('pagehide', pause);
  window.addEventListener('pageshow', visibilityChanged);
  visibilityChanged();
}

export async function finishNativeCapture(result, fetchTask, signal) {
  if (result?.status === 'ok') return result;
  if (result?.status !== 'queued' || !/^[0-9a-f]{13}$/.test(result.task_id ?? '')) {
    throw new TypeError('Unexpected native capture response.');
  }
  while (!signal.aborted) {
    const task = await fetchTask(result.task_id, signal);
    signal.throwIfAborted();
    if (task?.task_id !== result.task_id) throw new TypeError('Unexpected native capture task.');
    if (task.status === 'done') {
      return {status: 'ok', ...(typeof task.warning === 'string' ? {warning: task.warning} : {})};
    }
    if (!['queued', 'running'].includes(task?.status)) throw new Error('Native capture did not complete.');
    await new Promise(resolve => setTimeout(resolve, 1000));
  }
  throw signal.reason;
}
