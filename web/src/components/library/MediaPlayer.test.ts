import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { installMediaStub } from '../../testing/mediaStub'
import { expectNewLook } from '../../testing/newLook'
import MediaPlayer from './MediaPlayer.vue'

// The player of the Library (003/FR-022). That it really plays, jumps and ends is tested in web/e2e/library.spec.ts.

const track = { id: 'one', name: '01 Slow.mp3', opens_as: 'audio' } as const
const other = { id: 'two', name: '02 Fast.mp3', opens_as: 'audio' } as const
const video = { id: 'film', name: 'Lesson.mp4', opens_as: 'video' } as const

let media: ReturnType<typeof installMediaStub>
beforeEach(() => {
  media = installMediaStub()
})
enableAutoUnmount(afterEach)
afterEach(() => media.restore())

const player = (props: InstanceType<typeof MediaPlayer>['$props']) =>
  mount(MediaPlayer, { attachTo: document.body, props })

// fail has the media element report an error with this code.
async function fail(wrapper: ReturnType<typeof player>, code: number) {
  const element = wrapper.get('audio, video')
  Object.defineProperty(element.element, 'error', { value: { code }, configurable: true })
  await element.trigger('error')
}

describe('the player', () => {
  it('starts the file at once, with the controls of the browser and a download', () => {
    const wrapper = player({ file: track })

    const audio = wrapper.get('audio')
    expect(audio.attributes('src')).toBe('/api/v1/library/files/one/content')
    expect(audio.attributes('controls')).toBeDefined()
    expect(audio.attributes('preload')).toBe('metadata')
    expect(audio.attributes('loop')).toBeUndefined()
    expect(media.play.mock.contexts).toEqual([audio.element])
    expect(wrapper.get('section').attributes('aria-label')).toBe('Player')
    expect(wrapper.text()).toContain('01 Slow.mp3')
    expect(wrapper.get('a').attributes('href')).toBe(
      '/api/v1/library/files/one/content?download=true',
    )
    // Nothing is read out over the music.
    expect(wrapper.find('[role="status"], [role="alert"], [aria-live]').exists()).toBe(false)
    expectNewLook(wrapper)
  })

  it('shows a video in the page', () => {
    const wrapper = player({ file: video })

    expect(wrapper.get('video').attributes('playsinline')).toBeDefined()
    expect(wrapper.find('audio').exists()).toBe(false)
  })

  it('has the next file one press away, and starts nothing at the end', async () => {
    // The page gives the player what it asks for, and here nothing plays after that.
    const wrapper = player({
      file: track,
      next: other,
      onPlay: (file) => void wrapper.setProps({ file, next: undefined }),
    })
    await wrapper.get('audio').trigger('ended')
    expect(wrapper.get('audio').attributes('src')).toContain('/one/')
    expect(media.play).toHaveBeenCalledTimes(1)

    const next = wrapper.findAll('button').find((button) => button.text() === 'Next')!
    expect(next.attributes('aria-label')).toBe('Next: 02 Fast.mp3')
    ;(next.element as HTMLElement).focus()
    await next.trigger('click')
    await flushPromises()

    expect(wrapper.get('audio').attributes('src')).toBe('/api/v1/library/files/two/content')
    expect(media.play).toHaveBeenCalledTimes(2)
    expect(wrapper.findAll('button').map((button) => button.attributes('aria-label'))).toEqual([
      'Close the player',
    ])
    // The button that had the focus is gone.
    expect(document.activeElement).toBe(wrapper.get('[title="02 Fast.mp3"]').element)
  })

  it('starts a file from its beginning when it is pressed again', async () => {
    const wrapper = player({ file: track })
    wrapper.get('audio').element.currentTime = 7

    await wrapper.setProps({ file: { ...track } })

    expect(wrapper.get('audio').element.currentTime).toBe(0)
    expect(media.play).toHaveBeenCalledTimes(2)
  })

  it.each([
    [2, 'The file could not be loaded. Its folder may be out of reach.'],
    [3, 'The browser cannot play this file.'],
    [
      4,
      'The browser cannot play this file, or it could not be loaded: it may be gone, or its folder out of reach.',
    ],
  ])('says what went wrong with the error %i, and offers the download', async (code, message) => {
    const wrapper = player({ file: track, next: other })
    await fail(wrapper, code)

    expect(wrapper.get('[role="alert"]').text()).toContain(message)
    expect(wrapper.get('audio').classes()).toContain('hidden')
    expect(wrapper.get('a').text()).toBe('Download')

    // Another press is another try, of this file or the next one.
    await wrapper.setProps({ file: { ...track } })
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('audio').classes()).not.toContain('hidden')
    expect(media.load).toHaveBeenCalledTimes(1)
  })

  it('leaves an element behind when the kind changes, with its loading and its late failure', async () => {
    const wrapper = player({ file: track })
    const audio = wrapper.get('audio').element

    await wrapper.setProps({ file: video })
    expect(wrapper.find('audio').exists()).toBe(false)
    audio.dispatchEvent(new Event('error'))
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('video').classes()).not.toContain('hidden')
    // Without an address, load ends what was under way.
    expect(audio.hasAttribute('src')).toBe(false)
    expect(media.load.mock.contexts).toEqual([audio])

    const shown = wrapper.get('video').element
    wrapper.unmount()
    expect(shown.hasAttribute('src')).toBe(false)
    expect(media.load.mock.contexts).toEqual([audio, shown])
  })

  it('is closed with a button', async () => {
    const wrapper = player({ file: track })
    await wrapper.get('[aria-label="Close the player"]').trigger('click')

    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('tells the page how much room it takes, as long as it is there', () => {
    const room = () => document.documentElement.style.getPropertyValue('--player')
    const wrapper = player({ file: track })
    expect(room()).toBe('0px') // jsdom lays nothing out

    wrapper.unmount()
    expect(room()).toBe('')
  })
})
