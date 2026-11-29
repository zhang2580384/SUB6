import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import MonitorSubscriptionBell from '../MonitorSubscriptionBell.vue'
import { monitorSubscriptionsApi } from '@/api/monitorSubscriptions'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: ref('zh-CN') }) }))
vi.mock('@/api/monitorSubscriptions', () => ({ monitorSubscriptionsApi: { save: vi.fn(), remove: vi.fn() } }))
const dialog = { props: ['show'], template: '<div v-if="show" role="dialog"><slot/><slot name="footer"/></div>' }
const mountBell = (props = {}) => mount(MonitorSubscriptionBell, { props: { groupId: 7, groupName: 'Example', ...props }, global: { stubs: { BaseDialog: dialog } } })
afterEach(() => vi.clearAllMocks())

it('starts gray, opens with only options 2 and 3 selected, and saves account preferences', async () => {
  const wrapper = mountBell()
  expect(wrapper.get('[data-testid="subscription-bell"]').attributes('aria-pressed')).toBe('false')
  expect(wrapper.get('[data-testid="subscription-bell"]').classes()).toContain('dark:text-gray-500')
  await wrapper.get('button').trigger('click')
  expect((wrapper.get('[data-testid="subscription-warning"]').element as HTMLInputElement).checked).toBe(false)
  expect((wrapper.get('[data-testid="subscription-critical"]').element as HTMLInputElement).checked).toBe(true)
  expect((wrapper.get('[data-testid="subscription-price"]').element as HTMLInputElement).checked).toBe(true)
  const saved = { group_id: 7, warning: false, critical: true, price: true, locale: 'zh' as const, subscribed_at: '2026-11-29T00:00:00Z' }
  vi.mocked(monitorSubscriptionsApi.save).mockResolvedValue(saved)
  await wrapper.get('[data-testid="subscription-save"]').trigger('click'); await flushPromises()
  expect(monitorSubscriptionsApi.save).toHaveBeenCalledWith(7, { warning: false, critical: true, price: true, locale: 'zh' })
  expect(wrapper.emitted('saved')?.[0]).toEqual([7, saved])
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  wrapper.unmount()
})

it('restores existing choices and unsubscribes', async () => {
  const wrapper = mountBell({ subscription: { group_id: 7, warning: true, critical: false, price: false, locale: 'zh', subscribed_at: '' } })
  expect(wrapper.get('[data-testid="subscription-bell"]').attributes('aria-pressed')).toBe('true')
  expect(wrapper.get('[data-testid="subscription-bell"]').classes()).toContain('dark:text-primary-300')
  await wrapper.get('button').trigger('click')
  expect((wrapper.get('[data-testid="subscription-warning"]').element as HTMLInputElement).checked).toBe(true)
  expect((wrapper.get('[data-testid="subscription-critical"]').element as HTMLInputElement).checked).toBe(false)
  await wrapper.get('[data-testid="subscription-remove"]').trigger('click'); await flushPromises()
  expect(monitorSubscriptionsApi.remove).toHaveBeenCalledWith(7)
  expect(wrapper.emitted('saved')?.[0]).toEqual([7, null])
  wrapper.unmount()
})

it('keeps dialog and persisted state unchanged on save failure', async () => {
  const wrapper = mountBell(); await wrapper.get('button').trigger('click')
  vi.mocked(monitorSubscriptionsApi.save).mockRejectedValue(new Error('offline'))
  await wrapper.get('[data-testid="subscription-save"]').trigger('click'); await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain('saveError')
  expect(wrapper.emitted('saved')).toBeUndefined()
  expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
  wrapper.unmount()
})

it('blocks saving an unknown subscription state or empty selections', async () => {
  const wrapper = mountBell({ loadError: true }); await wrapper.get('button').trigger('click')
  expect(wrapper.get('[data-testid="subscription-save"]').attributes('disabled')).toBeDefined()
  await wrapper.setProps({ loadError: false })
  await wrapper.get('[data-testid="subscription-critical"]').setValue(false)
  await wrapper.get('[data-testid="subscription-price"]').setValue(false)
  expect(wrapper.get('[data-testid="subscription-save"]').attributes('disabled')).toBeDefined()
  wrapper.unmount()
})
