import { describe, expect, it, vi } from 'vitest'
import { togglePlayerFullscreen } from './playerFullscreen'

function player() {
  const container = { ownerDocument: {} } as HTMLElement
  const video = Object.assign({} as HTMLVideoElement, {
    webkitEnterFullscreen: vi.fn(),
  })
  return { container, video, reset: vi.fn() }
}

describe('player fullscreen', () => {
  it('leaves playback and zoom alone when fullscreen is unavailable', async () => {
    const { container, reset } = player()
    await togglePlayerFullscreen(container, {} as HTMLVideoElement, reset)
    await togglePlayerFullscreen(container, null, reset)
    expect(reset).not.toHaveBeenCalled()
  })

  it('uses native video fullscreen when the container API is absent', async () => {
    const { container, video, reset } = player()
    await togglePlayerFullscreen(container, video, reset)
    expect(video.webkitEnterFullscreen).toHaveBeenCalledOnce()
    expect(reset).toHaveBeenCalledOnce()
  })

  it('prefers the container and exits without another entry attempt', async () => {
    const { container, video, reset } = player()
    container.requestFullscreen = vi.fn().mockResolvedValue(undefined)
    await togglePlayerFullscreen(container, video, reset)
    const exitFullscreen = vi.fn()
    Object.assign(container.ownerDocument, {
      fullscreenElement: container,
      exitFullscreen,
    })
    await togglePlayerFullscreen(container, video, reset)
    expect(container.requestFullscreen).toHaveBeenCalledOnce()
    expect(video.webkitEnterFullscreen).not.toHaveBeenCalled()
    expect(reset).toHaveBeenCalledOnce()
    expect(exitFullscreen).toHaveBeenCalledOnce()
  })

  it('handles synchronous errors and rejected requests', async () => {
    const { container, video, reset } = player()
    video.webkitEnterFullscreen.mockImplementation(() => {
      throw new Error('not ready')
    })
    await togglePlayerFullscreen(container, video, reset)
    container.requestFullscreen = vi.fn().mockRejectedValue(new Error('denied'))
    await togglePlayerFullscreen(container, video, reset)
    expect(video.webkitEnterFullscreen).toHaveBeenCalledOnce()
    expect(container.requestFullscreen).toHaveBeenCalledOnce()
    expect(reset).not.toHaveBeenCalled()
  })
})
