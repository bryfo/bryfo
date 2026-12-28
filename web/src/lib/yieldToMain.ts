interface SchedulerLike {
  yield?: () => Promise<void>;
}

/**
 * Yield control back to the main thread so the browser can process pending
 * user input and paint updates before resuming heavy work (INP optimization).
 * Uses `scheduler.yield()` where supported, falling back to `setTimeout(0)`.
 */
export function yieldToMain(): Promise<void> {
  if (typeof globalThis !== 'undefined') {
    const sched = (globalThis as { scheduler?: SchedulerLike }).scheduler;
    if (sched && typeof sched.yield === 'function') {
      return sched.yield();
    }
  }
  return new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}
