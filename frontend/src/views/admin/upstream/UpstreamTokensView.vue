<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <div class="w-full sm:w-56">
            <Select
              v-model="accountId"
              :options="accountOptions"
              :placeholder="t('a6pool.account')"
              @change="onAccountChange"
            />
          </div>
          <div class="flex flex-1 flex-wrap items-center justify-end gap-2">
            <button class="btn btn-secondary" :disabled="loading" @click="loadTokens(true)">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button class="btn btn-primary" @click="showAccountForm = !showAccountForm">
              <Icon name="plus" size="md" class="mr-1" />{{ t('a6pool.account') }}
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <div class="table-wrapper p-4 space-y-4">
          <!-- 账户表单 -->
          <div v-if="showAccountForm" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <input v-model="accountForm.name" class="input" :placeholder="t('a6pool.accountName')" />
              <input v-model="accountForm.base_url" class="input" :placeholder="t('a6pool.accountBaseUrlPlaceholder')" />
              <input v-model.number="accountForm.user_id" class="input" :placeholder="t('a6pool.accountUserId')" />
              <input
                v-model="accountForm.access_token"
                class="input"
                type="password"
                :placeholder="t('a6pool.accountToken')"
              />
            </div>
            <p class="mt-2 text-xs text-gray-500">{{ t('a6pool.accountTokenHint') }}</p>
            <div class="mt-3 flex gap-2">
              <button class="btn btn-primary btn-sm" @click="saveAccount">{{ t('a6pool.saveAccount') }}</button>
              <button class="btn btn-secondary btn-sm" @click="showAccountForm = false">{{ t('a6pool.cancel') }}</button>
            </div>
          </div>

          <!-- 令牌表 -->
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 text-xs uppercase text-gray-500 dark:bg-dark-800 dark:text-dark-400">
              <tr>
                <th class="px-3 py-2 text-left">{{ t('a6pool.tokenId') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.tokenName') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.tokenStatus') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.tokenQuota') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.tokenRouting') }}</th>
                <th class="px-3 py-2 text-right"></th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="tok in tokens" :key="tok.id">
                <td class="px-3 py-2 font-mono">{{ tok.id }}</td>
                <td class="px-3 py-2">{{ tok.name }}</td>
                <td class="px-3 py-2">
                  <span :class="['badge', tok.status === 1 ? 'badge-success' : 'badge-gray']">
                    {{ statusLabel(tok.status) }}
                  </span>
                </td>
                <td class="px-3 py-2 text-right font-mono">
                  {{ tok.unlimited_quota ? t('a6pool.tokenUnlimited') : tok.remain_quota }}
                </td>
                <td class="px-3 py-2">{{ tok.routing_preference || '—' }}</td>
                <td class="px-3 py-2 text-right">
                  <button class="btn btn-secondary btn-sm" @click="openPools(tok)">
                    {{ t('a6pool.viewPools') }}
                  </button>
                </td>
              </tr>
              <tr v-if="!tokens.length && !loading">
                <td colspan="6" class="px-3 py-8 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
              </tr>
            </tbody>
          </table>

          <!-- 路由池详情 -->
          <div v-if="activeToken" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <div class="mb-3 flex items-center justify-between">
              <h3 class="font-medium">
                {{ t('a6pool.pool') }} · {{ activeToken.name }} (#{{ activeToken.id }})
              </h3>
              <button class="btn btn-secondary btn-sm" @click="activeToken = null">{{ t('a6pool.cancel') }}</button>
            </div>

            <div v-for="pool in pools" :key="pool.id" class="mb-4 rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
              <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
                <span class="font-medium">{{ pool.model_name }}</span>
                <span class="text-gray-500">{{ t('a6pool.poolId') }} #{{ pool.id }}</span>
                <span class="text-gray-500">{{ t('a6pool.poolVersion') }} v{{ pool.config_version }}</span>
                <span class="text-gray-500">{{ t('a6pool.poolStrategy') }} {{ pool.sort_strategy }}</span>
                <span :class="['badge', pool.auto_pool_enabled ? 'badge-warning' : 'badge-success']">
                  {{ t('a6pool.poolAuto') }}: {{ pool.auto_pool_enabled ? 'on' : 'off' }}
                </span>
                <span :class="['badge', pool.fallback_enabled ? 'badge-warning' : 'badge-gray']">
                  {{ t('a6pool.poolFallback') }}: {{ pool.fallback_enabled ? 'on' : 'off' }}
                </span>
                <span class="text-gray-500">{{ t('a6pool.poolHealth') }} {{ pool.health_status }}</span>
              </div>

              <!-- 手动渠道（我们写入的） -->
              <div class="mt-2 text-xs font-medium text-gray-500">
                {{ t('a6pool.poolChannels') }} ({{ activeChannels(pool).length }})
              </div>
              <table class="min-w-full text-xs">
                <thead class="text-gray-500">
                  <tr>
                    <th class="py-1 text-left">{{ t('a6pool.channelId') }}</th>
                    <th class="py-1 text-left">{{ t('a6pool.channel') }}</th>
                    <th class="py-1 text-right">{{ t('a6pool.ratio') }}</th>
                    <th class="py-1 text-right">{{ t('a6pool.cacheHit') }}</th>
                    <th class="py-1 text-right">{{ t('a6pool.ttft') }}</th>
                    <th class="py-1 text-right">{{ t('a6pool.successRate') }}</th>
                    <th class="py-1 text-right">{{ t('a6pool.priority') }}</th>
                    <th class="py-1 text-left">state</th>
                    <th class="py-1 text-center">{{ t('a6pool.effective') }}</th>
                    <th class="py-1 text-center">{{ t('a6pool.pelican') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="ch in activeChannels(pool)" :key="ch.channel_id">
                    <td class="py-1 font-mono">{{ ch.channel_id }}</td>
                    <td class="py-1">{{ ch.channel_name }}</td>
                    <td class="py-1 text-right font-mono">{{ formatRatio(ch) }}</td>
                    <td class="py-1 text-right">{{ formatCache(ch) }}</td>
                    <td class="py-1 text-right">{{ formatTTFT(ch) }}</td>
                    <td class="py-1 text-right">{{ formatSuccess(ch) }}</td>
                    <td class="py-1 text-right">{{ ch.user_priority ?? '—' }}</td>
                    <td class="py-1">{{ ch.state }}</td>
                    <td class="py-1 text-center">
                      <span :class="['badge', ch.route_effective ? 'badge-success' : 'badge-gray']">
                        {{ ch.route_effective ? t('a6pool.yes') : '—' }}
                      </span>
                    </td>
                    <td class="py-1 text-center">
                      <span
                        :class="['badge cursor-pointer', pelicanBadgeClass(pool.model_name, ch.channel_id)]"
                        @mouseenter="onPelicanEnter(pool.model_name, ch.channel_id, $event)"
                        @mouseleave="onPelicanLeave"
                        @click="openPelican(pool.model_name, ch.channel_id)"
                      >
                        {{ pelicanLabel(pool.model_name, ch.channel_id) }}
                      </span>
                    </td>
                  </tr>
                  <tr v-if="!activeChannels(pool).length">
                    <td colspan="10" class="py-2 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
                  </tr>
                </tbody>
              </table>

              <!-- 平台自动渠道（自动池仍开启时存在） -->
              <template v-if="autoChannels(pool).length">
                <div class="mt-3 flex items-center gap-2 text-xs font-medium text-amber-600">
                  <span>{{ t('a6pool.poolAutoChannels') }} ({{ autoChannels(pool).length }})</span>
                  <span class="badge badge-warning">{{ t('a6pool.autoPoolStillOn') }}</span>
                </div>
                <div class="max-h-72 overflow-auto">
                  <table class="min-w-full text-xs">
                    <thead class="sticky top-0 bg-gray-50 text-gray-500 dark:bg-dark-800">
                      <tr>
                        <th class="py-1 text-left">{{ t('a6pool.channelId') }}</th>
                        <th class="py-1 text-left">{{ t('a6pool.channel') }}</th>
                        <th class="py-1 text-left">state</th>
                        <th class="py-1 text-left">{{ t('a6pool.ratioStatus') }}</th>
                        <th class="py-1 text-right">{{ t('a6pool.ratio') }}</th>
                        <th class="py-1 text-right">{{ t('a6pool.cacheHit') }}</th>
                        <th class="py-1 text-right">{{ t('a6pool.ttft') }}</th>
                        <th class="py-1 text-right">{{ t('a6pool.successRate') }}</th>
                        <th class="py-1 text-right">{{ t('a6pool.remainQuota') }}</th>
                        <th class="py-1 text-center">{{ t('a6pool.pelican') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="ch in autoChannels(pool)" :key="ch.channel_id">
                        <td class="py-1 font-mono">{{ ch.channel_id }}</td>
                        <td class="py-1">{{ ch.channel_name }}</td>
                        <td class="py-1 text-gray-500">{{ ch.state }}</td>
                        <td class="py-1 text-gray-500">{{ ch.ratio_status || '—' }}</td>
                        <td class="py-1 text-right font-mono">{{ formatRatio(ch) }}</td>
                        <td class="py-1 text-right">{{ formatCache(ch) }}</td>
                        <td class="py-1 text-right">{{ formatTTFT(ch) }}</td>
                        <td class="py-1 text-right">{{ formatSuccess(ch) }}</td>
                        <td class="py-1 text-right">{{ ch.remain_quota }}</td>
                        <td class="py-1 text-center">
                          <span
                            :class="['badge cursor-pointer', pelicanBadgeClass(pool.model_name, ch.channel_id)]"
                            @mouseenter="onPelicanEnter(pool.model_name, ch.channel_id, $event)"
                            @mouseleave="onPelicanLeave"
                            @click="openPelican(pool.model_name, ch.channel_id)"
                          >
                            {{ pelicanLabel(pool.model_name, ch.channel_id) }}
                          </span>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </template>
            </div>
            <p v-if="poolsLoading" class="text-sm text-gray-500">{{ t('a6pool.loading') }}</p>
            <p v-else-if="!pools.length" class="text-sm text-gray-500">{{ t('a6pool.noData') }}</p>
          </div>
        </div>
      </template>
    </TablePageLayout>

    <!-- 鹈鹕 SVG 悬停预览 -->
    <div
      v-if="previewKey && pelican[previewKey]?.item"
      class="pointer-events-none fixed z-50 rounded-lg border border-gray-200 bg-white p-2 shadow-xl dark:border-dark-700 dark:bg-dark-800"
      :style="{ left: previewPos.x + 'px', top: previewPos.y + 'px', maxWidth: '340px' }"
    >
      <img :src="svgDataURL(pelican[previewKey].item!)" alt="pelican" class="block max-h-56 w-auto rounded" />
      <div class="mt-1 text-[11px] text-gray-500">
        {{ new Date(pelican[previewKey].item!.created_at * 1000).toLocaleString() }} · {{ t('a6pool.pelicanClickZoom') }}
      </div>
    </div>

    <!-- 鹈鹕 SVG 放大弹窗 -->
    <div
      v-if="modalKey && pelican[modalKey]?.item"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-6"
      @click.self="modalKey = null"
    >
      <div class="max-h-[90vh] max-w-[90vw] overflow-auto rounded-lg bg-white p-3 dark:bg-dark-800">
        <div class="mb-2 flex items-center justify-between gap-4 text-sm">
          <span class="text-gray-600 dark:text-gray-300">
            {{ t('a6pool.pelicanTitle') }} ·
            {{ new Date(pelican[modalKey].item!.created_at * 1000).toLocaleString() }} ·
            {{ t('a6pool.pelicanVersion') }} v{{ pelican[modalKey].item!.prompt_version }}
          </span>
          <button class="btn btn-secondary btn-sm" @click="modalKey = null">{{ t('a6pool.cancel') }}</button>
        </div>
        <img :src="svgDataURL(pelican[modalKey].item!)" alt="pelican" class="block max-h-[75vh] w-auto" />
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { getAccounts, getPelicanLatest, getTokenPools, getTokens, upsertAccount } from '@/api/a6pool'
import type { A6Account, A6PelicanImage, A6Pool, A6Token } from '@/api/a6pool'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()

const accounts = ref<A6Account[]>([])
const accountId = ref<number | null>(null)
const tokens = ref<A6Token[]>([])
const loading = ref(false)
const showAccountForm = ref(false)
const activeToken = ref<A6Token | null>(null)
const pools = ref<A6Pool[]>([])
const poolsLoading = ref(false)

type PelicanState = { loading: boolean; item: A6PelicanImage | null; error?: string }
const pelican = reactive<Record<string, PelicanState>>({})
const previewKey = ref<string | null>(null)
const previewPos = reactive({ x: 0, y: 0 })
const modalKey = ref<string | null>(null)

function pelicanKey(model: string, channelId: number): string {
  return `${model}|${channelId}`
}

function svgDataURL(item: A6PelicanImage): string {
  return `data:image/svg+xml;base64,${item.svg_base64}`
}

function pelicanLabel(model: string, channelId: number): string {
  const st = pelican[pelicanKey(model, channelId)]
  if (!st) return t('a6pool.pelicanCheck')
  if (st.loading) return '…'
  if (st.error) return '!'
  return st.item ? t('a6pool.pelicanHas') : t('a6pool.pelicanNone')
}

function pelicanBadgeClass(model: string, channelId: number): string {
  const st = pelican[pelicanKey(model, channelId)]
  if (!st) return 'badge-gray'
  if (st.loading) return 'badge-gray'
  if (st.error) return 'badge-danger'
  return st.item ? 'badge-success' : 'badge-gray'
}

async function ensurePelican(model: string, channelId: number) {
  const key = pelicanKey(model, channelId)
  const st = pelican[key]
  if (st && (st.loading || st.item || st.error)) return
  pelican[key] = { loading: true, item: null }
  try {
    const { data } = await getPelicanLatest(accountId.value as number, channelId, model)
    pelican[key] = { loading: false, item: (data?.item as A6PelicanImage) ?? null }
  } catch (e) {
    pelican[key] = { loading: false, item: null, error: (e as Error).message }
  }
}

function onPelicanEnter(model: string, channelId: number, ev: MouseEvent) {
  const key = pelicanKey(model, channelId)
  const el = ev.currentTarget as HTMLElement
  const r = el.getBoundingClientRect()
  previewPos.x = Math.min(r.left, window.innerWidth - 360)
  previewPos.y = Math.min(r.bottom + 8, Math.max(8, window.innerHeight - 320))
  previewKey.value = key
  void ensurePelican(model, channelId)
}

function onPelicanLeave() {
  previewKey.value = null
}

function openPelican(model: string, channelId: number) {
  const key = pelicanKey(model, channelId)
  void ensurePelican(model, channelId)
  modalKey.value = key
}

const accountForm = reactive({ name: '', base_url: '', user_id: 0, access_token: '' })

const accountOptions = computed(() =>
  accounts.value.map((a) => ({ label: `${a.Name} (#${a.ID})`, value: a.ID }))
)

function statusLabel(status: number) {
  switch (status) {
    case 1:
      return t('a6pool.tokenStatusEnabled')
    case 2:
      return t('a6pool.tokenStatusDisabled')
    case 3:
      return t('a6pool.tokenStatusExpired')
    case 4:
      return t('a6pool.tokenStatusExhausted')
    default:
      return String(status)
  }
}

function activeChannels(pool: A6Pool) {
  return (pool.channels ?? []).filter((c) => !c.removed_at)
}

function autoChannels(pool: A6Pool) {
  return pool.auto_channels ?? []
}

type PoolMetricSource = {
  ratio?: number
  success_rate_bp?: number
  ttft_ms?: number
  cache_hit_rate_bps?: number
  cache_hit_state?: string
  sample_count?: number
}

function formatRatio(ch: PoolMetricSource): string {
  return ch.ratio && ch.ratio > 0 ? ch.ratio.toFixed(4) : '—'
}

function formatCache(ch: PoolMetricSource): string {
  if (ch.cache_hit_state === 'no_calls' || ch.cache_hit_state === 'no_data') return '—'
  if (!ch.cache_hit_state && ch.cache_hit_rate_bps == null) return '—'
  return `${((ch.cache_hit_rate_bps || 0) / 100).toFixed(1)}%`
}

function formatTTFT(ch: PoolMetricSource): string {
  return ch.ttft_ms && ch.ttft_ms > 0 ? `${ch.ttft_ms}ms` : '—'
}

function formatSuccess(ch: PoolMetricSource): string {
  if (!ch.sample_count) return '—'
  return `${((ch.success_rate_bp || 0) / 100).toFixed(2)}%`
}

async function loadAccounts() {
  const { data } = await getAccounts()
  accounts.value = data ?? []
  if (!accountId.value && accounts.value.length) accountId.value = accounts.value[0].ID
}

async function loadTokens(refresh = false) {
  if (!accountId.value) return
  loading.value = true
  try {
    const { data } = await getTokens(accountId.value, refresh)
    tokens.value = data ?? []
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    loading.value = false
  }
}

function onAccountChange() {
  activeToken.value = null
  pools.value = []
  void loadTokens()
}

async function openPools(tok: A6Token) {
  if (!accountId.value) return
  activeToken.value = tok
  pools.value = []
  poolsLoading.value = true
  try {
    const { data } = await getTokenPools(tok.id, accountId.value)
    pools.value = data?.items ?? []
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    poolsLoading.value = false
  }
}

async function saveAccount() {
  try {
    await upsertAccount({
      name: accountForm.name,
      base_url: accountForm.base_url || undefined,
      user_id: accountForm.user_id,
      access_token: accountForm.access_token,
    })
    appStore.showSuccess(t('a6pool.saveAccount'))
    showAccountForm.value = false
    accountForm.access_token = ''
    await loadAccounts()
  } catch (e) {
    appStore.showError((e as Error).message)
  }
}

onMounted(async () => {
  await loadAccounts()
  await loadTokens()
})
</script>
