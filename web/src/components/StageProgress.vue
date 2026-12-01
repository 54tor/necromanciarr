<script setup lang="ts">
import { computed } from 'vue'
import type { JobProgress } from '@/api/types'
import { Progress } from '@/components/ui/progress'
import { t } from '@/i18n'

const props = defineProps<{ progress?: JobProgress }>()

const hasKnownTotal = computed(() => (props.progress?.total ?? 0) > 0)
const percent = computed(() => {
  const { done = 0, total = 0 } = props.progress ?? {}
  if (total <= 0) return 0
  return Math.round(Math.min(Math.max(done / total, 0), 1) * 100)
})
const doneClamped = computed(() => {
  const { done = 0, total = 0 } = props.progress ?? {}
  return Math.min(Math.max(done, 0), total)
})
const counters = computed(() => {
  const { processed = 0, skipped = 0, failed = 0 } = props.progress ?? {}
  return [
    t('stages.progress.processed', { count: processed }, processed),
    t('stages.progress.skipped', { count: skipped }, skipped),
    t('stages.progress.failed', { count: failed }, failed),
  ].join(' · ')
})
</script>

<template>
  <div v-if="progress" class="grid gap-1 text-sm" data-testid="stage-progress">
    <div v-if="hasKnownTotal" class="flex items-center gap-2">
      <Progress
        :model-value="percent"
        :max="100"
        :aria-label="t('stages.progress.label')"
        :aria-valuenow="doneClamped"
        :aria-valuemax="progress.total"
      />
      <span class="shrink-0 tabular-nums" aria-hidden="true" data-testid="progress-percent">{{
        t('stages.progress.percent', { percent })
      }}</span>
    </div>
    <p class="text-muted-foreground">{{ counters }}</p>
    <p
      v-if="progress.current"
      class="truncate text-muted-foreground"
      data-testid="progress-current"
      :title="progress.current"
    >
      {{ progress.current }}
    </p>
  </div>
</template>
