<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { messageFor } from '../api/errors'
import AudienceStep from '../components/AudienceStep.vue'
import ContentStep from '../components/ContentStep.vue'
import LivePanel from '../components/LivePanel.vue'
import StepCard from '../components/StepCard.vue'
import { useAnnounceStore } from '../stores/announce'
import { useCampaignStore } from '../stores/campaign'

const props = defineProps<{ id: string }>()
const store = useCampaignStore()
const announce = useAnnounceStore()

// Arriving from a brief that was just submitted: say what happened and move
// focus to the audience, otherwise focus falls to <body> after the swap.
const fresh = store.freshId === props.id && store.state.phase === 'audience'
if (fresh) {
  store.freshId = null
  announce.say(`Audience ready: ${store.campaign?.segment?.audience.total ?? 0} recipients.`)
}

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

// Only an approval made on this page moves focus to the delivery step; opening
// an already approved campaign must not steal focus on load.
const justApproved = ref(false)
watch(phase, (p, before) => {
  if (before === 'approving' && p === 'approved') justApproved.value = true
})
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
      <StepCard :n="1" title="Brief" state="done" data-test="brief-card">
        <blockquote class="brief" data-test="brief">{{ campaign.brief }}</blockquote>
      </StepCard>
      <StepCard :n="2" title="Audience" state="done" :focus-on-mount="fresh">
        <AudienceStep :campaign="campaign" />
      </StepCard>
      <StepCard :n="3" title="Content" :state="phase === 'approved' ? 'done' : 'active'">
        <ContentStep />
      </StepCard>
      <StepCard v-if="phase === 'approved'" :n="4" title="Delivery" state="active" :focus-on-mount="justApproved">
        <LivePanel />
      </StepCard>
    </template>
  </main>
</template>
