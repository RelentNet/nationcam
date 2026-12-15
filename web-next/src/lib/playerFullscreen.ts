// Some browsers only support fullscreen on the video itself. Keep the
// standard player's state tied to fullscreenchange even if a request fails.
export async function togglePlayerFullscreen(
  container: HTMLElement,
  video: (HTMLVideoElement & { webkitEnterFullscreen?: () => void }) | null,
  resetZoom: () => void,
) {
  const doc = container.ownerDocument
  try {
    if (doc.fullscreenElement) {
      if (typeof doc.exitFullscreen === 'function') await doc.exitFullscreen()
    } else if (typeof container.requestFullscreen === 'function') {
      resetZoom()
      await container.requestFullscreen()
    } else if (typeof video?.webkitEnterFullscreen === 'function') {
      resetZoom()
      video.webkitEnterFullscreen()
    }
  } catch {
    // A browser can throw synchronously (e.g. video not ready) or reject.
  }
}
