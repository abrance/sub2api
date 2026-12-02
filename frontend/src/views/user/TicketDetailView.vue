<template>
  <AppLayout>
    <div class="mx-auto max-w-3xl space-y-4">
      <RouterLink to="/tickets" class="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-700 dark:text-dark-400 dark:hover:text-dark-200">
        <Icon name="chevronLeft" size="sm" />
        {{ t('tickets.backToList') }}
      </RouterLink>

      <div v-if="loading" class="flex justify-center py-12">
        <LoadingSpinner />
      </div>

      <template v-else-if="detail">
        <div class="card p-4">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
              <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ detail.ticket.subject }}</h1>
              <p class="mt-1 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
                <span>#{{ detail.ticket.id }}</span>
                <span :class="statusBadgeClass(detail.ticket.status)">{{ t(`tickets.statuses.${detail.ticket.status}`) }}</span>
                <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">
                  {{ t(`tickets.categories.${detail.ticket.category}`) }}
                </span>
                <span>{{ formatDateTime(detail.ticket.created_at) }}</span>
              </p>
            </div>
            <button
              v-if="detail.ticket.status !== 'closed'"
              type="button"
              class="btn btn-secondary"
              :disabled="closing"
              @click="closeTicket"
            >
              {{ t('tickets.close') }}
            </button>
          </div>
        </div>

        <!-- Messages -->
        <div class="space-y-3">
          <div v-if="detail.messages.length === 0" class="card p-6 text-center text-sm text-gray-500 dark:text-dark-400">
            {{ t('tickets.noMessages') }}
          </div>
          <div
            v-for="msg in detail.messages"
            :key="msg.id"
            class="card p-4"
            :class="msg.author_type === 'user' ? '' : 'bg-gray-50 dark:bg-dark-700/40'"
          >
            <div class="mb-2 flex items-center justify-between text-xs text-gray-500 dark:text-dark-400">
              <span class="font-medium text-gray-700 dark:text-dark-200">
                {{ msg.author_type === 'user' ? t('tickets.selfLabel') : t('tickets.supportLabel') }}
              </span>
              <span>{{ formatDateTime(msg.created_at) }}</span>
            </div>
            <p class="whitespace-pre-wrap text-sm text-gray-800 dark:text-dark-100">{{ msg.body }}</p>
          </div>
        </div>

        <!-- Reply box -->
        <div class="card p-4">
          <div v-if="detail.ticket.status === 'closed'" class="text-sm text-gray-500 dark:text-dark-400">
            {{ t('tickets.closedNotice') }}
          </div>
          <template v-else>
            <p v-if="detail.ticket.status === 'resolved'" class="mb-2 text-xs text-amber-600 dark:text-amber-400">
              {{ t('tickets.resolvedNotice') }}
            </p>
            <textarea v-model="reply" rows="4" class="input" :placeholder="t('tickets.replyPlaceholder')" maxlength="10000"></textarea>
            <div class="mt-3 flex justify-end">
              <button type="button" class="btn btn-primary" :disabled="sending || !reply.trim()" @click="send">
                {{ sending ? t('tickets.sending') : t('tickets.send') }}
              </button>
            </div>
          </template>
        </div>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import ticketsAPI from '@/api/tickets'
import { formatDateTime } from '@/utils/format'
import type { TicketDetail, TicketStatus } from '@/types'

import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()
const route = useRoute()

const loading = ref(true)
const sending = ref(false)
const closing = ref(false)
const detail = ref<TicketDetail | null>(null)
const reply = ref('')

const ticketId = Number(route.params.id)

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
    detail.value = await ticketsAPI.getById(ticketId)
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    loading.value = false
  }
}

async function send(): Promise<void> {
  if (!reply.value.trim()) return
  sending.value = true
  try {
    await ticketsAPI.appendMessage(ticketId, reply.value.trim())
    reply.value = ''
    await load()
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    sending.value = false
  }
}

async function closeTicket(): Promise<void> {
  if (!window.confirm(t('tickets.closeConfirm'))) return
  closing.value = true
  try {
    await ticketsAPI.close(ticketId)
    appStore.showSuccess(t('tickets.closeSuccess'))
    await load()
  } catch {
    appStore.showError(t('common.error'))
  } finally {
    closing.value = false
  }
}

onMounted(load)
</script>