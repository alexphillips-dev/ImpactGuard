const ages = ['under_1m', '1m_to_15m', '15m_to_1h', '1h_to_1d', '1d_to_7d', 'over_7d', 'future', 'unknown'];
const fileStates = ['available', 'absent', 'rejected', 'invalid', 'unknown'];
const eventKinds = ['array-log', 'configuration', 'docker', 'hardware', 'libvirt', 'mover', 'network', 'storage', 'storage-log'];
const workloadScopes = ['full', 'targeted', 'reuse_if_current'];
const modeValues = ['observed', 'targeted', 'fallback_full', 'reused', 'deferred'];
const maxCaptureTargets = 24;

const record = value => Boolean(value) && typeof value === 'object' && !Array.isArray(value);
const category = (value, allowed, fallback = 'unknown') => allowed.includes(value) ? value : fallback;
const targets = (value, scope) => scope === 'targeted' && Number.isSafeInteger(value) ? Math.max(0, Math.min(maxCaptureTargets, value)) : 0;

function events(values) {
  const input = Array.isArray(values) ? values.slice(0, 32) : [];
  return eventKinds.filter(kind => input.includes(kind));
}

export function projectRuntimeDetail(value) {
  if (!record(value) || !record(value.watcher) || !record(value.files)) return undefined;
  const {watcher, files} = value;
  const recordState = category(watcher.record_state, fileStates);
  const rateLimit = category(files.rate_limit_file, fileStates);
  const observed = recordState === 'available';
  const watcherState = observed ? category(watcher.state, ['active', 'stale', 'unavailable']) : 'unavailable';
  const lastCaptureAge = rateLimit === 'available' ? category(files.last_accepted_capture_age, ages) : 'unknown';
  return {
    watcher: {
      state: watcherState,
      record_state: recordState,
      heartbeat_age: observed ? category(watcher.heartbeat_age, ages) : 'unknown',
      last_change_age: observed ? category(watcher.last_change_age, ages) : 'unknown',
      mover_state: category(watcher.mover_state, ['idle', 'active']),
      mover_phase: category(watcher.mover_phase, ['idle', 'running', 'tracking']),
      storage_pending: observed && watcher.storage_pending === true,
      refreshing: watcherState === 'active' && watcher.refreshing === true,
      event_kinds: observed ? events(watcher.event_kinds) : [],
    },
    files: {
      capture_lock_file: category(files.capture_lock_file, fileStates),
      watcher_lock_file: category(files.watcher_lock_file, fileStates),
      source_generation_file: category(files.source_generation_file, fileStates),
      rate_limit_file: rateLimit,
      last_accepted_capture_age: lastCaptureAge,
      rate_limited: lastCaptureAge === 'under_1m' && files.rate_limited === true,
    },
  };
}

export function projectAttemptScope(value) {
  if (!record(value)) return {};
  const trigger = category(value.trigger, ['webgui', 'watcher']);
  const docker = category(value.docker, workloadScopes);
  const libvirt = category(value.libvirt, workloadScopes);
  return {
    scope: {
      trigger,
      docker,
      libvirt,
      storage: category(value.storage, ['full', 'reuse_if_current', 'deferred']),
      docker_targets: targets(value.docker_targets, docker),
      libvirt_targets: targets(value.libvirt_targets, libvirt),
      event_kinds: trigger === 'watcher' ? events(value.event_kinds) : [],
    },
  };
}

export function projectSourceMode(value) {
  const mode = category(value.mode, modeValues, '');
  return {...(mode && {mode}), ...(value.retained === true && {retained: true})};
}
