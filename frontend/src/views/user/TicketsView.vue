<template>
  <AppLayout>
    <div class="space-y-6">
      <!-- Header -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('tickets.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('tickets.subtitle') }}</p>
        </div>
        <button type="button" class="btn btn-primary" @click="openCreate">
          <Icon name="plus" size="sm" class="mr-1" />
          {{ t('tickets.newTicket') }}
        </button>
      </div>

      <!-- Status filter -->
      <div class="flex flex-wrap gap-2">
        <button
          v-for="option in statusOptions"
          :key="option.value"
          type="button"
          class="rounded-full border px-3 py-1 text-sm transition-colors"
          :class="
            filterStatus === option.value
              ? 'border-primary-500 bg-primary-50 text-primary-700 dark:bg-primary-500/10 dark:text-primary-300'
              : 'border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-300 dark:hover:bg-dark-700'
          "
          @click="setFilter(option.value)"
        >
          {{ option.label }}
        </button>
      </div>

      <div v-if="loading" class="flex justify-center py-12">
        <LoadingSpinner />
      </div>

      <EmptyState v-else-if="items.length === 0" :title="t('tickets.empty')" :description="t('tickets.emptyDesc')" />

      <div v-else class="card divide-y divide-gray-100 dark:divide-dark-700">
        <RouterLink
          v-for="item in items"
          :key="item.id"
          :to="`/tickets/${item.id}`"
          class="flex items-start gap-3 p-4 transition-colors hover:bg-gray-50 dark:hover:bg-dark-700/50"
        >
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <span class="truncate font-medium text-gray-900 dark:text-white">{{ item.subject }}</span>
              <span :class="statusBadgeClass(item.status)">{{ t(`tickets.statuses.${item.status}`) }}</span>
              <span class="rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-600 dark:bg-dark-700 dark:text-dark-300">
                {{ t(`tickets.categories.${item.category}`) }}
              </span>
              <span
                v-if="item.user_unread_count > 0"
                class="rounded-full bg-red-500 px-2 py-0.5 text-[11px] font-medium text-white"
              >
                {{ t('tickets.unreadBadge', { count: item.user_unread_count }) }}
              </span>
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
              #{{ item.id }} · {{ t('tickets.updatedAt') }} {{ formatDateTime(item.last_message_at) }}
            </p>
          </div>
          <Icon name="chevronRight" size="sm" class="mt-1 shrink-0 text-gray-400" />
        </RouterLink>
      </div>

      <Pagination
        v-if="total > pageSize"
        :total="total"
        :page="page"
        :page-size="pageSize"
        @update:page="handlePageChange"
        @update:page-size="handlePageSizeChange"
      />
    </div>

    <!-- Create dialog -->
    <BaseDialog :show="showCreate" :title="t('tickets.newTicket')" width="wide" @close="showCreate = false">
      <div class="space-y-4">
        <div>
          <label class="input-label">{{ t('tickets.subject') }}</label>
          <input v-model="form.subject" type="text" class="input" :placeholder="t('tickets.subjectPlaceholder')" maxlength="200" />
        </div>
        <div>
          <label class="input-label">{{ t('tickets.category') }}</label>
          <Select v-model="form.category" :options="categoryOptions" />
        </div>
        <div>
          <label class="input-label">{{ t('tickets.relatedApiKey') }}</label>
          <Select v-model="form.apiKeyId" :options="apiKeyOptions" />
        </div>
        <div>
          <label class="input-label">{{ t('tickets.content') }}</label>
          <textarea
            v-model="form.content"
            rows="8"
            class="input"
            :placeholder="t('tickets.contentPlaceholder')"
            maxlength="10000"
          ></textarea>
        </div>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="showCreate = false">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="submitting" @click="submit">
          {{ submitting ? t('tickets.submitting') : t('tickets.submit') }}
        </button>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import ticketsAPI from '@/api/tickets'
import keysAPI from '@/api/keys'
import { formatDateTime } from '@/utils/format'
import type { Ticket, TicketCategory, TicketStatus } from '@/types'

import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()
const router = useRouter()

const loading = ref(false)
const submitting = ref(false)
const items = ref<Ticket[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(getPersistedPageSize())
const filterStatus = ref<TicketStatus | ''>('')

const statusOptions = computed(() => [
  { value: '' as const, label: t('tickets.allStatuses') },
  { value: 'open' as const, label: t('tickets.statuses.open') },
  { value: 'processing' as const, label: t('tickets.statuses.processing') },
  { value: 'resolved' as const, label: t('tickets.statuses.resolved') },
  { value: 'closed' as const, label: t('tickets.statuses.closed') }
])

const categoryOptions = computed(() =>
  (['recharge', 'quota', 'api_key', 'api_error', 'other'] as TicketCategory[]).map((value) => ({
    value,
    label: t(`tickets.categories.${value}`)
  }))
)

const showCreate = ref(false)
const apiKeys = ref<{ value: number | ''; label: string }[]>([{ value: '', label: t('tickets.noApiKey') }])
const form = reactive({
  subject: '',
  category: 'other' as TicketCategory,
  content: '',
  apiKeyId: '' as number | ''
})
const apiKeyOptions = computed(() => apiKeys.value)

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

async function load(): Promise<void> {
  loading.value = true
  try {
    const res = await ticketsAPI.list(page.value, pageSize.value, { status: filterStatus.value })
    items.value = res.items
    total.value = res.total
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    loading.value = false
  }
}

function setFilter(value: TicketStatus | ''): void {
  filterStatus.value = value
  page.value = 1
  void load()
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

let apiKeysLoaded = false

async function openCreate(): Promise<void> {
  showCreate.value = true
  if (apiKeysLoaded) return
  try {
    const res = await keysAPI.list(1, 100)
    apiKeys.value = [
      { value: '', label: t('tickets.noApiKey') },
      ...res.items.map((k) => ({ value: k.id, label: k.name }))
    ]
    apiKeysLoaded = true
  } catch {
    // 密钥列表拉不到不影响建单，保持「不关联密钥」。
  }
}

async function submit(): Promise<void> {
  if (!form.subject.trim() || !form.content.trim()) {
    appStore.showError(t('tickets.requiredFields'))
    return
  }
  submitting.value = true
  try {
    const created = await ticketsAPI.create({
      subject: form.subject.trim(),
      category: form.category,
      content: form.content.trim(),
      ...(form.apiKeyId === '' ? {} : { api_key_id: form.apiKeyId })
    })
    appStore.showSuccess(t('tickets.createSuccess'))
    showCreate.value = false
    form.subject = ''
    form.content = ''
    form.category = 'other'
    form.apiKeyId = ''
    await router.push(`/tickets/${created.id}`)
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    submitting.value = false
  }
}

onMounted(load)
</script>