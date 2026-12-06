<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ApiError, messageFor } from '../api/errors'
import type { CampaignListItem } from '../api/types'
import { describeLocal } from '../lib/schedule'
import { statusLabels } from '../lib/status'
import { apiClient } from '../stores/campaign'

const items = ref<CampaignListItem[]>([])
const next = ref<string | null>(null)
const loading = ref(false)
const loaded = ref(false)
const error = ref<string | null>(null)

// Also the "Load more" and "Retry" handler: it asks for the page after the
// last one that arrived, and one request at a time.
async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = null
  try {
    const page = await apiClient().listCampaigns(next.value ?? undefined)
    items.value = [...items.value, ...page.campaigns]
    next.value = page.next_before
    loaded.value = true
  } catch (e) {
    error.value = e instanceof ApiError ? e.code : 'bad_response'
  } finally {
    loading.value = false
  }
}

onMounted(load)

const when = (iso: string) => new Date(iso).toLocaleString()
const scheduledFor = (iso: string) => {
  const d = describeLocal(new Date(iso))
  return `${d.local} (${d.offset})`
}
</script>

<template>
  <main id="main" tabindex="-1" class="flow" :aria-busy="loading ? 'true' : 'false'">
    <section class="card" aria-labelledby="list-title">
      <h2 id="list-title">Campaigns</h2>
      <p v-if="loaded && items.length === 0" data-test="empty">No campaigns yet. <RouterLink to="/">Create one</RouterLink>.</p>
      <ul v-if="items.length" class="campaigns">
        <li v-for="c in items" :key="c.id" data-test="campaign-row">
          <RouterLink :to="{ name: 'campaign', params: { id: c.id } }" class="brief-link">{{ c.brief }}</RouterLink>
          <p class="muted">
            <template v-if="c.status === 'approved' && c.send_at">Scheduled for {{ scheduledFor(c.send_at) }}</template><template v-else>{{ statusLabels[c.status] ?? c.status }}</template> · {{ when(c.created_at) }}
            <template v-if="c.messages.total > 0"> · {{ c.messages.sent }} sent, {{ c.messages.failed }} failed, {{ c.messages.skipped }} skipped of {{ c.messages.total }}</template>
          </p>
        </li>
      </ul>
      <p v-if="loading" class="muted" role="status">Loading campaigns…</p>
      <div v-if="error" class="notice error" role="alert">
        {{ messageFor(error) }}
        <div class="row"><button type="button" data-test="list-retry" @click="load">Retry</button></div>
      </div>
      <div v-else-if="next" class="row">
        <button type="button" data-test="more" :disabled="loading" @click="load">Load more</button>
      </div>
    </section>
  </main>
</template>
