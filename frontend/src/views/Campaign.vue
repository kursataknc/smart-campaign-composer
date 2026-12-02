<script setup lang="ts">
import { computed, watch } from 'vue'
import { messageFor } from '../api/errors'
import AudienceStep from '../components/AudienceStep.vue'
import ContentStep from '../components/ContentStep.vue'
import StepCard from '../components/StepCard.vue'
import { useCampaignStore } from '../stores/campaign'

const props = defineProps<{ id: string }>()
const store = useCampaignStore()

// The URL is the source of truth. A campaign that was just created is already
// in the store, so it is not fetched again.
watch(
  () => props.id,
  (id) => {
    if (store.campaign?.id !== id) void store.restore(id)
  },
  { immediate: true },
)

const phase = computed(() => store.state.phase)
const campaign = computed(() => store.campaign)
const failure = computed(() => (store.state.phase === 'failed' ? store.state.code : null))
</script>

<template>
  <main id="main" tabindex="-1" class="flow" :aria-busy="phase === 'loading' ? 'true' : 'false'">
    <p v-if="phase === 'loading'" class="card narrow" data-test="loading" role="status">Loading campaign…</p>
    <div v-else-if="phase === 'notfound'" class="card narrow" data-test="notfound">
      <h2>Campaign not found</h2>
      <p>This campaign does not exist (or the link is wrong).</p>
      <RouterLink to="/">Start a new campaign</RouterLink>
    </div>
    <div v-else-if="failure" class="card narrow">
      <div class="notice error" role="alert">{{ messageFor(failure) }}</div>
      <button type="button" data-test="retry" @click="store.restore(props.id)">Retry</button>
    </div>
    <template v-else-if="campaign">
      <StepCard :n="2" title="Audience" state="done">
        <AudienceStep :campaign="campaign" />
      </StepCard>
      <StepCard :n="3" title="Content" :state="phase === 'approved' ? 'done' : 'active'">
        <ContentStep />
      </StepCard>
    </template>
  </main>
</template>
