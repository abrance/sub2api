<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <div class="w-full sm:w-40">
            <Select v-model="action" :options="actionOptions" :placeholder="t('a6pool.logAction')" @change="load" />
          </div>
          <div class="w-full sm:w-40">
            <input v-model="ruleId" class="input" :placeholder="t('a6pool.rule')" @keyup.enter="load" />
          </div>
          <div class="flex flex-1 items-center justify-end gap-2">
            <button class="btn btn-secondary" :disabled="loading" @click="load">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <div class="table-wrapper p-4">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 text-xs uppercase text-gray-500 dark:bg-dark-800 dark:text-dark-400">
              <tr>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logTime') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.rule') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logAction') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logChannel') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.score') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logReason') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logVersion') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logRequestId') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.logError') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="log in items" :key="log.id">
                <td class="px-3 py-2 whitespace-nowrap text-xs">{{ log.created_at }}</td>
                <td class="px-3 py-2 font-mono">{{ log.rule_id || '—' }}</td>
                <td class="px-3 py-2">
                  <span :class="['badge', actionClass(log.action)]">{{ log.action }}</span>
                </td>
                <td class="px-3 py-2 font-mono">{{ log.channel_id || '—' }}</td>
                <td class="px-3 py-2 text-right">{{ log.score || '—' }}</td>
                <td class="px-3 py-2 text-xs text-gray-500">{{ log.reason || '—' }}</td>
                <td class="px-3 py-2 text-xs">v{{ log.config_version_before }} → v{{ log.config_version_after }}</td>
                <td class="px-3 py-2 font-mono text-xs break-all">{{ log.request_id || '—' }}</td>
                <td class="px-3 py-2 text-xs text-red-600">{{ log.error_code || '' }}</td>
              </tr>
              <tr v-if="!items.length && !loading">
                <td colspan="9" class="px-3 py-8 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
              </tr>
            </tbody>
          </table>
          <div class="mt-3 flex items-center justify-between text-sm text-gray-500">
            <span>{{ items.length }} / {{ total }}</span>
            <div class="flex gap-2">
              <button class="btn btn-secondary btn-sm" :disabled="page <= 1" @click="page--; load()">‹</button>
              <button class="btn btn-secondary btn-sm" :disabled="page * pageSize >= total" @click="page++; load()">›</button>
            </div>
          </div>
        </div>
      </template>
    </TablePageLayout>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { getLogs } from '@/api/a6pool'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

interface LogRow {
  id: number
  rule_id: number
  channel_id: number
  action: string
  reason: string
  score: number
  config_version_before: number
  config_version_after: number
  request_id: string
  error_code: string
  created_at: string
}

const { t } = useI18n()
const appStore = useAppStore()

const items = ref<LogRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 50
const loading = ref(false)
const action = ref<string | null>(null)
const ruleId = ref('')

const actionOptions = ['add', 'remove', 'keep', 'skip', 'defer', 'create_pool', 'rollback', 'error'].map((a) => ({
  label: a,
  value: a
}))

function actionClass(a: string) {
  if (a === 'add' || a === 'create_pool') return 'badge-success'
  if (a === 'remove') return 'badge-warning'
  if (a === 'error') return 'badge-danger'
  return 'badge-gray'
}

async function load() {
  loading.value = true
  try {
    const { data } = await getLogs({
      action: action.value ?? undefined,
      rule_id: ruleId.value ? Number(ruleId.value) : undefined,
      page: page.value,
      page_size: pageSize
    })
    items.value = data?.items ?? []
    total.value = data?.total ?? 0
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
