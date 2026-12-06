<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { apiClient } from '../stores/campaign'
import type { RepeatNotice } from '../api/types'

// A heads-up, never a gate. Two tiers: exact text (the notice) and any message
// from another campaign (a muted line, for when the copy was rewritten). It is
// read for one content revision, it is dropped the moment the revision changes,
// and a failed read shows nothing. It takes no part in whether Approve is
// enabled.
const props = defineProps<{ id: string; revision: number }>()
const notice = ref<RepeatNotice | null>(null)
let latest = 0

watch(
  () => [props.id, props.revision] as const,
  async ([id, revision]) => {
    const mine = ++latest
    notice.value = null
    try {
      const n = await apiClient().repeats(id, revision)
      if (mine === latest && n.revision === revision) notice.value = n
    } catch {
      // The warning is a courtesy; the server checks what matters at approval.
    }
  },
  { immediate: true },
)

const plural = (n: number) => (n === 1 ? '1 person' : `${n} people`)
const people = computed(() => plural(notice.value?.total ?? 0))
// The second tier only speaks when it adds people the first one did not name.
const contactedExtra = computed(() => !!notice.value && notice.value.contacted_total > notice.value.total)
</script>

<template>
  <!-- Always mounted, so a screen reader hears what arrives after the read. -->
  <div role="status" data-test="repeat-region">
    <div v-if="notice && notice.total > 0" class="notice warn" data-test="repeat-notice">
      <strong data-mark="Notice:">{{ people }} already got or will get this exact text.</strong>
      Another campaign sent it to them in the last 24 hours, may have delivered it, or has it queued (SMS: {{ notice.sms }}, email: {{ notice.email }}). Approving sends it again. Nothing is blocked: change the text, or approve if the repeat is intended.
    </div>
    <p v-if="notice && contactedExtra" class="muted" data-test="repeat-contacted">
      {{ plural(notice.contacted_total) }} in this audience also have a message from another campaign (sent in the last 24 hours, possibly delivered, or queued; SMS: {{ notice.contacted_sms }}, email: {{ notice.contacted_email }}). It may be a different text.
    </p>
  </div>
</template>
