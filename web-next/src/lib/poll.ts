/**
 * A repeating refresh for a panel that polls (DAN-588).
 *
 * With `pauseWhenHidden` a tick that falls while the tab is hidden is
 * skipped, and the refresh runs once when the tab is shown again, so a tab
 * left in the background asks for nothing and is current the moment it is
 * looked at. Without it this is a plain `setInterval`: every tick runs,
 * hidden or not, and nothing listens for visibility.
 *
 * Returns the function that stops it.
 */
export interface PollPage {
  visibilityState: string
  addEventListener: (type: 'visibilitychange', fn: () => void) => void
  removeEventListener: (type: 'visibilitychange', fn: () => void) => void
}

export function startPoll(
  load: () => void,
  everyMs: number,
  pauseWhenHidden: boolean,
  page: PollPage | undefined = typeof document === 'undefined'
    ? undefined
    : document,
): () => void {
  if (!pauseWhenHidden || !page) {
    const timer = setInterval(load, everyMs)
    return () => clearInterval(timer)
  }
  const visible = () => page.visibilityState !== 'hidden'
  const timer = setInterval(() => {
    if (visible()) load()
  }, everyMs)
  const onVisibility = () => {
    if (visible()) load()
  }
  page.addEventListener('visibilitychange', onVisibility)
  return () => {
    clearInterval(timer)
    page.removeEventListener('visibilitychange', onVisibility)
  }
}
