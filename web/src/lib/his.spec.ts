import { describe, it, expect } from 'vitest'
import { startHISCollector } from './his'

describe('startHISCollector', () => {
  it('reports no interaction before any events', () => {
    const target = new EventTarget()
    const c = startHISCollector(target)
    const s = c.signals()
    expect(s.pointer_events).toBe(0)
    expect(s.time_to_first_ms).toBe(-1)
    expect(s.pointer_distance).toBe(0)
    expect(s.duration_ms).toBeGreaterThanOrEqual(0)
    c.stop()
  })

  it('aggregates pointer movement into distance and counts', () => {
    const target = new EventTarget()
    const c = startHISCollector(target)

    target.dispatchEvent(Object.assign(new Event('pointermove'), { clientX: 0, clientY: 0 }))
    target.dispatchEvent(Object.assign(new Event('pointermove'), { clientX: 3, clientY: 4 })) // +5px
    target.dispatchEvent(Object.assign(new Event('pointermove'), { clientX: 3, clientY: 4 })) // +0px

    const s = c.signals()
    expect(s.pointer_events).toBe(3)
    expect(s.pointer_distance).toBe(5)
    expect(s.time_to_first_ms).toBeGreaterThanOrEqual(0)
    c.stop()
  })

  it('counts scrolls, touches and keydowns', () => {
    const target = new EventTarget()
    const c = startHISCollector(target)

    target.dispatchEvent(new Event('scroll'))
    target.dispatchEvent(new Event('touchstart'))
    target.dispatchEvent(new Event('keydown'))
    target.dispatchEvent(new Event('keydown'))

    const s = c.signals()
    expect(s.scrolls).toBe(1)
    expect(s.touches).toBe(1)
    expect(s.keydowns).toBe(2)
    expect(s.text_fields).toBe(0)
    c.stop()
  })

  it('counts typable fields on the document', () => {
    document.body.innerHTML =
      '<form><input name="email" type="email" /><textarea name="message"></textarea><input type="hidden" name="altcha" /><input type="checkbox" name="copy" /></form>'
    const c = startHISCollector(document)
    expect(c.signals().text_fields).toBe(2)
    c.stop()
    document.body.innerHTML = ''
  })

  it('ignores typable fields outside the widget form', () => {
    document.body.innerHTML =
      '<input type="search" name="q" /><form><input name="email" type="email" /><textarea name="message"></textarea><altcha-widget></altcha-widget></form>'
    const c = startHISCollector(document)
    expect(c.signals().text_fields).toBe(2)
    c.stop()
    document.body.innerHTML = ''
  })

  it('reports no text fields for a bare widget next to a header search input', () => {
    for (const widget of ['<altcha-widget></altcha-widget>', '<input type="hidden" name="altcha" />']) {
      document.body.innerHTML =
        '<header><input type="search" name="q" /></header>' + widget
      const c = startHISCollector(document)
      expect(c.signals().text_fields).toBe(0)
      c.stop()
    }
    document.body.innerHTML = ''
  })

  it('counts an input with an empty type attribute', () => {
    document.body.innerHTML =
      '<form><input name="name" type="" /><input type="hidden" name="altcha" /></form>'
    const c = startHISCollector(document)
    expect(c.signals().text_fields).toBe(1)
    c.stop()
    document.body.innerHTML = ''
  })

  it('ignores disabled, read-only, and fieldset-disabled fields', () => {
    document.body.innerHTML =
      '<form><input name="locked" type="text" disabled /><input name="fixed" type="text" readonly /><textarea name="note" readonly></textarea><fieldset disabled><input name="nested" type="email" /></fieldset><input name="open" type="text" /><input type="hidden" name="altcha" /></form>'
    const c = startHISCollector(document)
    expect(c.signals().text_fields).toBe(1)
    c.stop()
    document.body.innerHTML = ''
  })

  it('stops collecting after stop()', () => {
    const target = new EventTarget()
    const c = startHISCollector(target)
    c.stop()
    target.dispatchEvent(Object.assign(new Event('pointermove'), { clientX: 1, clientY: 1 }))
    expect(c.signals().pointer_events).toBe(0)
  })
})
