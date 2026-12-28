import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import HISCalibrationPanel from './HISCalibrationPanel.vue'

const mockApi = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../lib/api', () => ({ default: mockApi }))

function calibration(samples: number) {
  return {
    samples,
    suspected: 8,
    threshold: 0.8,
    avg_duration_ms: 120,
    avg_pointer_events: 2,
    no_motion_pct: 75,
    score_histogram: Array.from({ length: 10 }, (_, i) => ({
      lo: i / 10,
      hi: (i + 1) / 10,
      count: i === 9 ? 8 : i,
    })),
  }
}

describe('HISCalibrationPanel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockApi.get.mockReset()
  })

  it('renders the histogram and suspected rate when samples exist', async () => {
    mockApi.get.mockResolvedValue({ data: calibration(40) })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 1 } })
    await flushPromises()

    expect(mockApi.get).toHaveBeenCalledWith(expect.stringContaining('/his/calibration'))
    expect(mockApi.get).toHaveBeenCalledWith(expect.stringContaining('key_id=1'))
    // 8/40 suspected = 20%
    expect(wrapper.text()).toContain('20')
    expect(wrapper.text()).toContain('threshold 0.80')
    // 10 histogram bars.
    expect(wrapper.findAll('.h-32 > div')).toHaveLength(10)
  })

  it('points at the collector when no sample and no observation arrived', async () => {
    mockApi.get.mockResolvedValue({ data: calibration(0) })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 2, observations: 0 } })
    await flushPromises()

    // The panel only renders when sampling is on, so it must never suggest
    // enabling it: that was the whole defect.
    expect(wrapper.text()).not.toContain('Enable')
    expect(wrapper.text()).toContain('HIS sampling is on for this key')
    expect(wrapper.text()).toContain('globalThis.gatechaHIS.signals()')
  })

  it('says the histogram is merely young when signals are arriving', async () => {
    mockApi.get.mockResolvedValue({ data: calibration(0) })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 2, observations: 120 } })
    await flushPromises()

    expect(wrapper.text()).toContain('120')
    expect(wrapper.text()).toContain('fills from now on')
    // Signals are getting through, so the integration hints would be misleading.
    expect(wrapper.text()).not.toContain('not getting through')
  })

  it('positions the threshold marker at the threshold, not at the middle', async () => {
    mockApi.get.mockResolvedValue({ data: { ...calibration(40), threshold: 0.8 } })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 1 } })
    await flushPromises()

    const marker = wrapper.findAll('span').find((s) => s.text().includes('threshold 0.80'))
    expect(marker).toBeDefined()
    // The defect was a justify-between row that centred this whatever the
    // threshold said, leaving it three buckets away from the red/teal split.
    expect(marker!.attributes('style')).toContain('left: 80%')
  })

  it('moves the marker with the threshold', async () => {
    mockApi.get.mockResolvedValue({ data: { ...calibration(40), threshold: 0.65 } })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 1 } })
    await flushPromises()

    const marker = wrapper.findAll('span').find((s) => s.text().includes('threshold 0.65'))
    expect(marker!.attributes('style')).toContain('left: 65%')
  })

  it('surfaces the average window and pointer count', async () => {
    mockApi.get.mockResolvedValue({
      data: { ...calibration(40), avg_duration_ms: 23140, avg_pointer_events: 0.4 },
    })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 1 } })
    await flushPromises()

    // Long windows read as seconds, and a sub-1 pointer average must not be
    // rounded away to 0: that value is the whole point of showing it.
    expect(wrapper.text()).toContain('23.1s')
    expect(wrapper.text()).toContain('0.4')
  })

  it('keeps sub-second windows in milliseconds', async () => {
    mockApi.get.mockResolvedValue({ data: { ...calibration(40), avg_duration_ms: 320 } })
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 1 } })
    await flushPromises()

    expect(wrapper.text()).toContain('320ms')
  })

  it('reports a failed request as a failed request, not as an empty histogram', async () => {
    mockApi.get.mockRejectedValue(new Error('401'))
    const wrapper = mount(HISCalibrationPanel, { props: { keyId: 2 } })
    await flushPromises()

    expect(wrapper.text()).toContain('Could not load')
    expect(wrapper.text()).not.toContain('HIS sampling is on for this key')
  })

  describe('samples export', () => {
    // jsdom implements neither object URLs nor navigation on a clicked link.
    const createObjectURL = vi.fn(() => 'blob:samples')
    const revokeObjectURL = vi.fn()
    let clicked: HTMLAnchorElement[]

    beforeEach(() => {
      clicked = []
      createObjectURL.mockClear()
      revokeObjectURL.mockClear()
      vi.stubGlobal('URL', Object.assign(URL, { createObjectURL, revokeObjectURL }))
      vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
        clicked.push(this)
      })
    })

    function respond(samplesResponse: unknown) {
      mockApi.get.mockImplementation((url: string) =>
        url.includes('/his/samples')
          ? samplesResponse instanceof Error
            ? Promise.reject(samplesResponse)
            : Promise.resolve(samplesResponse)
          : Promise.resolve({ data: calibration(40) }),
      )
    }

    it('downloads the CSV of this key under a name that says what it holds', async () => {
      respond({ data: new Blob(['created_at\n']), headers: { 'x-gatecha-truncated': 'false' } })
      const wrapper = mount(HISCalibrationPanel, { props: { keyId: 7 } })
      await flushPromises()

      await wrapper.get('button').trigger('click')
      await flushPromises()

      expect(mockApi.get).toHaveBeenCalledWith('/his/samples?days=30&format=csv&key_id=7', { responseType: 'blob' })
      expect(clicked).toHaveLength(1)
      expect(clicked[0].download).toBe('gatecha-his-samples-key-7-30d.csv')
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:samples')
      // The file is not anonymous: the caption has to say what is still in it.
      expect(wrapper.text()).toContain('time the submission was received')
    })

    it('says so when the export was cut to the most recent rows', async () => {
      respond({ data: new Blob(['created_at\n']), headers: { 'x-gatecha-truncated': 'true' } })
      const wrapper = mount(HISCalibrationPanel, { props: { keyId: 7 } })
      await flushPromises()

      await wrapper.get('button').trigger('click')
      await flushPromises()

      expect(wrapper.text()).toContain('Only the 10,000 most recent samples')
    })

    it('reports a failed export and downloads nothing', async () => {
      respond(new Error('500'))
      const wrapper = mount(HISCalibrationPanel, { props: { keyId: 7 } })
      await flushPromises()

      await wrapper.get('button').trigger('click')
      await flushPromises()

      expect(clicked).toHaveLength(0)
      expect(wrapper.text()).toContain('The export failed')
    })

    it('offers no export when there is nothing to export', async () => {
      mockApi.get.mockResolvedValue({ data: calibration(0) })
      const wrapper = mount(HISCalibrationPanel, { props: { keyId: 7, observations: 0 } })
      await flushPromises()

      expect(wrapper.find('button').exists()).toBe(false)
    })
  })
})
