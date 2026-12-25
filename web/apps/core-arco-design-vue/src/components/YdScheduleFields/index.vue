<script setup lang="ts">
import type { ScheduleKind, ScheduleSpec } from '@/api/modules/workflow'
import { useI18n } from 'vue-i18n'
import { newSchedule } from '@/utils/schedule'

const props = defineProps<{ manual?: boolean }>()
const model = defineModel<ScheduleSpec>({ required: true })
const { t } = useI18n()
const kinds = computed(() => (['manual', 'cron', 'once', 'idle'] as ScheduleKind[])
  .filter(kind => kind !== 'manual' || props.manual)
  .map(kind => ({ label: t(`automation.kind.${kind}`), value: kind })))

function setKind(kind: ScheduleKind) {
  model.value = newSchedule(kind)
}

const offset = computed(() => model.value.runAt?.match(/(?:Z|[+-]\d{2}:\d{2})$/)?.[0] || '')
const dateTime = computed({
  get: () => (model.value.runAt || '').slice(0, offset.value ? -offset.value.length : undefined),
  set: (value: string) => { model.value.runAt = value },
})
const explicitTime = ref(false)
const timeZone = computed({
  get: () => model.value.timeZone || '',
  set: (value: string) => {
    if (model.value.kind === 'once' && !explicitTime.value && offset.value) {
      model.value.runAt = dateTime.value
    }
    model.value.timeZone = value
  },
})
</script>

<template>
  <div class="space-y-3">
    <div class="space-y-1.5">
      <span class="text-sm font-medium block">{{ t('automation.trigger') }}</span>
      <YdSelect :model-value="model.kind" :options="kinds" size="default" :aria-label="t('automation.trigger')" button-class="w-full" @update:model-value="setKind($event as ScheduleKind)" />
    </div>
    <div v-if="model.kind === 'cron' || model.kind === 'once'" class="gap-3 grid grid-cols-1 sm:grid-cols-2">
      <label v-if="model.kind === 'cron'" class="space-y-1.5">
        <span class="text-sm font-medium block">{{ t('cron.cronExpr') }}</span>
        <FaInput v-model="model.cron" :placeholder="t('cron.cronExprPh')" maxlength="256" class="w-full!" />
      </label>
      <div v-else class="space-y-1.5">
        <label class="block space-y-1.5">
          <span class="text-sm font-medium block">{{ t('automation.runAt') }}</span>
          <FaInput v-if="explicitTime" v-model="model.runAt" placeholder="2026-12-24T15:30:00+08:00" class="w-full!" />
          <FaInput v-else v-model="dateTime" type="datetime-local" step="1" class="w-full!" />
        </label>
        <FaButton variant="link" size="sm" class="px-0! py-0! h-auto!" @click="explicitTime = !explicitTime">
          {{ t(explicitTime ? 'automation.pickDate' : 'automation.explicitOffset') }}
        </FaButton>
      </div>
      <label class="space-y-1.5">
        <span class="text-sm font-medium block">{{ t('automation.timeZone') }}</span>
        <FaInput v-model="timeZone" :placeholder="model.kind === 'cron' ? t('automation.serverZone') : 'Asia/Shanghai'" maxlength="64" class="w-full!" />
      </label>
    </div>
    <template v-if="model.kind === 'idle'">
      <div class="gap-3 grid grid-cols-1 sm:grid-cols-3">
        <label class="space-y-1.5">
          <span class="text-sm font-medium block">{{ t('automation.idleCpu') }}</span>
          <FaInput v-model="model.idleCpu" type="number" min="0" max="100" step="0.1" class="w-full!" />
        </label>
        <label class="space-y-1.5">
          <span class="text-sm font-medium block">{{ t('automation.idleMemory') }}</span>
          <FaInput v-model="model.idleMemory" type="number" min="0" max="100" step="0.1" class="w-full!" />
        </label>
        <label class="space-y-1.5">
          <span class="text-sm font-medium block">{{ t('automation.idleMinutes') }}</span>
          <FaInput v-model="model.idleMinutes" type="number" min="1" max="1440" class="w-full!" />
        </label>
      </div>
      <p class="text-xs text-muted-foreground">
        {{ t('automation.idleHint') }}
      </p>
    </template>
  </div>
</template>
