<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { apiClient } from '../stores/campaign'
import type { RepeatNotice } from '../api/types'

// A heads-up, never a gate: it is read for one content revision, it is dropped
// the moment the revision changes, and a failed read shows nothing. It takes no
// part in whether Approve is enabled.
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

const people = computed(() => (notice.value?.total === 1 ? '1 person' : `${notice.value?.total} people`))
</script>

<template>
  <div v-if="notice && notice.total > 0" class="notice warn" data-test="repeat-notice">
    <strong data-mark="Notice:">{{ people }} already got or will get this exact text.</strong>
    Another campaign sent it to them in the last 24 hours, or has it queued (SMS: {{ notice.sms }}, email: {{ notice.email }}). Approving sends it again. Nothing is blocked: change the text, or approve if the repeat is intended.
  </div>
</template>
