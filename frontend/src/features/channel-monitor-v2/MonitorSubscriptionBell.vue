<template>
  <button
    type="button"
    class="grid h-8 w-8 shrink-0 place-items-center rounded-lg transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 disabled:cursor-wait disabled:opacity-50"
    :class="subscription || show ? 'bg-primary-50 text-primary-600 hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-300 dark:hover:bg-primary-900/50' : 'text-gray-400 hover:bg-gray-100 hover:text-gray-600 dark:text-gray-500 dark:hover:bg-dark-700 dark:hover:text-gray-300'"
    :disabled="loading"
    :aria-label="t(subscription ? 'channelMonitorV2.subscription.manage' : 'channelMonitorV2.subscription.subscribe', { group: groupName })"
    :aria-pressed="!!subscription"
    :title="t(subscription ? 'channelMonitorV2.subscription.active' : 'channelMonitorV2.subscription.title')"
    data-testid="subscription-bell"
    @click="open"
  >
    <svg viewBox="0 0 24 24" class="h-[18px] w-[18px]" :fill="subscription ? 'currentColor' : 'none'" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
      <path stroke-linecap="round" stroke-linejoin="round" d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4" />
    </svg>
  </button>
  <BaseDialog :show="show" :title="t('channelMonitorV2.subscription.title')" width="normal" :close-on-click-outside="!busy" @close="close">
    <p class="font-medium text-gray-900 dark:text-gray-100">{{ groupName }}</p>
    <p class="mt-2 text-sm leading-6 text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.subscription.description') }}</p>
    <div v-if="loadError" class="mt-4 text-sm text-red-600 dark:text-red-400" role="alert">
      {{ t('channelMonitorV2.subscription.loadError') }}
      <button type="button" class="ml-2 underline" @click="$emit('retry')">{{ t('channelMonitorV2.subscription.retry') }}</button>
    </div>
    <fieldset :disabled="busy || loadError || loading" class="mt-5 space-y-3">
      <legend class="sr-only">{{ t('channelMonitorV2.subscription.title') }}</legend>
      <label v-for="option in options" :key="option.key" class="flex cursor-pointer items-start gap-3 rounded-xl border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-900/40">
        <input v-model="draft[option.key]" type="checkbox" class="mt-1 h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-800" :data-testid="`subscription-${option.key}`">
        <span class="text-sm leading-6 text-gray-700 dark:text-gray-200">
          <span class="flex items-center gap-2 font-medium"><i class="h-2 w-2 rounded-full" :class="option.color" aria-hidden="true" />{{ t(`channelMonitorV2.subscription.${option.key}`) }}</span>
          <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(`channelMonitorV2.subscription.${option.key}Hint`) }}</span>
        </span>
      </label>
    </fieldset>
    <p class="mt-4 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.subscription.period') }}</p>
    <p v-if="error" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    <template #footer>
      <div class="flex w-full flex-wrap justify-end gap-2">
        <button v-if="subscription" type="button" class="btn btn-ghost mr-auto text-red-600 dark:text-red-400" :disabled="busy || loadError" data-testid="subscription-remove" @click="remove">{{ t('channelMonitorV2.subscription.unsubscribe') }}</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="busy || loading || loadError || !selected" data-testid="subscription-save" @click="save">{{ t(busy ? 'common.saving' : 'common.save') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { monitorSubscriptionsApi, type MonitorSubscription, type MonitorSubscriptionOptions } from '@/api/monitorSubscriptions'

const props = defineProps<{ groupId: number; groupName: string; subscription?: MonitorSubscription; loading?: boolean; loadError?: boolean }>()
const emit = defineEmits<{ saved: [groupId: number, value: MonitorSubscription | null]; retry: [] }>()
const { t, locale } = useI18n()
const show = ref(false)
const busy = ref(false)
const error = ref('')
const draft = reactive<MonitorSubscriptionOptions>({ warning: false, critical: true, price: true, locale: 'zh' })
const selected = computed(() => draft.warning || draft.critical || draft.price)
const options = [
  { key: 'warning', color: 'bg-amber-400' },
  { key: 'critical', color: 'bg-red-400' },
  { key: 'price', color: 'bg-primary-400' },
] as const
function reset() {
  Object.assign(draft, props.subscription || { warning: false, critical: true, price: true })
  draft.locale = locale.value.startsWith('zh') ? 'zh' : 'en'
}
watch(() => props.subscription, () => { if (show.value && !busy.value) reset() })
function open() { reset(); error.value = ''; show.value = true }
function close() { if (!busy.value) show.value = false }
async function save() {
  if (busy.value || !selected.value || props.loadError) return
  busy.value = true; error.value = ''
  try {
    const saved = await monitorSubscriptionsApi.save(props.groupId, { ...draft })
    emit('saved', props.groupId, saved)
    show.value = false
  } catch { error.value = t('channelMonitorV2.subscription.saveError') }
  finally { busy.value = false }
}
async function remove() {
  if (busy.value) return
  busy.value = true; error.value = ''
  try {
    await monitorSubscriptionsApi.remove(props.groupId)
    emit('saved', props.groupId, null)
    show.value = false
  } catch { error.value = t('channelMonitorV2.subscription.saveError') }
  finally { busy.value = false }
}
</script>
