<script setup lang="ts">
import { computed } from 'vue'
import type { Campaign } from '../api/types'
import { describeRule } from '../lib/rule'

const props = defineProps<{ campaign: Campaign }>()
const seg = computed(() => props.campaign.segment)
const lines = computed(() => (seg.value ? describeRule(seg.value.rule) : []))
const raw = computed(() => JSON.stringify(seg.value?.rule ?? null, null, 2))
const empty = computed(() => !!seg.value && (seg.value.audience.total === 0 || seg.value.warnings.includes('empty_audience')))
const otherWarnings = computed(() => (seg.value?.warnings ?? []).filter((w) => w !== 'empty_audience'))
</script>

<template>
  <div class="narrow">
    <p class="muted">Your brief</p>
    <blockquote data-test="brief" style="margin: 0 0 1rem; padding-left: 0.75rem; border-left: 4px solid var(--border)">{{ campaign.brief }}</blockquote>
    <p v-if="!seg">This campaign has no audience yet.</p>
    <template v-else>
      <dl class="stats">
        <div>
          <dt>Recipients</dt>
          <dd data-test="total">{{ seg.audience.total }}</dd>
        </div>
        <div>
          <dt>Reachable by SMS</dt>
          <dd data-test="sms">{{ seg.audience.sms }}</dd>
        </div>
        <div>
          <dt>Reachable by email</dt>
          <dd data-test="email">{{ seg.audience.email }}</dd>
        </div>
      </dl>
      <p class="muted">People who match all of the following and have agreed to be contacted on that channel:</p>
      <ul class="summary" data-test="summary">
        <li v-for="(l, i) in lines" :key="i">{{ l }}</li>
      </ul>
      <div v-if="empty" class="notice error" role="alert"><strong data-mark="Warning:">Nobody can receive this campaign.</strong> It cannot be approved. Change the brief and start again.</div>
      <p v-for="w in otherWarnings" :key="w" class="notice warn">{{ w }}</p>
      <details>
        <summary>Raw rule (JSON)</summary>
        <pre>{{ raw }}</pre>
      </details>
    </template>
  </div>
</template>
