<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <div class="w-full sm:w-56">
            <Select v-model="accountId" :options="accountOptions" :placeholder="t('a6pool.account')" @change="load" />
          </div>
          <div class="w-full sm:w-64">
            <input v-model="model" class="input" :placeholder="t('a6pool.filterModel')" @keyup.enter="load" />
          </div>
          <div class="w-full sm:w-36">
            <Select v-model="minLabels" :options="labelOptions" :placeholder="t('a6pool.labels')" @change="load" />
          </div>
          <input v-model="ratioMax" class="input w-full sm:w-32" type="number" step="0.001" :placeholder="t('a6pool.maxRatioCny')" />
          <input v-model="successMin" class="input w-full sm:w-32" type="number" :placeholder="t('a6pool.minSuccessRate')" />
          <input v-model="ttftMax" class="input w-full sm:w-32" type="number" :placeholder="t('a6pool.maxTtft')" />
          <input v-model="cacheMin" class="input w-full sm:w-32" type="number" :placeholder="t('a6pool.minCacheHit')" />
          <input v-model="sampleMin" class="input w-full sm:w-28" type="number" :placeholder="t('a6pool.minSample')" />
          <div class="w-full sm:w-36">
            <Select v-model="availability" :options="availabilityOptions" :placeholder="t('a6pool.availability')" />
          </div>
          <div class="w-full sm:w-44">
            <Select v-model="detectMode" :options="detectOptions" :placeholder="t('a6pool.detectFilter')" />
          </div>
          <div class="w-full sm:w-40">
            <Select v-model="modelDetectMode" :options="modelDetectOptions" :placeholder="t('a6pool.modelDetect')" />
          </div>
          <div class="w-full sm:w-36">
            <Select v-model="refImageMode" :options="refImageOptions" :placeholder="t('a6pool.refImages')" />
          </div>
          <div class="w-full sm:w-36">
            <Select v-model="lastTestMode" :options="lastTestOptions" :placeholder="t('a6pool.lastTest')" />
          </div>
          <div class="flex flex-1 flex-wrap items-center justify-end gap-2">
            <button class="btn btn-secondary" :disabled="loading" @click="load">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
          </div>
        </div>
        <p class="mt-2 text-xs text-gray-500">
          {{ t('a6pool.dataFresh') }}：{{ snapshotAt || '—' }}
          <span v-if="stale" class="ml-2 text-amber-600">{{ t('a6pool.dataStale') }}</span>
        </p>
      </template>

      <template #table>
        <div class="table-wrapper p-4">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 text-xs uppercase text-gray-500 dark:bg-dark-800 dark:text-dark-400">
              <tr>
                <th class="px-3 py-2 text-left">{{ t('a6pool.channelId') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.model') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.ratio') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.successRate') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.ttft') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.cacheHit') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.throughput') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.labels') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.detect') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.lastTest') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.sampleCount') }}</th>
                <th class="px-3 py-2 text-center">{{ t('a6pool.availability') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="ch in filtered" :key="ch.listing_id">
                <td class="px-3 py-2 font-mono">{{ ch.channel_id }}</td>
                <td class="px-3 py-2">{{ ch.model_name }}</td>
                <td class="px-3 py-2 text-right font-mono">{{ ch.realtime_ratio_cny?.toFixed(4) }}</td>
                <td class="px-3 py-2 text-right">{{ ch.sample_count > 0 ? (ch.recent_success_rate / 100).toFixed(2) + '%' : '—' }}</td>
                <td class="px-3 py-2 text-right">{{ ch.p50_ttft_ms > 0 ? ch.p50_ttft_ms + 'ms' : '—' }}</td>
                <td class="px-3 py-2 text-right">{{ cacheLabel(ch) }}</td>
                <td class="px-3 py-2 text-right">{{ ch.throughput_tps?.toFixed(1) }}</td>
                <td class="px-3 py-2">
                  <span v-for="l in ch.smart_routing_labels || []" :key="l" class="badge badge-gray mr-1">{{ l }}</span>
                </td>
                <td class="px-3 py-2 whitespace-nowrap">
                  <span v-if="ch.svg_test_protocol_enabled" class="badge badge-success mr-1" :title="t('a6pool.svgProtocol') + ' v' + ch.svg_prompt_version">SVG</span>
                  <span v-if="ch.svg_custom_test_enabled" class="badge badge-info mr-1">{{ t('a6pool.svgCustom') }}</span>
                  <span v-if="ch.model_detection_supported" class="badge badge-gray mr-1">{{ t('a6pool.modelDetect') }}</span>
                  <span v-if="ch.ref_images_supported" class="badge badge-gray mr-1">{{ t('a6pool.refImages') }}</span>
                  <span v-if="!ch.svg_test_protocol_enabled && !ch.svg_custom_test_enabled && !ch.model_detection_supported" class="text-gray-400">—</span>
                </td>
                <td class="px-3 py-2 whitespace-nowrap text-xs">
                  <span v-if="ch.last_test_time > 0">{{ testAgo(ch.last_test_time) }} · {{ ch.last_test_response_ms }}ms</span>
                  <span v-else class="text-gray-400">{{ t('a6pool.neverTested') }}</span>
                </td>
                <td class="px-3 py-2 text-right">{{ ch.sample_count }}</td>
                <td class="px-3 py-2 text-center">
                  <span :class="['badge', ch.listing_availability === 1 ? 'badge-success' : 'badge-danger']">
                    {{ ch.listing_availability === 1 ? t('a6pool.available') : t('a6pool.unavailable') }}
                  </span>
                </td>
              </tr>
              <tr v-if="!filtered.length && !loading">
                <td colspan="12" class="px-3 py-8 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
              </tr>
            </tbody>
          </table>
          <div class="mt-3 flex items-center justify-between text-sm text-gray-500">
            <span>{{ rows.length }} / {{ total }}</span>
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
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { getAccounts, getChannels } from '@/api/a6pool'
import type { A6Account, A6Channel } from '@/api/a6pool'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()

const accounts = ref<A6Account[]>([])
const accountId = ref<number | null>(null)
const model = ref('')
const minLabels = ref<string | null>(null)
const rows = ref<A6Channel[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 100
const loading = ref(false)
const snapshotAt = ref('')
const stale = ref(false)
const ratioMax = ref<string>('')
const successMin = ref<string>('')
const ttftMax = ref<string>('')
const cacheMin = ref<string>('')
const sampleMin = ref<string>('')
const availability = ref<string | null>(null)
const detectMode = ref<string | null>(null)
const modelDetectMode = ref<string | null>(null)
const refImageMode = ref<string | null>(null)
const lastTestMode = ref<string | null>(null)

const availabilityOptions = [
  { label: t('a6pool.available'), value: '1' },
  { label: t('a6pool.unavailable'), value: '0' }
]

const detectOptions = [
  { label: t('a6pool.detectProtocol'), value: 'protocol' },
  { label: t('a6pool.detectCustom'), value: 'custom' },
  { label: t('a6pool.detectBoth'), value: 'both' },
  { label: t('a6pool.detectNone'), value: 'none' }
]

const modelDetectOptions = [
  { label: t('a6pool.modelDetectYes'), value: 'yes' },
  { label: t('a6pool.modelDetectNo'), value: 'no' }
]

const refImageOptions = [
  { label: t('a6pool.refYes'), value: 'yes' },
  { label: t('a6pool.refNo'), value: 'no' }
]

const lastTestOptions = [
  { label: t('a6pool.testWithin1h'), value: '1h' },
  { label: t('a6pool.testWithin24h'), value: '24h' },
  { label: t('a6pool.testWithin7d'), value: '7d' },
  { label: t('a6pool.neverTested'), value: 'never' }
]

const labelOptions = [
  { label: 'stable', value: 'stable' },
  { label: 'cheap', value: 'cheap' },
  { label: 'fast', value: 'fast' },
  { label: 'quality', value: 'quality' }
]

const accountOptions = computed(() => accounts.value.map((a) => ({ label: `${a.Name} (#${a.ID})`, value: a.ID })))

// 标签/数值筛选在本地做：上游搜索接口只接受模型、排序等少数参数
const filtered = computed(() => {
  const num = (v: string) => (v === '' ? null : Number(v))
  const rMax = num(ratioMax.value)
  const sMin = num(successMin.value)
  const tMax = num(ttftMax.value)
  const cMin = num(cacheMin.value)
  const sample = num(sampleMin.value)
  return rows.value.filter((r) => {
    if (minLabels.value && !(r.smart_routing_labels || []).includes(minLabels.value)) return false
    if (detectMode.value) {
      const hasP = !!r.svg_test_protocol_enabled
      const hasC = !!r.svg_custom_test_enabled
      if (detectMode.value === 'protocol' && !hasP) return false
      if (detectMode.value === 'custom' && !hasC) return false
      if (detectMode.value === 'both' && !(hasP && hasC)) return false
      if (detectMode.value === 'none' && (hasP || hasC)) return false
    }
    if (modelDetectMode.value && String(r.model_detection_supported) !== (modelDetectMode.value === 'yes' ? 'true' : 'false')) return false
    if (refImageMode.value && String(r.ref_images_supported) !== (refImageMode.value === 'yes' ? 'true' : 'false')) return false
    if (lastTestMode.value) {
      const age = r.last_test_time > 0 ? Date.now() / 1000 - r.last_test_time : Infinity
      if (lastTestMode.value === 'never' && r.last_test_time > 0) return false
      if (lastTestMode.value === '1h' && !(age <= 3600)) return false
      if (lastTestMode.value === '24h' && !(age <= 86400)) return false
      if (lastTestMode.value === '7d' && !(age <= 604800)) return false
    }
    if (availability.value != null && String(r.listing_availability) !== availability.value) return false
    if (rMax != null && r.realtime_ratio_cny > rMax) return false
    if (sMin != null && r.recent_success_rate < sMin) return false
    if (tMax != null && (r.p50_ttft_ms <= 0 || r.p50_ttft_ms > tMax)) return false
    if (cMin != null && r.cache_hit_state === 'rate' && r.cache_hit_rate_24h < cMin) return false
    if (sample != null && r.sample_count < sample) return false
    return true
  })
})

function testAgo(unix: number): string {
  const sec = Math.max(0, Date.now() / 1000 - unix)
  if (sec < 3600) return `${Math.max(1, Math.round(sec / 60))}m`
  if (sec < 86400) return `${Math.round(sec / 3600)}h`
  return `${Math.round(sec / 86400)}d`
}

function cacheLabel(ch: A6Channel) {
  if (ch.cache_hit_state === 'no_calls' || ch.cache_hit_state === 'no_data') return '—'
  return `${(ch.cache_hit_rate_24h / 100).toFixed(1)}%`
}

async function load() {
  if (!accountId.value) return
  loading.value = true
  try {
    const { data } = await getChannels({
      account_id: accountId.value,
      model: model.value || undefined,
      page: page.value,
      page_size: pageSize,
      sort: 'id'
    })
    rows.value = data?.items ?? []
    total.value = data?.total ?? 0
    const raw = (data as { snapshot_at?: string } | null)?.snapshot_at
    if (raw) {
      const ts = new Date(raw)
      snapshotAt.value = ts.toLocaleString()
      stale.value = Date.now() - ts.getTime() > 180_000
    } else {
      snapshotAt.value = ''
      stale.value = false
    }
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  const { data } = await getAccounts()
  accounts.value = data ?? []
  if (accounts.value.length) {
    accountId.value = accounts.value[0].ID
    await load()
  }
})
</script>
