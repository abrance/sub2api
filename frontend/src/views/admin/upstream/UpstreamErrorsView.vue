<template>
  <AppLayout>
    <div class="space-y-4 p-4">
      <h1 class="text-xl font-semibold">{{ t('a6pool.errorsTitle') }}</h1>
      <p class="text-sm text-gray-500">{{ t('a6pool.errorsHint') }}</p>
      <div class="flex flex-wrap items-end gap-3">
        <label>{{ t('a6pool.account') }}<select v-model="accountId" :disabled="busy" class="input" @change="reset"><option v-for="a in accounts" :key="a.ID" :value="a.ID">{{ a.Name }}</option></select></label>
        <label>{{ t('a6pool.window') }}<select v-model="hours" :disabled="busy" class="input" @change="reset"><option v-for="h in [1, 6, 24]" :key="h" :value="h">{{ h }}h</option></select></label>
        <label>{{ t('a6pool.model') }}<input v-model="model" :disabled="busy" class="input" @keyup.enter="reset" /></label>
        <button class="btn btn-secondary" :disabled="busy || !accountId" @click="reset">{{ t('a6pool.refresh') }}</button>
        <button class="btn btn-primary" :disabled="busy || !accountId" @click="sync">{{ t('a6pool.syncLogs') }}</button>
      </div>
      <p v-if="status" class="text-sm" role="status">{{ t('a6pool.syncState') }}: {{ status.last_sync_status }} · {{ status.last_sync_at || '—' }} {{ status.last_sync_message }}</p>
      <div class="flex gap-3"><button class="btn btn-secondary" :aria-pressed="!blacklistTab" @click="blacklistTab = false">{{ t('a6pool.errorsTitle') }}</button><button class="btn btn-secondary" :aria-pressed="blacklistTab" @click="blacklistTab = true">{{ t('a6pool.blacklist') }}</button></div>
      <p v-if="busy" role="status">{{ t('a6pool.loading') }}</p>
      <div v-if="!blacklistTab" class="overflow-x-auto">
        <table class="min-w-full text-sm"><thead><tr><th v-for="key in ['channel', 'model', 'requests', 'qualityErrors', 'streamAborts', 'rate429', 'qualityRate', 'rateWith429', 'clientOutcome', 'linked', 'blacklist']" :key="key" class="p-2 text-left">{{ t(`a6pool.${key}`) }}</th></tr></thead>
          <tbody><tr v-for="row in items" :key="`${row.account_id}-${row.channel_id}-${row.model_name}`" class="border-t"><td class="p-2">{{ row.channel_id }} {{ row.channel_name }}</td><td class="p-2">{{ row.model_name }}</td><td class="p-2">{{ row.requests }}</td><td class="p-2">{{ row.quality_errors }}</td><td class="p-2">{{ row.stream_aborts ?? 0 }}</td><td class="p-2">{{ row.rate_limit_errors }}</td><td class="p-2">{{ row.quality_error_rate }}%</td><td class="p-2">{{ row.error_rate_with_429 }}%</td><td class="p-2">{{ row.client_successes }} / {{ row.client_failures }}</td><td class="p-2">{{ row.linked_requests }} / {{ row.requests }}</td><td class="p-2"><button class="btn btn-secondary btn-sm" :disabled="busy || row.blacklisted" @click="editStat(row)">{{ row.blacklisted ? t('a6pool.blacklisted') : t('a6pool.addBlacklist') }}</button></td></tr></tbody>
        </table>
        <p v-if="!items.length && !busy">{{ t('a6pool.noData') }}</p>
        <div class="mt-3 flex gap-3"><span>{{ total }}</span><button class="btn btn-secondary" :disabled="busy || page <= 1" :aria-label="t('a6pool.previousPage')" @click="page--; load()">‹</button><button class="btn btn-secondary" :disabled="busy || page * 50 >= total" :aria-label="t('a6pool.nextPage')" @click="page++; load()">›</button></div>
      </div>
      <div v-else class="space-y-3"><p>{{ t('a6pool.blacklistHint') }}</p><article v-for="row in blacklist" :key="row.id" class="flex flex-wrap items-center gap-3 rounded border p-3"><span>{{ row.channel_id }} · {{ row.model_name }} · {{ row.reason }} · {{ row.notes }}</span><button class="btn btn-secondary" :disabled="busy" @click="editRecord(row)">{{ t('a6pool.edit') }}</button><button class="btn btn-secondary" :disabled="busy" @click="toggle(row)">{{ row.enabled ? t('a6pool.disable') : t('a6pool.enable') }}</button></article><p v-if="!blacklist.length && !busy">{{ t('a6pool.noData') }}</p></div>
      <form v-if="editing" class="space-y-3 rounded border p-4" @submit.prevent="save">
        <h2 class="font-semibold">{{ t('a6pool.blacklist') }}: {{ editing.channel_id }} · {{ editing.model_name }}</h2>
        <p v-if="sample">{{ t('a6pool.requests') }}: {{ sample.requests }} · {{ t('a6pool.qualityRate') }}: {{ sample.quality_error_rate }}%</p>
        <label class="block">{{ t('a6pool.reason') }}<input v-model="editing.reason" class="input" maxlength="500" /></label>
        <label class="block">{{ t('a6pool.notes') }}<textarea v-model="editing.notes" class="input" maxlength="2000" /></label>
        <button class="btn btn-primary" :disabled="busy">{{ t('a6pool.save') }}</button><button type="button" class="btn btn-secondary ml-2" :disabled="busy" @click="editing = null">{{ t('a6pool.cancel') }}</button>
      </form>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAppStore } from '@/stores/app'
import { getAccounts, getChannelErrorStats, getLogSyncStatus, syncUpstreamLogs, getBlacklist, addBlacklist, updateBlacklist, type A6Account, type A6ChannelErrorStat, type A6BlacklistRecord, type A6LogSyncStatus } from '@/api/a6pool'
const { t } = useI18n()
const app = useAppStore()
const accounts = ref<A6Account[]>([])
const accountId = ref(0)
const hours = ref(24)
const model = ref('')
const page = ref(1)
const total = ref(0)
const busy = ref(false)
const blacklistTab = ref(false)
const items = ref<A6ChannelErrorStat[]>([])
const blacklist = ref<A6BlacklistRecord[]>([])
const statuses = ref<A6LogSyncStatus[]>([])
const status = computed(() => statuses.value.find(s => s.account_id === accountId.value))
const editing = ref<A6BlacklistRecord | null>(null)
const sample = ref<A6ChannelErrorStat | null>(null)
let loadVersion = 0
async function load() {
  if (!accountId.value) return
  const version = ++loadVersion
  busy.value = true
  try {
    const [stats, records, state] = await Promise.all([getChannelErrorStats({ account_id: accountId.value, window_hours: hours.value, model: model.value.trim() || undefined, page: page.value, page_size: 50 }), getBlacklist(accountId.value), getLogSyncStatus()])
    if (version !== loadVersion) return
    items.value = stats.data?.items ?? []; total.value = stats.data?.total ?? 0
    blacklist.value = records.data ?? []; statuses.value = state.data ?? []
  } catch (e) { if (version === loadVersion) { items.value = []; total.value = 0; blacklist.value = []; statuses.value = []; app.showError((e as Error).message) } }
  finally { if (version === loadVersion) busy.value = false }
}
function reset() { page.value = 1; editing.value = null; void load() }
function editStat(row: A6ChannelErrorStat) { sample.value = row; editing.value = { id: 0, account_id: row.account_id, channel_id: row.channel_id, channel_name: row.channel_name, model_name: row.model_name, reason: '', notes: '', enabled: true } }
function editRecord(row: A6BlacklistRecord) { sample.value = null; editing.value = { ...row } }
async function save() {
  if (!editing.value) return
  busy.value = true
  try {
    const row = editing.value
    if (row.id) await updateBlacklist(row.id, { reason: row.reason, notes: row.notes })
    else await addBlacklist({ account_id: row.account_id, channel_id: row.channel_id, channel_name: row.channel_name, model_name: row.model_name, reason: row.reason, notes: row.notes })
    editing.value = null; await load()
  } catch (e) { app.showError((e as Error).message) } finally { busy.value = false }
}
async function toggle(row: A6BlacklistRecord) { busy.value = true; try { await updateBlacklist(row.id, { enabled: !row.enabled }); await load() } catch (e) { app.showError((e as Error).message) } finally { busy.value = false } }
async function sync() { busy.value = true; try { await syncUpstreamLogs(accountId.value); await load() } catch (e) { app.showError((e as Error).message) } finally { busy.value = false } }
onMounted(async () => { try { const { data } = await getAccounts(); accounts.value = data ?? []; accountId.value = accounts.value[0]?.ID ?? 0; await load() } catch (e) { app.showError((e as Error).message) } })
</script>
