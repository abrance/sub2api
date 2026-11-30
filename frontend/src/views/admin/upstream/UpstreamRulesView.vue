<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <div class="w-full sm:w-56">
            <Select v-model="accountId" :options="accountOptions" :placeholder="t('a6pool.account')" @change="load" />
          </div>
          <div class="flex flex-1 items-center justify-end gap-2">
            <button class="btn btn-secondary" :disabled="loading" @click="load">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button class="btn btn-primary" @click="openEditor()">
              <Icon name="plus" size="md" class="mr-1" />{{ t('a6pool.ruleCreate') }}
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <div class="table-wrapper p-4 space-y-4">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 text-xs uppercase text-gray-500 dark:bg-dark-800 dark:text-dark-400">
              <tr>
                <th class="px-3 py-2 text-left">ID</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.upstreamToken') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.model') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.ruleEnabled') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.memberCount') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.topN') }}</th>
                <th class="px-3 py-2 text-right">{{ t('a6pool.interval') }}</th>
                <th class="px-3 py-2 text-left">{{ t('a6pool.lastRun') }}</th>
                <th class="px-3 py-2 text-right"></th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="r in rules" :key="r.ID">
                <td class="px-3 py-2 font-mono">{{ r.ID }}</td>
                <td class="px-3 py-2">
                  <div class="leading-tight">
                    <div>{{ tokenName(r.TokenID) }}</div>
                    <div class="font-mono text-xs text-gray-400">#{{ r.TokenID }}</div>
                  </div>
                </td>
                <td class="px-3 py-2">{{ r.ModelName }}</td>
                <td class="px-3 py-2">
                  <button
                    :class="['badge', r.Enabled ? 'badge-success' : 'badge-gray']"
                    :disabled="toggling === r.ID"
                    @click="toggleEnabled(r)"
                  >
                    {{ r.Enabled ? t('a6pool.ruleEnabled') : t('a6pool.tokenStatusDisabled') }}
                  </button>
                </td>
                <td class="px-3 py-2 text-right font-mono">
                  <span :class="r.MemberCount ? 'font-medium' : 'text-gray-400'">{{ r.MemberCount }}</span>
                </td>
                <td class="px-3 py-2 text-right">{{ r.TopN }}</td>
                <td class="px-3 py-2 text-right">{{ r.IntervalMinutes }}m</td>
                <td class="px-3 py-2">
                  <span :class="['badge', statusClass(r.LastRunStatus)]" :title="r.LastRunMessage || ''">
                    {{ statusLabel(r.LastRunStatus) }}
                  </span>
                  <span class="ml-1 text-xs text-gray-400">{{ shortTime(r.LastRunAt) }}</span>
                </td>
                <td class="px-3 py-2 text-right whitespace-nowrap">
                  <button class="btn btn-secondary btn-sm mr-1" @click="preview(r)">{{ t('a6pool.preview') }}</button>
                  <button class="btn btn-secondary btn-sm mr-1" @click="run(r)">{{ t('a6pool.runNow') }}</button>
                  <button class="btn btn-secondary btn-sm mr-1" @click="openSnapshots(r)">{{ t('a6pool.snapshots') }}</button>
                  <button class="btn btn-secondary btn-sm mr-1" :title="t('a6pool.duplicateHint')" @click="duplicateRule(r)">{{ t('a6pool.duplicate') }}</button>
                  <button class="btn btn-secondary btn-sm mr-1" @click="openEditor(r)">{{ t('a6pool.edit') }}</button>
                  <button class="btn btn-danger btn-sm" @click="remove(r)">{{ t('a6pool.delete') }}</button>
                </td>
              </tr>
              <tr v-if="!rules.length && !loading">
                <td colspan="9" class="px-3 py-8 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
              </tr>
            </tbody>
          </table>

          <!-- 编辑器 -->
          <div v-if="editing" ref="editorEl" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <h3 class="mb-3 font-medium">{{ editing.ID ? t('a6pool.ruleEdit') : t('a6pool.ruleCreate') }}</h3>
            <p v-if="copyFrom" class="mb-3 rounded bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
              {{ t('a6pool.duplicateFrom', { id: copyFrom }) }}
            </p>

            <!-- 目标 -->
            <div class="mb-1 text-xs font-medium uppercase text-gray-400">{{ t('a6pool.sectionTarget') }}</div>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.account') }}</span>
                <Select v-model="editorAccountId" :options="accountOptions" :placeholder="t('a6pool.account')" @change="loadEditorTokens" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.token') }}</span>
                <Select v-model="editorTokenId" :options="tokenOptions" :placeholder="t('a6pool.token')" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.model') }}</span>
                <input v-model="editing.ModelName" class="input mt-1" :placeholder="t('a6pool.modelPlaceholder')" />
              </label>
              <label class="flex items-end gap-2 pb-2 text-sm">
                <input v-model="editing.Enabled" type="checkbox" />
                <span class="text-gray-500">{{ t('a6pool.ruleEnabled') }}</span>
              </label>
            </div>

            <!-- 硬阈值 -->
            <div class="mb-1 mt-4 text-xs font-medium uppercase text-gray-400">
              {{ t('a6pool.thresholds') }} · {{ t('a6pool.unlimitedHint') }}
            </div>
            <div class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.groupPrice') }}</span>
                <div class="mt-1 flex items-center gap-1">
                  <input v-model="bound.ratioMin" class="input" type="number" step="0.001" :placeholder="t('a6pool.lower')" />
                  <span class="text-gray-400">~</span>
                  <input v-model="bound.ratioMax" class="input" type="number" step="0.001" :placeholder="t('a6pool.upper')" />
                </div>
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.groupSuccess') }}</span>
                <div class="mt-1 flex items-center gap-1">
                  <input v-model="bound.successMin" class="input" type="number" step="0.01" :placeholder="t('a6pool.lower')" />
                  <span class="text-gray-400">~</span>
                  <input v-model="bound.successMax" class="input" type="number" step="0.01" :placeholder="t('a6pool.upper')" />
                </div>
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.groupTtft') }}</span>
                <div class="mt-1 flex items-center gap-1">
                  <input v-model="bound.ttftMin" class="input" type="number" :placeholder="t('a6pool.lower')" />
                  <span class="text-gray-400">~</span>
                  <input v-model="bound.ttftMax" class="input" type="number" :placeholder="t('a6pool.upper')" />
                </div>
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.groupCache') }}</span>
                <div class="mt-1 flex items-center gap-1">
                  <input v-model="bound.cacheMin" class="input" type="number" step="0.01" :placeholder="t('a6pool.lower')" />
                  <span class="text-gray-400">~</span>
                  <input v-model="bound.cacheMax" class="input" type="number" step="0.01" :placeholder="t('a6pool.upper')" />
                </div>
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.minSample') }}</span>
                <input v-model.number="editing.MinSampleCount" class="input mt-1" type="number" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.maxConcurrency') }}</span>
                <input v-model.number="editing.MaxConcurrencyRatio" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.requiredTags') }}</span>
                <input v-model="requiredTags" class="input mt-1" placeholder="stable,cheap" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.excludedTags') }}</span>
                <input v-model="excludedTags" class="input mt-1" :placeholder="t('a6pool.optional')" />
              </label>
              <label class="flex items-center gap-2 text-sm">
                <input v-model="editing.RequireSVGTest" type="checkbox" />
                <span class="text-gray-500">{{ t('a6pool.requireSvgTest') }}</span>
              </label>
            </div>

            <!-- 评分与出入控制 -->
            <div class="mb-1 mt-4 text-xs font-medium uppercase text-gray-400">{{ t('a6pool.sectionScore') }}</div>
            <div class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.wRatio') }}</span>
                <input v-model.number="editing.WRatio" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.wSuccess') }}</span>
                <input v-model.number="editing.WSuccess" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.wLatency') }}</span>
                <input v-model.number="editing.WLatency" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.wCache') }}</span>
                <input v-model.number="editing.WCache" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.scoreEnter') }}</span>
                <input v-model.number="editing.ScoreEnter" class="input mt-1" type="number" step="0.01" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.scoreExit') }}</span>
                <input v-model.number="editing.ScoreExit" class="input mt-1" type="number" step="0.01" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.ratioDrift') }}</span>
                <input v-model.number="editing.MaxRatioDriftPct" class="input mt-1" type="number" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.interval') }}</span>
                <input v-model.number="editing.IntervalMinutes" class="input mt-1" type="number" min="1" max="60" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.topN') }}</span>
                <input v-model.number="editing.TopN" class="input mt-1" type="number" min="1" />
                <span class="mt-1 block text-xs text-gray-400">{{ t('a6pool.topNHint') }}</span>
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.maxChange') }}</span>
                <input v-model.number="editing.MaxChangeRatio" class="input mt-1" type="number" step="0.05" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.dailyLimit') }}</span>
                <input v-model.number="editing.DailyChangeLimit" class="input mt-1" type="number" />
              </label>
              <label class="text-sm">
                <span class="text-gray-500">{{ t('a6pool.minPoolSize') }}</span>
                <input v-model.number="editing.MinPoolSize" class="input mt-1" type="number" min="1" />
              </label>
            </div>

            <div class="mt-3 flex flex-wrap items-center gap-2">
              <button class="btn btn-secondary btn-sm" :disabled="draftLoading" @click="runDraftPreview">
                <Icon v-if="draftLoading" name="refresh" size="sm" class="mr-1 animate-spin" />
                {{ t('a6pool.filterPreview') }}
              </button>
              <button class="btn btn-primary btn-sm" @click="save">{{ t('a6pool.save') }}</button>
              <button class="btn btn-secondary btn-sm" @click="editing = null">{{ t('a6pool.cancel') }}</button>
              <span class="text-xs text-gray-400">{{ t('a6pool.filterPreviewHint') }}</span>
            </div>

            <!-- 筛选预览结果 -->
            <div v-if="draft" class="mt-4 border-t border-gray-200 pt-3 dark:border-dark-700">
              <div class="mb-2 flex flex-wrap items-center gap-3 text-sm">
                <span class="font-medium">{{ t('a6pool.filterPreviewResult') }}</span>
                <span class="text-gray-500">
                  {{ t('a6pool.filterPulled') }} {{ draft.total }}
                  · {{ t('a6pool.filterEligible') }} <span class="font-medium text-gray-700 dark:text-gray-200">{{ draft.eligible }}</span>
                  · {{ t('a6pool.filterCandidates') }} <span class="font-medium text-emerald-600">{{ draft.candidates }}</span>
                </span>
                <span v-if="draft.snapshot_at" class="text-xs text-gray-400">
                  {{ t('a6pool.dataFresh') }}：{{ new Date(draft.snapshot_at).toLocaleString() }}
                </span>
              </div>
              <p v-if="draft.total === 0" class="mb-2 rounded bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-900/20 dark:text-red-300">
                {{ t('a6pool.modelNotFound') }}
              </p>
              <div v-if="rejectedChips.length" class="mb-2 flex flex-wrap gap-2 text-xs text-gray-500">
                <span>{{ t('a6pool.filterRejected') }}:</span>
                <span v-for="r in rejectedChips" :key="r.reason" class="badge badge-gray">{{ r.reason }} × {{ r.count }}</span>
              </div>
              <div class="max-h-96 overflow-auto">
                <table class="min-w-full text-xs">
                  <thead class="sticky top-0 bg-white text-gray-500 dark:bg-dark-900">
                    <tr>
                      <th class="py-1 text-left">{{ t('a6pool.channelId') }}</th>
                      <th class="py-1 text-left">{{ t('a6pool.channel') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.ratio') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.successRate') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.ttft') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.cacheHit') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.sampleCount') }}</th>
                      <th class="py-1 text-left">{{ t('a6pool.labels') }}</th>
                      <th class="py-1 text-right">{{ t('a6pool.score') }}</th>
                      <th class="py-1 text-center">{{ t('a6pool.filterWillEnter') }}</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr
                      v-for="it in draft.items.slice(0, 100)"
                      :key="it.listing_id"
                      :class="it.candidate ? 'bg-emerald-50 dark:bg-emerald-900/20' : ''"
                    >
                      <td class="py-0.5 font-mono">{{ it.channel_id }}</td>
                      <td class="py-0.5">{{ it.channel_name }}</td>
                      <td class="py-0.5 text-right font-mono">{{ it.ratio.toFixed(4) }}</td>
                      <td class="py-0.5 text-right">{{ (it.success_rate_bp / 100).toFixed(2) }}%</td>
                      <td class="py-0.5 text-right">{{ it.ttft_ms }}ms</td>
                      <td class="py-0.5 text-right">{{ cacheLabel(it) }}</td>
                      <td class="py-0.5 text-right">{{ it.sample_count }}</td>
                      <td class="py-0.5">
                        <span v-for="l in it.labels || []" :key="l" class="badge badge-gray mr-1">{{ l }}</span>
                      </td>
                      <td class="py-0.5 text-right">{{ it.score }}</td>
                      <td class="py-0.5 text-center">
                        <span v-if="it.candidate" class="badge badge-success">{{ t('a6pool.yes') }}</span>
                        <span v-else class="text-gray-400">—</span>
                      </td>
                    </tr>
                    <tr v-if="!draft.items.length">
                      <td colspan="10" class="py-3 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
              <p v-if="draft.items.length > 100" class="mt-1 text-xs text-gray-400">
                {{ t('a6pool.filterMore', { n: draft.items.length - 100 }) }}
              </p>
            </div>
          </div>

          <!-- 快照 / 回滚 -->
          <div v-if="snapshotRule" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <div class="mb-3 flex items-center justify-between">
              <h3 class="font-medium">{{ t('a6pool.snapshots') }} · #{{ snapshotRule.ID }} {{ snapshotRule.ModelName }}</h3>
              <button class="btn btn-secondary btn-sm" @click="snapshotRule = null">{{ t('a6pool.cancel') }}</button>
            </div>
            <table class="min-w-full text-xs">
              <thead class="text-gray-500">
                <tr>
                  <th class="py-1 text-left">{{ t('a6pool.poolVersion') }}</th>
                  <th class="py-1 text-left">{{ t('a6pool.logTime') }}</th>
                  <th class="py-1 text-left">{{ t('a6pool.poolChannels') }}</th>
                  <th class="py-1 text-left">{{ t('a6pool.reason') }}</th>
                  <th class="py-1 text-right"></th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="s in snapshots" :key="s.ID">
                  <td class="py-1 font-mono">v{{ s.ConfigVersion }}</td>
                  <td class="py-1 text-gray-500">{{ new Date(s.CreatedAt).toLocaleString() }}</td>
                  <td class="py-1 font-mono">{{ channelIDs(s).join(', ') || '—' }}</td>
                  <td class="py-1 text-gray-500">{{ s.Reason || '—' }}</td>
                  <td class="py-1 text-right">
                    <button class="btn btn-secondary btn-sm" :disabled="rolling === s.ID" @click="doRollback(s)">
                      {{ t('a6pool.rolling') }}
                    </button>
                  </td>
                </tr>
                <tr v-if="!snapshots.length">
                  <td colspan="5" class="py-3 text-center text-gray-500">{{ t('a6pool.noData') }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <!-- 试算/执行结果 -->
          <div v-if="result" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <h3 class="mb-2 font-medium">
              {{ result.status === 'dry_run' ? t('a6pool.previewOnly') : t('a6pool.runSuccess') }}
              <span class="ml-2 text-xs text-gray-500">
                {{ t('a6pool.poolSize') }} {{ result.pool_size_before }} → {{ result.pool_size_after }}
                · v{{ result.config_version_before }} → v{{ result.config_version_after }}
                · {{ result.duration_ms }}ms
              </span>
            </h3>
            <div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
              <div v-for="group in groups" :key="group.key">
                <div class="mb-1 text-xs font-medium uppercase text-gray-500">
                  {{ group.label }} ({{ group.items.length }})
                </div>
                <table class="min-w-full text-xs">
                  <tbody>
                    <tr v-for="it in group.items" :key="it.channel_id">
                      <td class="py-0.5 font-mono">{{ it.channel_id }}</td>
                      <td class="py-0.5 text-right">{{ it.priority ?? '—' }}</td>
                      <td class="py-0.5 text-right">{{ it.score }}</td>
                      <td class="py-0.5 text-right text-gray-500">{{ it.reason || '' }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
            <p v-if="result.warnings?.length" class="mt-2 text-xs text-amber-600">
              {{ t('a6pool.warnings') }}: {{ result.warnings.join(', ') }}
            </p>
          </div>
        </div>
      </template>
    </TablePageLayout>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import {
  createRule,
  deleteRule,
  getAccounts,
  getRules,
  getSnapshots,
  getTokens,
  previewDraft,
  previewRule,
  rollbackRule,
  runRule,
  updateRule
} from '@/api/a6pool'
import type { A6Account, A6DraftPreview, A6Rule, A6RunResult, A6Snapshot, A6Token } from '@/api/a6pool'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()

const accounts = ref<A6Account[]>([])
const accountId = ref<number | null>(null)
const rules = ref<A6Rule[]>([])
const loading = ref(false)
const editing = ref<Partial<A6Rule> | null>(null)
const result = ref<A6RunResult | null>(null)
const requiredTags = ref('')
const excludedTags = ref('')
const listTokens = ref<A6Token[]>([])
const snapshots = ref<A6Snapshot[]>([])
const snapshotRule = ref<A6Rule | null>(null)
const rolling = ref<number | null>(null)
const toggling = ref<number | null>(null)

// 编辑器：账户/令牌/上下限
const editorAccountId = ref<number | null>(null)
const editorTokenId = ref<number | null>(null)
const editorTokens = ref<A6Token[]>([])
const tokensLoading = ref(false)
const bound = reactive({
  ratioMin: '',
  ratioMax: '',
  successMin: '',
  successMax: '',
  ttftMin: '',
  ttftMax: '',
  cacheMin: '',
  cacheMax: ''
})
const draft = ref<A6DraftPreview | null>(null)
const draftLoading = ref(false)
const copyFrom = ref<number | null>(null)
const editorEl = ref<HTMLElement | null>(null)

const accountOptions = computed(() => accounts.value.map((a) => ({ label: `${a.Name} (#${a.ID})`, value: a.ID })))
const tokenOptions = computed(() => editorTokens.value.map((tk) => ({ label: `${tk.name} (#${tk.id})`, value: tk.id })))
const rejectedChips = computed(() => {
  if (!draft.value) return []
  return Object.entries(draft.value.rejected || {})
    .map(([reason, count]) => ({ reason, count }))
    .sort((a, b) => b.count - a.count)
})

const groups = computed(() => [
  { key: 'add', label: t('a6pool.add'), items: result.value?.add ?? [] },
  { key: 'remove', label: t('a6pool.remove'), items: result.value?.remove ?? [] },
  { key: 'keep', label: t('a6pool.keep'), items: result.value?.keep ?? [] },
  { key: 'skip', label: t('a6pool.skip'), items: result.value?.skip ?? [] }
])

function statusClass(status: string): string {
  switch (status) {
    case 'ok':
      return 'badge-success'
    case 'error':
      return 'badge-danger'
    case 'skipped':
      return 'badge-warning'
    default:
      return 'badge-gray'
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case 'ok':
      return t('a6pool.runOk')
    case 'noop':
      return t('a6pool.runNoop')
    case 'skipped':
      return t('a6pool.runSkipped')
    case 'error':
      return t('a6pool.runError')
    default:
      return status || '—'
  }
}

function shortTime(v: string | null): string {
  if (!v) return ''
  return new Date(v).toLocaleTimeString()
}

function tokenName(tokenId: number): string {
  const tk = listTokens.value.find((x) => x.id === tokenId)
  return tk ? tk.name : `Token ${tokenId}`
}

function emptyRule(): Partial<A6Rule> {
  return {
    TokenID: 0,
    ModelName: '',
    Enabled: true,
    IntervalMinutes: 5,
    MaxRatioCNY: 0.12,
    MinRatioCNY: 0,
    MaxRatioUSD: 0.12,
    MinSuccessRateBp: 9500,
    MaxSuccessRateBp: 0,
    MaxTTFTMs: 8000,
    MinTTFTMs: 0,
    MinCacheHitRateBps: 3000,
    MaxCacheHitRateBps: null,
    MaxConcurrencyRatio: 0.85,
    MinSampleCount: 10,
    TopN: 3,
    ScoreEnter: 0.5,
    ScoreExit: 0.35,
    MaxRatioDriftPct: 20,
    MaxChangeRatio: 0.3,
    DailyChangeLimit: 200,
    MinPoolSize: 1,
    RequireSVGTest: false
  }
}

function pct(bp: number | null | undefined): string {
  return bp == null || bp === 0 ? '' : String(bp / 100)
}

function loadBounds(rule?: A6Rule) {
  bound.ratioMin = rule?.MinRatioCNY ? String(rule.MinRatioCNY) : ''
  bound.ratioMax = rule?.MaxRatioCNY ? String(rule.MaxRatioCNY) : ''
  bound.successMin = rule?.MinSuccessRateBp ? pct(rule.MinSuccessRateBp) : ''
  bound.successMax = pct(rule?.MaxSuccessRateBp)
  bound.ttftMin = rule?.MinTTFTMs ? String(rule.MinTTFTMs) : ''
  bound.ttftMax = rule?.MaxTTFTMs ? String(rule.MaxTTFTMs) : ''
  bound.cacheMin = rule?.MinCacheHitRateBps == null ? '' : pct(rule.MinCacheHitRateBps)
  bound.cacheMax = pct(rule?.MaxCacheHitRateBps)
}

function numOrNull(v: string): number | null {
  if (v === null || v === undefined || String(v).trim() === '') return null
  const n = Number(v)
  return Number.isFinite(n) ? n : null
}

function bps(v: string): number | null {
  const n = numOrNull(v)
  return n == null ? null : Math.round(n * 100)
}

function cacheLabel(it: { cache_hit_state?: string; cache_hit_rate_bps?: number }): string {
  if (it.cache_hit_state === 'no_calls' || it.cache_hit_state === 'no_data') return '—'
  return `${((it.cache_hit_rate_bps || 0) / 100).toFixed(1)}%`
}

async function load() {
  if (!accountId.value) return
  loading.value = true
  try {
    const [rulesRes, tokensRes] = await Promise.all([getRules(accountId.value), getTokens(accountId.value)])
    rules.value = rulesRes.data ?? []
    listTokens.value = tokensRes.data ?? []
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    loading.value = false
  }
}

async function loadEditorTokens() {
  if (!editorAccountId.value) return
  tokensLoading.value = true
  try {
    const { data } = await getTokens(editorAccountId.value)
    editorTokens.value = data ?? []
    if (!editorTokens.value.some((tk) => tk.id === editorTokenId.value)) {
      editorTokenId.value = editorTokens.value[0]?.id ?? null
    }
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    tokensLoading.value = false
  }
}

function openEditor(rule?: A6Rule) {
  editing.value = rule ? { ...rule } : emptyRule()
  editing.value.Enabled = rule ? rule.Enabled : true
  editorAccountId.value = rule?.AccountID ?? accountId.value
  editorTokenId.value = rule?.TokenID ?? null
  editorTokens.value = []
  void loadEditorTokens().then(() => {
    if (rule?.TokenID) editorTokenId.value = rule.TokenID
  })
  requiredTags.value = (rule?.RequiredTags ?? []).join(',')
  excludedTags.value = (rule?.ExcludedTags ?? []).join(',')
  loadBounds(rule)
  result.value = null
  draft.value = null
  copyFrom.value = null
  scrollToEditor()
}

function scrollToEditor() {
  void nextTick(() => {
    editorEl.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  })
}

// duplicateRule 复制一条规则的配置到"新建规则"表单：同令牌+模型只允许一条，
// 复制后需要改令牌或模型才能保存。
function duplicateRule(rule: A6Rule) {
  const copy: Partial<A6Rule> = { ...rule }
  delete copy.ID
  delete copy.LastRunAt
  delete copy.NextRunAt
  delete copy.LastRunStatus
  delete copy.LastRunMessage
  delete copy.MemberCount
  editing.value = copy
  editorAccountId.value = rule.AccountID
  editorTokenId.value = rule.TokenID
  editorTokens.value = []
  void loadEditorTokens().then(() => {
    editorTokenId.value = rule.TokenID
  })
  requiredTags.value = (rule.RequiredTags ?? []).join(',')
  excludedTags.value = (rule.ExcludedTags ?? []).join(',')
  loadBounds(rule)
  result.value = null
  draft.value = null
  copyFrom.value = rule.ID
  scrollToEditor()
}

function payload(r: Partial<A6Rule>) {
  const successMin = bps(bound.successMin)
  const successMax = bps(bound.successMax)
  return {
    account_id: editorAccountId.value,
    token_id: editorTokenId.value,
    model_name: (r.ModelName || '').trim(),
    enabled: r.Enabled,
    interval_minutes: r.IntervalMinutes,
    max_ratio_cny: numOrNull(bound.ratioMax) ?? 0,
    min_ratio_cny: numOrNull(bound.ratioMin) ?? 0,
    max_ratio_usd: r.MaxRatioUSD ?? 0,
    min_success_rate_bp: successMin ?? 0,
    max_success_rate_bp: successMax ?? 0,
    max_ttft_ms: numOrNull(bound.ttftMax) ?? 0,
    min_ttft_ms: numOrNull(bound.ttftMin) ?? 0,
    min_cache_hit_rate_bps: bps(bound.cacheMin),
    max_cache_hit_rate_bps: bps(bound.cacheMax),
    max_concurrency_ratio: r.MaxConcurrencyRatio,
    min_sample_count: r.MinSampleCount,
    require_svg_test: !!r.RequireSVGTest,
    required_tags: requiredTags.value ? requiredTags.value.split(',').map((s) => s.trim()).filter(Boolean) : [],
    excluded_tags: excludedTags.value ? excludedTags.value.split(',').map((s) => s.trim()).filter(Boolean) : [],
    w_ratio: r.WRatio,
    w_success: r.WSuccess,
    w_latency: r.WLatency,
    w_cache: r.WCache,
    top_n: r.TopN,
    score_enter: r.ScoreEnter,
    score_exit: r.ScoreExit,
    max_ratio_drift_pct: r.MaxRatioDriftPct,
    max_change_ratio: r.MaxChangeRatio,
    daily_change_limit: r.DailyChangeLimit,
    min_pool_size: r.MinPoolSize
  }
}

function findDuplicate(): A6Rule | undefined {
  if (!editing.value || !editorAccountId.value || !editorTokenId.value) return undefined
  if (editorAccountId.value !== accountId.value) return undefined
  const model = (editing.value.ModelName || '').trim()
  return rules.value.find(
    (x) => x.ID !== editing.value?.ID && x.TokenID === editorTokenId.value && x.ModelName.trim() === model
  )
}

function validateDraft(): string | null {
  if (!editorAccountId.value) return t('a6pool.accountRequired')
  if (!editorTokenId.value) return t('a6pool.tokenRequired')
  if (!(editing.value?.ModelName || '').trim()) return t('a6pool.modelRequired')
  if (findDuplicate()) return t('a6pool.duplicateRule')
  const sum =
    (editing.value?.WRatio ?? 0) + (editing.value?.WSuccess ?? 0) + (editing.value?.WLatency ?? 0) + (editing.value?.WCache ?? 0)
  if (Math.abs(sum - 1) > 0.001) return t('a6pool.weightsSum')
  return null
}

async function runDraftPreview() {
  if (!editing.value) return
  const err = validateDraft()
  if (err) {
    appStore.showError(err)
    return
  }
  draftLoading.value = true
  try {
    const { data } = await previewDraft(payload(editing.value))
    draft.value = data
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    draftLoading.value = false
  }
}

async function save() {
  if (!editing.value) return
  const err = validateDraft()
  if (err) {
    appStore.showError(err)
    return
  }
  try {
    if (editing.value.ID) await updateRule(editing.value.ID, payload(editing.value))
    else await createRule(payload(editing.value))
    editing.value = null
    draft.value = null
    await load()
    appStore.showSuccess(t('a6pool.save'))
  } catch (e) {
    appStore.showError((e as Error).message)
  }
}

function channelIDs(s: A6Snapshot): string[] {
  const chs = (s.Channels ?? []) as Array<{ channel_id?: number }>
  return chs.map((c) => String(c.channel_id ?? '')).filter(Boolean)
}

async function openSnapshots(rule: A6Rule) {
  snapshotRule.value = rule
  try {
    const { data } = await getSnapshots(rule.ID)
    snapshots.value = data ?? []
  } catch (e) {
    appStore.showError((e as Error).message)
  }
}

async function doRollback(sn: A6Snapshot) {
  if (!snapshotRule.value) return
  if (!window.confirm(t('a6pool.confirmRollback'))) return
  rolling.value = sn.ID
  try {
    await rollbackRule(snapshotRule.value.ID, sn.ID)
    appStore.showSuccess(t('a6pool.rolling'))
    await openSnapshots(snapshotRule.value)
    await load()
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    rolling.value = null
  }
}

async function toggleEnabled(rule: A6Rule) {
  toggling.value = rule.ID
  try {
    await updateRule(rule.ID, {
      account_id: rule.AccountID,
      token_id: rule.TokenID,
      model_name: rule.ModelName,
      enabled: !rule.Enabled,
      interval_minutes: rule.IntervalMinutes,
      max_ratio_cny: rule.MaxRatioCNY,
      min_ratio_cny: rule.MinRatioCNY,
      max_ratio_usd: rule.MaxRatioUSD,
      min_success_rate_bp: rule.MinSuccessRateBp,
      max_success_rate_bp: rule.MaxSuccessRateBp,
      max_ttft_ms: rule.MaxTTFTMs,
      min_ttft_ms: rule.MinTTFTMs,
      min_cache_hit_rate_bps: rule.MinCacheHitRateBps,
      max_cache_hit_rate_bps: rule.MaxCacheHitRateBps,
      max_concurrency_ratio: rule.MaxConcurrencyRatio,
      min_sample_count: rule.MinSampleCount,
      required_tags: rule.RequiredTags ?? [],
      excluded_tags: rule.ExcludedTags ?? [],
      require_svg_test: rule.RequireSVGTest,
      w_ratio: rule.WRatio,
      w_success: rule.WSuccess,
      w_latency: rule.WLatency,
      w_cache: rule.WCache,
      top_n: rule.TopN,
      score_enter: rule.ScoreEnter,
      score_exit: rule.ScoreExit,
      max_ratio_drift_pct: rule.MaxRatioDriftPct,
      max_change_ratio: rule.MaxChangeRatio,
      daily_change_limit: rule.DailyChangeLimit,
      min_pool_size: rule.MinPoolSize
    })
    await load()
  } catch (e) {
    appStore.showError((e as Error).message)
  } finally {
    toggling.value = null
  }
}

async function remove(rule: A6Rule) {
  if (!window.confirm(`${t('a6pool.delete')} #${rule.ID}?`)) return
  try {
    await deleteRule(rule.ID)
    await load()
  } catch (e) {
    appStore.showError((e as Error).message)
  }
}

async function preview(rule: A6Rule) {
  try {
    const { data } = await previewRule(rule.ID)
    result.value = data
  } catch (e) {
    appStore.showError((e as Error).message)
  }
}

async function run(rule: A6Rule) {
  if (!window.confirm(t('a6pool.confirmRun'))) return
  try {
    const { data } = await runRule(rule.ID)
    result.value = data
    await load()
  } catch (e) {
    appStore.showError((e as Error).message)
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
