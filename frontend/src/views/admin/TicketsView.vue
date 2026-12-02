<template>
  <AppLayout>
    <TablePageLayout>
      <template #actions>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('tickets.adminPanel.title') }}</h1>
            <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('tickets.adminPanel.subtitle') }}</p>
          </div>
          <div class="flex flex-wrap gap-2 text-xs">
            <span
              v-for="stat in statBadges"
              :key="stat.label"
              class="rounded-md border border-gray-200 px-2 py-1 dark:border-dark-700"
            >
              {{ stat.label }} <span class="font-semibold">{{ stat.value }}</span>
            </span>
          </div>
        </div>
      </template>

      <template #filters>
        <div class="flex flex-wrap items-center gap-2">
          <div class="w-48">
            <Select v-model="filters.status" :options="statusOptions" @update:model-value="reload" />
          </div>
          <div class="w-48">
            <Select v-model="filters.category" :options="categoryOptions" @update:model-value="reload" />
          </div>
          <input
            v-model="filters.keyword"
            type="search"
            class="input w-64"
            :placeholder="t('tickets.adminPanel.searchPlaceholder')"
            @keyup.enter="reload"
          />
          <input
            v-model="filters.userId"
            type="number"
            class="input w-32"
            :placeholder="t('tickets.adminPanel.userId')"
            @keyup.enter="reload"
          />
          <button type="button" class="btn btn-primary" @click="reload">{{ t('common.search') }}</button>
        </div>
      </template>

      <template #table>
        <DataTable :columns="columns" :data="items" :loading="loading" row-key="id">
          <template #cell-subject="{ row }">
            <button type="button" class="text-left font-medium text-primary-600 hover:underline dark:text-primary-400" @click="openDetail(row.id)">
              {{ row.subject }}
            </button>
            <span class="ml-2 rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-600 dark:bg-dark-700 dark:text-dark-300">
              {{ t(`tickets.categories.${row.category}`) }}
            </span>
            <span
              v-if="row.admin_unread_count > 0"
              class="ml-1 rounded-full bg-red-500 px-2 py-0.5 text-[11px] font-medium text-white"
            >
              {{ row.admin_unread_count }}
            </span>
          </template>
          <template #cell-user="{ row }">
            <div class="text-sm">
              <div class="text-gray-900 dark:text-white">{{ row.username || `#${row.user_id}` }}</div>
              <div class="text-xs text-gray-500 dark:text-dark-400">{{ row.email }}</div>
            </div>
          </template>
          <template #cell-status="{ row }">
            <span :class="statusBadgeClass(row.status)">{{ t(`tickets.statuses.${row.status}`) }}</span>
          </template>
          <template #cell-api_key_name="{ row }">
            <span class="text-xs text-gray-500 dark:text-dark-400">{{ row.api_key_name || '-' }}</span>
          </template>
          <template #cell-last_message_at="{ row }">
            <span class="text-xs text-gray-600 dark:text-dark-300">{{ formatDateTime(row.last_message_at) }}</span>
          </template>
          <template #cell-actions="{ row }">
            <button type="button" class="btn btn-secondary btn-sm" @click="openDetail(row.id)">
              {{ t('tickets.adminPanel.openDetail') }}
            </button>
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          :total="total"
          :page="page"
          :page-size="pageSize"
          @update:page="handlePageChange"
          @update:page-size="handlePageSizeChange"
        />
      </template>
    </TablePageLayout>

    <!-- Detail drawer -->
    <BaseDialog :show="!!detail" :title="detail?.ticket.subject || ''" width="wide" @close="detail = null">
      <div v-if="detail" class="space-y-4">
        <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
          <span>#{{ detail.ticket.id }}</span>
          <span :class="statusBadgeClass(detail.ticket.status)">{{ t(`tickets.statuses.${detail.ticket.status}`) }}</span>
          <span>{{ detail.ticket.username }} · {{ detail.ticket.email }}</span>
          <span v-if="detail.ticket.api_key_name">{{ detail.ticket.api_key_name }}</span>
        </div>

        <div class="max-h-80 space-y-3 overflow-y-auto">
          <div
            v-for="msg in detail.messages"
            :key="msg.id"
            class="rounded-lg border p-3"
            :class="
              msg.is_internal
                ? 'border-amber-200 bg-amber-50 dark:border-amber-500/30 dark:bg-amber-500/10'
                : 'border-gray-200 dark:border-dark-700'
            "
          >
            <div class="mb-1 flex items-center justify-between text-xs text-gray-500 dark:text-dark-400">
              <span class="font-medium">
                {{ msg.author_type === 'user' ? t('tickets.adminPanel.user') : 'Admin' }}
                <span v-if="msg.is_internal" class="ml-1 text-amber-700 dark:text-amber-300">({{ t('tickets.internalNote') }})</span>
              </span>
              <span>{{ formatDateTime(msg.created_at) }}</span>
            </div>
            <p class="whitespace-pre-wrap text-sm text-gray-800 dark:text-dark-100">{{ msg.body }}</p>
          </div>
        </div>

        <div v-if="detail.ticket.status !== 'closed'" class="space-y-3 border-t border-gray-200 pt-3 dark:border-dark-700">
          <div>
            <label class="input-label">{{ t('tickets.adminPanel.reply') }}</label>
            <textarea v-model="replyBody" rows="3" class="input" :placeholder="t('tickets.adminPanel.replyPlaceholder')" maxlength="10000"></textarea>
          </div>
          <div>
            <label class="input-label">{{ t('tickets.internalNote') }}</label>
            <textarea v-model="noteBody" rows="2" class="input" :placeholder="t('tickets.adminPanel.internalPlaceholder')" maxlength="10000"></textarea>
          </div>
        </div>
        <div v-else class="text-sm text-gray-500 dark:text-dark-400">{{ t('tickets.closedNotice') }}</div>
      </div>

      <template #footer>
        <template v-if="detail && detail.ticket.status !== 'closed'">
          <button type="button" class="btn btn-secondary" :disabled="busy || !noteBody.trim()" @click="saveNote">
            {{ t('tickets.adminPanel.saveInternalNote') }}
          </button>
          <button
            v-if="detail.ticket.status === 'open'"
            type="button"
            class="btn btn-secondary"
            :disabled="busy"
            @click="changeStatus('processing')"
          >
            {{ t('tickets.adminPanel.markProcessing') }}
          </button>
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="changeStatus('resolved')">
            {{ t('tickets.adminPanel.markResolved') }}
          </button>
          <button type="button" class="btn btn-danger" :disabled="busy" @click="changeStatus('closed')">
            {{ t('tickets.adminPanel.markClosed') }}
          </button>
          <button type="button" class="btn btn-primary" :disabled="busy || !replyBody.trim()" @click="sendReply">
            {{ t('tickets.adminPanel.sendReply') }}
          </button>
        </template>
        <button v-else type="button" class="btn btn-secondary" @click="detail = null">{{ t('common.cancel') }}</button>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import adminTicketsAPI from '@/api/admin/tickets'
import { formatDateTime } from '@/utils/format'
import type { AdminTicket, AdminTicketDetail, AdminTicketStats, TicketCategory, TicketStatus } from '@/types'
import type { Column } from '@/components/common/types'

import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'

const { t } = useI18n()
const appStore = useAppStore()

const loading = ref(false)
const busy = ref(false)
const items = ref<AdminTicket[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(getPersistedPageSize())
const stats = ref<AdminTicketStats | null>(null)

const filters = reactive({
  status: '' as TicketStatus | '',
  category: '' as TicketCategory | '',
  keyword: '',
  userId: ''
})

const detail = ref<AdminTicketDetail | null>(null)
const replyBody = ref('')
const noteBody = ref('')

const statusOptions = computed(() => [
  { value: '' as const, label: t('tickets.allStatuses') },
  { value: 'open' as const, label: t('tickets.statuses.open') },
  { value: 'processing' as const, label: t('tickets.statuses.processing') },
  { value: 'resolved' as const, label: t('tickets.statuses.resolved') },
  { value: 'closed' as const, label: t('tickets.statuses.closed') }
])

const categoryOptions = computed(() => [
  { value: '' as const, label: t('tickets.allCategories') },
  ...(['recharge', 'quota', 'api_key', 'api_error', 'other'] as TicketCategory[]).map((value) => ({
    value,
    label: t(`tickets.categories.${value}`)
  }))
])

const statBadges = computed(() => {
  const s = stats.value
  if (!s) return []
  return [
    { label: t('tickets.statuses.open'), value: s.open },
    { label: t('tickets.statuses.processing'), value: s.processing },
    { label: t('tickets.statuses.resolved'), value: s.resolved },
    { label: t('tickets.statuses.closed'), value: s.closed },
    { label: t('tickets.adminPanel.statsTotal'), value: s.total }
  ]
})

const columns = computed<Column[]>(() => [
  { key: 'subject', label: t('tickets.subject') },
  { key: 'user', label: t('tickets.adminPanel.user') },
  { key: 'status', label: t('common.status') },
  { key: 'api_key_name', label: t('tickets.relatedApiKey') },
  { key: 'last_message_at', label: t('tickets.updatedAt') },
  { key: 'actions', label: t('common.actions') }
])

function statusBadgeClass(status: TicketStatus): string {
  const base = 'rounded px-1.5 py-0.5 text-[11px] font-medium '
  switch (status) {
    case 'open':
      return base + 'bg-blue-50 text-blue-700 dark:bg-blue-500/10 dark:text-blue-300'
    case 'processing':
      return base + 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300'
    case 'resolved':
      return base + 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300'
    default:
      return base + 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
  }
}

async function loadStats(): Promise<void> {
  try {
    stats.value = await adminTicketsAPI.stats()
  } catch {
    stats.value = null
  }
}

async function load(): Promise<void> {
  loading.value = true
  try {
    const userId = Number(filters.userId)
    const res = await adminTicketsAPI.list(page.value, pageSize.value, {
      status: filters.status,
      category: filters.category,
      keyword: filters.keyword.trim(),
      ...(userId > 0 ? { user_id: userId } : {})
    })
    items.value = res.items
    total.value = res.total
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    loading.value = false
  }
}

function reload(): void {
  page.value = 1
  void load()
  void loadStats()
}

function handlePageChange(next: number): void {
  page.value = next
  void load()
}

function handlePageSizeChange(next: number): void {
  pageSize.value = next
  page.value = 1
  void load()
}

async function openDetail(id: number): Promise<void> {
  replyBody.value = ''
  noteBody.value = ''
  try {
    detail.value = await adminTicketsAPI.getById(id)
    // 读取即清管理员未读，同步刷新列表徽标。
    void load()
    void loadStats()
  } catch {
    appStore.showError(t('common.error'))
  }
}

async function sendReply(): Promise<void> {
  if (!detail.value || !replyBody.value.trim()) return
  busy.value = true
  try {
    await adminTicketsAPI.appendMessage(detail.value.ticket.id, { body: replyBody.value.trim() })
    appStore.showSuccess(t('tickets.adminPanel.replySent'))
    replyBody.value = ''
    await openDetail(detail.value.ticket.id)
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    busy.value = false
  }
}

async function saveNote(): Promise<void> {
  if (!detail.value || !noteBody.value.trim()) return
  busy.value = true
  try {
    await adminTicketsAPI.appendMessage(detail.value.ticket.id, { body: noteBody.value.trim(), is_internal: true })
    appStore.showSuccess(t('tickets.adminPanel.noteSaved'))
    noteBody.value = ''
    await openDetail(detail.value.ticket.id)
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    busy.value = false
  }
}

async function changeStatus(status: TicketStatus): Promise<void> {
  if (!detail.value) return
  busy.value = true
  try {
    await adminTicketsAPI.updateStatus(detail.value.ticket.id, status)
    appStore.showSuccess(t('tickets.adminPanel.statusChanged'))
    await openDetail(detail.value.ticket.id)
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void load()
  void loadStats()
})
</script>