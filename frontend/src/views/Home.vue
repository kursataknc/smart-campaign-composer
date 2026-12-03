<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import BriefStep from '../components/BriefStep.vue'
import StepCard from '../components/StepCard.vue'
import { getLastCampaignId } from '../lib/storage'
import { useCampaignStore } from '../stores/campaign'

const router = useRouter()
const store = useCampaignStore()
const last = getLastCampaignId()

// A fresh brief always starts from an empty flow.
onMounted(() => {
  if (store.state.phase !== 'creating') store.reset()
})

function onCreated(id: string) {
  void router.push({ name: 'campaign', params: { id } })
}
</script>

<template>
  <main id="main" tabindex="-1" class="flow">
    <p v-if="last" class="card narrow">
      <a data-test="continue" :href="`/c/${last}`" @click.prevent="router.push({ name: 'campaign', params: { id: last } })">Continue your last campaign</a>
    </p>
    <StepCard :n="1" title="Describe the campaign" state="active">
      <BriefStep @created="onCreated" />
    </StepCard>
  </main>
</template>
