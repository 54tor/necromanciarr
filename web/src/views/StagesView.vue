<script setup lang="ts">
import { LoaderCircle, Play, RefreshCw, Square } from '@lucide/vue'
import { computed, h, onMounted, ref } from 'vue'
import { api } from '@/api/endpoints'
import type { Job, StageName, VerifyMode } from '@/api/types'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import DataTable from '@/components/DataTable.vue'
import PageToolbar from '@/components/PageToolbar.vue'
import StageProgress from '@/components/StageProgress.vue'
import StatusPill from '@/components/StatusPill.vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { useJobs } from '@/composables/useJobs'
import { t } from '@/i18n'
import type { DataColumn } from '@/lib/dataTable'
import { formatDateTime } from '@/lib/format'
import {
  cachedSearchesText,
  counterLines,
  jobActionLabel,
  reasonLines,
  stageResultOf,
  summaryText,
} from '@/lib/stageSummary'
import { warningText } from '@/lib/warnings'

const { jobs, runningJob, busy, unreachable, start, stop, stopping, refresh } = useJobs()
const stopConfirmOpen = ref(false)

const STAGES: readonly StageName[] = ['scan', 'match', 'verify', 'link', 'seed']
const EMPTY_CELL = '—'
const STATE_TONES = { running: 'info', done: 'ok', failed: 'fail', cancelled: 'muted' } as const

const columns = computed<DataColumn<Job>[]>(() => [
  {
    id: 'id',
    header: t('stages.columns.job'),
    accessorFn: (job) => job.id,
    cell: (context) => t('stages.jobNumber', { id: context.row.original.id }),
  },
  {
    id: 'action',
    header: t('stages.columns.action'),
    accessorFn: jobActionLabel,
    enableSorting: false,
  },
  {
    id: 'started_at',
    header: t('stages.columns.start'),
    accessorFn: (job) => Date.parse(job.started_at),
    cell: (context) => formatDateTime(context.row.original.started_at),
  },
  {
    id: 'finished_at',
    header: t('stages.columns.end'),
    accessorFn: (job) => job.finished_at ?? '',
    enableSorting: false,
    cell: (context) =>
      context.row.original.finished_at
        ? formatDateTime(context.row.original.finished_at)
        : EMPTY_CELL,
  },
  {
    id: 'state',
    header: t('stages.columns.state'),
    accessorFn: (job) => job.state,
    enableSorting: false,
    cell: (context) =>
      h(StatusPill, {
        tone: STATE_TONES[context.row.original.state],
        labelKey: `stages.state.${context.row.original.state}`,
      }),
  },
  {
    id: 'summary',
    header: t('stages.columns.summary'),
    accessorFn: summaryText,
    enableSorting: false,
    cell: (context) =>
      h(
        'span',
        { class: 'block max-w-prose py-1.5 whitespace-normal' },
        summaryText(context.row.original),
      ),
  },
])

const shownJob = ref<Job>()
const resultOpen = computed({
  get: () => shownJob.value !== undefined,
  set: (isOpen: boolean) => {
    if (!isOpen) shownJob.value = undefined
  },
})
const shownResult = computed(() => (shownJob.value ? stageResultOf(shownJob.value) : undefined))

function jobKey(job: Job): string {
  return String(job.id)
}

const DEFAULT_VERIFY_MODE: VerifyMode = 'fast'
const verifyMode = ref<VerifyMode>(DEFAULT_VERIFY_MODE)
const verifyModeChanged = ref(false)
const verifyModeId = 'stages-verify-mode'

async function preselectVerifyMode(): Promise<void> {
  try {
    const configuredMode = (await api.getConfig()).settings?.verifyMode?.value
    const isKnownMode = configuredMode === 'fast' || configuredMode === 'full'
    if (isKnownMode && !verifyModeChanged.value) verifyMode.value = configuredMode
  } catch {
    // Réglage illisible : « fast » reste affiché et aucun mode n'est envoyé tant que le choix n'est pas changé.
  }
}

function runStage(stage: StageName): Promise<Job> {
  const isChosenVerify = stage === 'verify' && verifyModeChanged.value
  return api.runStage(stage, isChosenVerify ? { mode: verifyMode.value } : {})
}

onMounted(() => {
  void refresh()
  void preselectVerifyMode()
})
</script>

<template>
  <section class="grid gap-4">
    <PageToolbar>
      <template #actions>
        <template v-for="stage in STAGES" :key="stage">
          <label v-if="stage === 'verify'" :for="verifyModeId" class="text-sm">
            {{ t('stages.verifyMode.label') }}
          </label>
          <select
            v-if="stage === 'verify'"
            :id="verifyModeId"
            v-model="verifyMode"
            data-testid="verify-mode"
            class="h-9 rounded-md border border-input bg-background px-2 text-sm"
            :disabled="busy"
            @change="verifyModeChanged = true"
          >
            <option value="fast">{{ t('stages.verifyMode.fast') }}</option>
            <option value="full">{{ t('stages.verifyMode.full') }}</option>
          </select>
          <Button
            data-action="run"
            data-scope="toolbar"
            :data-stage="stage"
            :disabled="busy"
            :aria-label="t('stages.runStage', { title: t(`stages.names.${stage}`) })"
            @click="start(() => runStage(stage))"
          >
            <Play aria-hidden="true" /> {{ t(`stages.names.${stage}`) }}
          </Button>
        </template>
        <Button
          variant="outline"
          data-action="refresh-searches"
          data-scope="toolbar"
          :disabled="busy"
          :title="t('stages.refresh.hint')"
          @click="start(() => api.runStage('match', { refresh: true }))"
        >
          <RefreshCw aria-hidden="true" /> {{ t('stages.refresh.label') }}
        </Button>
        <Button
          v-if="runningJob"
          variant="destructive"
          data-action="stop-job"
          :disabled="stopping"
          data-scope="toolbar"
          @click="stopConfirmOpen = true"
        >
          <Square aria-hidden="true" /> {{ t('stages.stop.label') }}
        </Button>
      </template>
    </PageToolbar>
    <ConfirmDialog
      v-model:open="stopConfirmOpen"
      :title="t('stages.stop.label')"
      :description="t('stages.stop.confirm')"
      :confirm-label="t('stages.stop.label')"
      summary-key="stages.stop.summary"
      @confirm="stop"
    />
    <p class="text-sm text-muted-foreground" aria-live="polite" data-testid="job-state">
      <template v-if="unreachable">{{ t('stages.unknown') }}</template>
      <template v-else-if="runningJob">
        <LoaderCircle
          class="mr-1 inline size-4 animate-spin motion-reduce:animate-none"
          aria-hidden="true"
        />
        {{ t('stages.running', { action: jobActionLabel(runningJob), id: runningJob.id }) }}
      </template>
      <template v-else>{{ t('stages.idle') }}</template>
    </p>
    <StageProgress v-if="runningJob && !unreachable" :progress="runningJob.progress" />
    <p
      v-if="unreachable"
      role="alert"
      class="rounded-lg border border-destructive bg-card p-3 text-sm"
      data-testid="unreachable"
    >
      {{ t('stages.unreachable') }}
    </p>

    <DataTable
      caption-key="stages.caption"
      caption-hidden
      :columns="columns"
      :rows="jobs"
      :row-key="jobKey"
      :initial-sort="{ id: 'started_at', desc: true }"
      empty-key="stages.empty"
    >
      <template #row-actions="{ row }">
        <Button
          size="sm"
          variant="outline"
          data-scope="row"
          data-testid="job-result"
          :aria-label="t('stages.resultOf', { id: row.id })"
          @click="shownJob = row"
        >
          {{ t('stages.result') }}
        </Button>
      </template>
    </DataTable>

    <Dialog v-model:open="resultOpen">
      <DialogContent v-if="shownJob">
        <DialogHeader>
          <DialogTitle>{{ t('stages.resultTitle', { id: shownJob.id }) }}</DialogTitle>
          <DialogDescription>
            {{
              shownResult
                ? t('stages.resultDescription', { stage: t(`stages.names.${shownResult.stage}`) })
                : t('stages.noResult')
            }}
          </DialogDescription>
        </DialogHeader>
        <template v-if="shownResult">
          <ul class="grid gap-1 text-sm">
            <li v-for="line in counterLines(shownResult)" :key="line.label">
              {{ t('common.labelValue', { label: line.label, value: line.value }) }}
            </li>
            <li v-if="cachedSearchesText(shownResult)">{{ cachedSearchesText(shownResult) }}</li>
          </ul>
          <div v-if="reasonLines(shownResult).length > 0">
            <p class="text-sm font-medium">{{ t('stages.reasons') }}</p>
            <ul class="list-disc pl-5 text-sm">
              <li v-for="line in reasonLines(shownResult)" :key="line.label">
                {{ t('common.labelValue', { label: line.label, value: line.value }) }}
              </li>
            </ul>
          </div>
          <div v-if="(shownResult.warnings ?? []).length > 0">
            <p class="text-sm font-medium">{{ t('stages.warnings') }}</p>
            <ul class="list-disc pl-5 text-sm">
              <li v-for="(warning, position) in shownResult.warnings" :key="position">
                {{ warningText(warning) }}
              </li>
            </ul>
          </div>
        </template>
        <DialogFooter>
          <Button variant="outline" @click="resultOpen = false">{{ t('common.close') }}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>
</template>
